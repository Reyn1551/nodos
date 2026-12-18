package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/auth"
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
	if len(req.Email) == 0 || len(req.Email) > 254 || len(req.Password) == 0 || len(req.Password) > 1024 {
		writeError(w, http.StatusUnauthorized, "invalid email or password")
		return
	}

	u, err := s.store.GetUserByEmail(r.Context(), req.Email)
	if err != nil {
		_ = auth.VerifyPassword(req.Password, dummyScryptHash)
		writeError(w, http.StatusUnauthorized, "invalid email or password")
		return
	}
	if !auth.VerifyPassword(req.Password, u.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "invalid email or password")
		return
	}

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
		secret, err := s.vault.Decrypt(u.TOTPSecretEnc)
		if err != nil || !auth.VerifyTOTPCode(secret, req.OTP, time.Now()) {
			writeError(w, http.StatusUnauthorized, "invalid authenticator code")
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
	secret, err := s.vault.Decrypt(u.TOTPSecretEnc)
	if err != nil || !auth.VerifyTOTPCode(secret, req.OTP, time.Now()) {
		writeError(w, http.StatusUnauthorized, "invalid authenticator code")
		return
	}
	s.issueSessionResponse(w, r, u, "auth.login_totp", "Successful 2FA login")
}

func (s *Server) issueSessionResponse(w http.ResponseWriter, r *http.Request, u *store.User, auditAction, auditMsg string) {
	token, err := s.tm.SignToken(u.ID, u.Email, u.Name, u.Role, 24*time.Hour)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	_ = s.store.AppendAuditLog(r.Context(), u.ID, u.Email, ratelimit.ExtractClientIP(r), auditAction, "user", u.ID, auditMsg)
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

func (s *Server) handleWSTicket(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	if claims == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	ticket, err := s.tm.SignScopedToken(claims.UserID, claims.Email, claims.Name, claims.Role, auth.ScopeWSLive, 30*time.Second)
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
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": u.TOTPEnabled})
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
	s.audit(r, "auth.totp_enabled", "user", u.ID, "Enabled TOTP 2FA")
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": true})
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
	if !auth.VerifyPassword(req.Password, u.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	if u.TOTPEnabled {
		secret, err := s.vault.Decrypt(u.TOTPSecretEnc)
		if err != nil || !auth.VerifyTOTPCode(secret, req.OTP, time.Now()) {
			writeError(w, http.StatusUnauthorized, "invalid authenticator code")
			return
		}
	}
	if err := s.store.UpdateUserTOTP(r.Context(), u.ID, "", false); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to disable 2FA")
		return
	}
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
	if !auth.VerifyPassword(req.CurrentPassword, u.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "current password is incorrect")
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
	s.audit(r, "auth.password_changed", "user", u.ID, "Updated account password")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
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
