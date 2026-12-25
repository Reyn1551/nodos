package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/monitor"
	"github.com/reynboo/nodos/internal/ratelimit"
	"github.com/reynboo/nodos/internal/store"
)

// dummyScryptHash prevents user enumeration via scrypt timing side-channel when an email is absent.
const dummyScryptHash = "scrypt$16384$8$1$000102030405060708090a0b0c0d0e0f$000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		OTP      string `json:"otp"`
	}
	if err := decodeJSONLimit(w, r, &req, 64*1024); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	email := strings.ToLower(cleanLine(req.Email))
	if len(email) == 0 || len(email) > 254 || len(req.Password) == 0 || len(req.Password) > 1024 {
		writeError(w, http.StatusUnauthorized, "invalid email or password")
		return
	}
	ip := ratelimit.ExtractClientIP(r)
	pwKey := "pw:" + email + "|" + ip
	if wait := s.guard.lockedFor(pwKey); wait > 0 {
		writeLocked(w, wait)
		return
	}

	u, err := s.store.GetUserByEmail(r.Context(), email)
	if err != nil {
		_ = auth.VerifyPassword(req.Password, dummyScryptHash)
		s.recordLoginFailure(r, email, ip, pwKey)
		writeError(w, http.StatusUnauthorized, "invalid email or password")
		return
	}
	if !auth.VerifyPassword(req.Password, u.PasswordHash) {
		s.recordLoginFailure(r, email, ip, pwKey)
		writeError(w, http.StatusUnauthorized, "invalid email or password")
		return
	}
	s.guard.reset(pwKey)

	if u.TOTPEnabled {
		if strings.TrimSpace(req.OTP) == "" {
			challenge, err := s.tm.SignScopedToken(u.ID, u.Email, u.Name, u.Role, auth.ScopeTOTPPending, 5*time.Minute)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to create 2FA challenge")
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"requires_totp":   true,
				"challenge_token": challenge,
			})
			return
		}
		if !s.passSecondFactor(w, r, u, req.OTP) {
			return
		}
	}

	s.issueSessionResponse(w, r, u, "auth.login", "Successful login")
}

func (s *Server) handleLoginTOTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChallengeToken string `json:"challenge_token"`
		OTP            string `json:"otp"`
	}
	if err := decodeJSONLimit(w, r, &req, 16*1024); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	claims, err := s.tm.VerifyToken(strings.TrimSpace(req.ChallengeToken))
	if err != nil || claims.Scope != auth.ScopeTOTPPending {
		writeError(w, http.StatusUnauthorized, "invalid or expired 2FA challenge")
		return
	}
	u, err := s.store.GetUserByID(r.Context(), claims.UserID)
	if err != nil || !u.TOTPEnabled {
		writeError(w, http.StatusUnauthorized, "2FA is not enabled for this account")
		return
	}
	if !s.passSecondFactor(w, r, u, req.OTP) {
		return
	}
	s.issueSessionResponse(w, r, u, "auth.login_totp", "Successful 2FA login")
}

func writeLocked(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
	writeError(w, http.StatusTooManyRequests, fmt.Sprintf("too many failed attempts; try again in %d minutes", int(wait.Minutes())+1))
}

// recordLoginFailure audits a wrong password and raises an event once a threshold is reached.
func (s *Server) recordLoginFailure(r *http.Request, email, ip, pwKey string) {
	shown := email
	if !strings.Contains(shown, "@") {
		shown = "(not an email address)" // people sometimes type the password here
	}
	_ = s.store.AppendAuditLog(r.Context(), "", shown, ip, "auth.login_failed", "user", "", "Wrong email or password")
	if s.guard.fail(pwKey, maxPasswordFails, true) {
		s.raiseSecurityEvent(r.Context(), store.SecurityEvent{Kind: "login_lockout", Severity: "warning",
			Title:  "Dashboard sign-in locked for " + ip,
			Detail: fmt.Sprintf("%d wrong passwords for %s. That address can try again in 15 minutes.", maxPasswordFails, shown)})
	}
	if s.guard.fail("acct:"+email, accountWarnFails, false) {
		s.raiseSecurityEvent(r.Context(), store.SecurityEvent{Kind: "login_lockout", Severity: "critical",
			Title:  "Many failed dashboard sign-ins for " + shown,
			Detail: fmt.Sprintf("%d wrong passwords within 15 minutes, from one or more addresses. Turn on 2FA and check the audit log.", accountWarnFails)})
	}
}

// passSecondFactor checks an authenticator or recovery code during login and writes the error itself.
func (s *Server) passSecondFactor(w http.ResponseWriter, r *http.Request, u *store.User, code string) bool {
	key := "otp:" + u.ID
	if wait := s.guard.lockedFor(key); wait > 0 {
		writeLocked(w, wait)
		return false
	}
	code = strings.TrimSpace(code)
	if rc := auth.NormalizeRecoveryCode(code); rc != "" {
		if ok, err := s.store.UseRecoveryCode(r.Context(), u.ID, rc); err == nil && ok {
			left, _ := s.store.CountRecoveryCodes(r.Context(), u.ID)
			s.guard.reset(key)
			_ = s.store.AppendAuditLog(r.Context(), u.ID, u.Email, ratelimit.ExtractClientIP(r), "auth.recovery_code_used", "user", u.ID, fmt.Sprintf("%d recovery codes left", left))
			return true
		}
	} else if secret, err := s.vault.Decrypt(u.TOTPSecretEnc); err == nil {
		if step, ok := auth.VerifyTOTPStep(secret, code, time.Now()); ok {
			if fresh, err := s.store.ClaimTOTPStep(r.Context(), u.ID, step); err != nil || !fresh {
				writeError(w, http.StatusUnauthorized, "this code was already used; wait for the next one")
				return false
			}
			s.guard.reset(key)
			return true
		}
	}
	ip := ratelimit.ExtractClientIP(r)
	_ = s.store.AppendAuditLog(r.Context(), u.ID, u.Email, ip, "auth.login_failed", "user", u.ID, "Correct password, wrong 2FA code")
	if s.guard.fail(key, maxOTPFails, true) {
		s.raiseSecurityEvent(r.Context(), store.SecurityEvent{Kind: "login_lockout", Severity: "critical",
			Title:  "2FA codes are being guessed for " + u.Email,
			Detail: fmt.Sprintf("%d wrong codes after a correct password, last from %s. Someone may know this password: change it.", maxOTPFails, ip)})
	}
	writeError(w, http.StatusUnauthorized, "invalid authenticator code")
	return false
}

// raiseSecurityEvent stores an event, pushes it to open dashboards, and notifies the default channel.
func (s *Server) raiseSecurityEvent(ctx context.Context, e store.SecurityEvent) {
	saved, err := s.store.AddSecurityEvent(ctx, e)
	if err != nil {
		s.log.Warn("could not store security event", "err", err, "title", e.Title)
		return
	}
	s.hub.BroadcastLive("security_event", saved)
	s.notifier.Enqueue(ctx, nil, monitor.Message{Severity: e.Severity, Title: e.Title, Body: e.Detail})
}

// checkSession is the auth.SessionChecker: the session row must exist and the role comes from the database.
func (s *Server) checkSession(ctx context.Context, claims *auth.Claims) error {
	u, err := s.store.SessionUser(ctx, claims.SessionID, claims.UserID)
	if err != nil {
		return err
	}
	claims.Email, claims.Name, claims.Role = u.Email, u.Name, u.Role
	return nil
}

func (s *Server) issueSessionResponse(w http.ResponseWriter, r *http.Request, u *store.User, auditAction, auditMsg string) {
	ctx := r.Context()
	ip := ratelimit.ExtractClientIP(r)
	ttl := time.Duration(s.sessionHours(ctx)) * time.Hour
	sess, err := s.store.CreateSession(ctx, u.ID, ip, r.UserAgent(), ttl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	token, err := s.tm.Sign(auth.Claims{UserID: u.ID, Email: u.Email, Name: u.Name, Role: u.Role, Scope: auth.ScopeSession, SessionID: sess.ID}, ttl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	_ = s.store.AppendAuditLog(ctx, u.ID, u.Email, ip, auditAction, "user", u.ID, auditMsg)
	if isNew, err := s.store.RememberLoginIP(ctx, u.ID, ip); err == nil && isNew && s.store.SettingBool(ctx, setNotifyNewLogin, defNotifyNewLogin) {
		s.raiseSecurityEvent(ctx, store.SecurityEvent{Kind: "login_new_ip", Severity: "info",
			Title:  "Dashboard sign-in from a new address: " + ip,
			Detail: fmt.Sprintf("%s signed in from %s. If this was not you, open Account Security, sign out the other sessions, and change the password.", u.Email, ip)})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token": token,
		"user": map[string]any{
			"id":           u.ID,
			"email":        u.Email,
			"name":         u.Name,
			"role":         u.Role,
			"totp_enabled": u.TOTPEnabled,
		},
	})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	items, err := s.store.ListSessions(r.Context(), claims.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list sessions")
		return
	}
	for i := range items {
		items[i].Current = items[i].ID == claims.SessionID
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	ok, err := s.store.RevokeSession(r.Context(), claims.UserID, chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to sign out the session")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	s.audit(r, "auth.session_revoked", "user", claims.UserID, "Signed out one session")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	n, err := s.store.RevokeOtherSessions(r.Context(), claims.UserID, claims.SessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to sign out other sessions")
		return
	}
	s.audit(r, "auth.sessions_revoked", "user", claims.UserID, fmt.Sprintf("Signed out %d other sessions", n))
	writeJSON(w, http.StatusOK, map[string]int64{"revoked": n})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	if _, err := s.store.RevokeSession(r.Context(), claims.UserID, claims.SessionID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to sign out")
		return
	}
	s.audit(r, "auth.logout", "user", claims.UserID, "Signed out")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleLiveWS closes the live stream shortly after its session is revoked or expires.
func (s *Server) handleLiveWS(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	claims := *auth.UserFromContext(ctx)
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if errors.Is(s.checkSession(ctx, &claims), store.ErrSessionInvalid) {
					cancel()
					return
				}
			}
		}
	}()
	s.hub.HandleLiveWS(w, r.WithContext(ctx))
}

// confirmPassword re-checks the password before a sensitive account change and writes the error itself.
func (s *Server) confirmPassword(w http.ResponseWriter, u *store.User, password, wrongMsg string) bool {
	key := "reauth:" + u.ID
	if wait := s.guard.lockedFor(key); wait > 0 {
		writeLocked(w, wait)
		return false
	}
	if !auth.VerifyPassword(password, u.PasswordHash) {
		s.guard.fail(key, maxReauthFails, true)
		writeError(w, http.StatusUnauthorized, wrongMsg)
		return false
	}
	s.guard.reset(key)
	return true
}

// newRecoveryCodes replaces the recovery codes of a user and returns the plaintext set, shown once.
func (s *Server) newRecoveryCodes(ctx context.Context, userID string) ([]string, error) {
	codes, err := auth.GenerateRecoveryCodes(8)
	if err != nil {
		return nil, err
	}
	return codes, s.store.ReplaceRecoveryCodes(ctx, userID, codes)
}

func (s *Server) handleRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSONLimit(w, r, &req, 16*1024); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	u, err := s.store.GetUserByID(r.Context(), claims.UserID)
	if err != nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if !u.TOTPEnabled {
		writeError(w, http.StatusConflict, "turn on 2FA first")
		return
	}
	if !s.confirmPassword(w, u, req.Password, "invalid password") {
		return
	}
	codes, err := s.newRecoveryCodes(r.Context(), u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create recovery codes")
		return
	}
	s.audit(r, "auth.recovery_codes_created", "user", u.ID, "Replaced 2FA recovery codes")
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

func (s *Server) handleWSTicket(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	if claims == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	live := *claims
	live.Scope = auth.ScopeWSLive
	ticket, err := s.tm.Sign(live, 30*time.Second)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to issue websocket ticket")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ticket": ticket})
}

func (s *Server) handleTOTPStatus(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	u, err := s.store.GetUserByID(r.Context(), claims.UserID)
	if err != nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	left, _ := s.store.CountRecoveryCodes(r.Context(), u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"enabled": u.TOTPEnabled, "recovery_codes_left": left})
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	u, err := s.store.GetUserByID(r.Context(), claims.UserID)
	if err != nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if u.TOTPEnabled {
		writeError(w, http.StatusConflict, "2FA is already enabled; disable it first")
		return
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate TOTP secret")
		return
	}
	enc, err := s.vault.Encrypt(secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encrypt TOTP secret")
		return
	}
	if err := s.store.UpdateUserTOTP(r.Context(), u.ID, enc, false); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save pending TOTP secret")
		return
	}
	uri := auth.BuildTOTPURI("Nodos", u.Email, secret)
	writeJSON(w, http.StatusOK, map[string]string{
		"secret":      secret,
		"otpauth_uri": uri,
	})
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	var req struct {
		OTP string `json:"otp"`
	}
	if err := decodeJSONLimit(w, r, &req, 16*1024); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	u, err := s.store.GetUserByID(r.Context(), claims.UserID)
	if err != nil || u.TOTPSecretEnc == "" {
		writeError(w, http.StatusBadRequest, "run 2FA setup first")
		return
	}
	secret, err := s.vault.Decrypt(u.TOTPSecretEnc)
	if err != nil || !auth.VerifyTOTPCode(secret, req.OTP, time.Now()) {
		writeError(w, http.StatusBadRequest, "invalid authenticator code")
		return
	}
	if err := s.store.UpdateUserTOTP(r.Context(), u.ID, u.TOTPSecretEnc, true); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to enable 2FA")
		return
	}
	codes, err := s.newRecoveryCodes(r.Context(), u.ID)
	if err != nil {
		s.log.Warn("could not create recovery codes", "err", err)
	}
	// Sessions opened with only a password should not outlive the switch to 2FA.
	_, _ = s.store.RevokeOtherSessions(r.Context(), u.ID, claims.SessionID)
	s.audit(r, "auth.totp_enabled", "user", u.ID, "Enabled TOTP 2FA")
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "recovery_codes": codes})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	var req struct {
		Password string `json:"password"`
		OTP      string `json:"otp"`
	}
	if err := decodeJSONLimit(w, r, &req, 16*1024); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	u, err := s.store.GetUserByID(r.Context(), claims.UserID)
	if err != nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if !s.confirmPassword(w, u, req.Password, "invalid password") {
		return
	}
	if u.TOTPEnabled {
		ok := false
		if rc := auth.NormalizeRecoveryCode(req.OTP); rc != "" {
			ok, _ = s.store.UseRecoveryCode(r.Context(), u.ID, rc)
		} else if secret, err := s.vault.Decrypt(u.TOTPSecretEnc); err == nil {
			ok = auth.VerifyTOTPCode(secret, req.OTP, time.Now())
		}
		if !ok {
			s.guard.fail("reauth:"+u.ID, maxReauthFails, true)
			writeError(w, http.StatusUnauthorized, "invalid authenticator code")
			return
		}
	}
	if err := s.store.UpdateUserTOTP(r.Context(), u.ID, "", false); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to disable 2FA")
		return
	}
	_ = s.store.ReplaceRecoveryCodes(r.Context(), u.ID, nil)
	s.audit(r, "auth.totp_disabled", "user", u.ID, "Disabled TOTP 2FA")
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": false})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSONLimit(w, r, &req, 16*1024); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	if len(req.NewPassword) < 10 || len(req.NewPassword) > 1024 {
		writeError(w, http.StatusBadRequest, "new password must be between 10 and 1024 characters")
		return
	}
	u, err := s.store.GetUserByID(r.Context(), claims.UserID)
	if err != nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if !s.confirmPassword(w, u, req.CurrentPassword, "current password is incorrect") {
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash new password")
		return
	}
	if err := s.store.UpdateUserPassword(r.Context(), u.ID, hash); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update password")
		return
	}
	s.store.RemoveInitialAdminPasswordFile()
	s.refreshWeakAdminFlag(r.Context())
	revoked, err := s.store.RevokeOtherSessions(r.Context(), u.ID, claims.SessionID)
	if err != nil {
		s.log.Warn("could not sign out other sessions after a password change", "err", err)
	}
	s.audit(r, "auth.password_changed", "user", u.ID, fmt.Sprintf("Updated account password, signed out %d other sessions", revoked))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sessions_revoked": revoked})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	if claims == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	writeJSON(w, http.StatusOK, claims)
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	logs, err := s.store.ListAuditLogs(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": logs})
}

func (s *Server) audit(r *http.Request, action, resType, resID, details string) {
	claims := auth.UserFromContext(r.Context())
	uid, email := "system", "system"
	if claims != nil {
		uid = claims.UserID
		email = claims.Email
	}
	_ = s.store.AppendAuditLog(r.Context(), uid, email, ratelimit.ExtractClientIP(r), action, resType, resID, details)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeJSONLimit(w, r, dst, 2<<20)
}

func decodeJSONLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func isValidEnvKey(k string) bool {
	if len(k) == 0 || len(k) > 128 {
		return false
	}
	for i, ch := range k {
		isAlpha := (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || ch == '_'
		isDigit := ch >= '0' && ch <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

func cleanLine(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", ""))
}
