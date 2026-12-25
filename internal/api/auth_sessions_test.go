package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reynboo/nodos/internal/auth"
)

const ownerEmail = "admin@nodos.local"

func login(t *testing.T, h http.Handler, password string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	rr := doReq(t, h, http.MethodPost, "/api/v1/auth/login", "", nil, map[string]string{"email": ownerEmail, "password": password})
	var res struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &res)
	return rr, res.Token
}

func status(t *testing.T, h http.Handler, token string) int {
	t.Helper()
	return doReq(t, h, http.MethodGet, "/api/v1/auth/me", token, nil, nil).Code
}

func TestSessionsCanBeListedAndRevoked(t *testing.T) {
	h, _ := setupTestServer(t)
	_, a := login(t, h, testAdminPassword)
	_, b := login(t, h, testAdminPassword)

	var list struct {
		Items []struct {
			ID      string `json:"id"`
			Current bool   `json:"current"`
		} `json:"items"`
	}
	rr := doReq(t, h, http.MethodGet, "/api/v1/auth/sessions", a, nil, nil)
	_ = json.Unmarshal(rr.Body.Bytes(), &list)
	if len(list.Items) != 2 {
		t.Fatalf("want 2 sessions, got %s", rr.Body)
	}
	other := ""
	for _, s := range list.Items {
		if !s.Current {
			other = s.ID
		}
	}
	if rr := doReq(t, h, http.MethodDelete, "/api/v1/auth/sessions/"+other, a, nil, nil); rr.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", rr.Code, rr.Body)
	}
	if got := status(t, h, b); got != http.StatusUnauthorized {
		t.Fatalf("revoked session still works: %d", got)
	}
	if got := status(t, h, a); got != http.StatusOK {
		t.Fatalf("own session should survive: %d", got)
	}
	doReq(t, h, http.MethodPost, "/api/v1/auth/logout", a, nil, nil)
	rr = doReq(t, h, http.MethodGet, "/api/v1/auth/me", a, nil, nil)
	if rr.Code != http.StatusUnauthorized || !strings.Contains(rr.Body.String(), auth.CodeSessionInvalid) {
		t.Fatalf("after logout want 401 %s, got %d %s", auth.CodeSessionInvalid, rr.Code, rr.Body)
	}
}

func TestPasswordChangeSignsOutOtherSessions(t *testing.T) {
	h, _ := setupTestServer(t)
	_, a := login(t, h, testAdminPassword)
	_, b := login(t, h, testAdminPassword)

	// A typo in the current password is a 401 without the session marker, so the dashboard stays signed in.
	rr := doReq(t, h, http.MethodPost, "/api/v1/auth/password", a, nil, map[string]string{"current_password": "typo", "new_password": "a-new-long-password"})
	if rr.Code != http.StatusUnauthorized || strings.Contains(rr.Body.String(), auth.CodeSessionInvalid) {
		t.Fatalf("typo: %d %s", rr.Code, rr.Body)
	}
	rr = doReq(t, h, http.MethodPost, "/api/v1/auth/password", a, nil, map[string]string{"current_password": testAdminPassword, "new_password": "a-new-long-password"})
	if rr.Code != http.StatusOK {
		t.Fatalf("change: %d %s", rr.Code, rr.Body)
	}
	if status(t, h, a) != http.StatusOK || status(t, h, b) != http.StatusUnauthorized {
		t.Fatal("password change must keep this session and end the others")
	}
}

func TestTokenIsRefusedInQueryAndWithoutSession(t *testing.T) {
	h, st, _, tm := setupTestServerFull(t)
	_, tok := login(t, h, testAdminPassword)
	if rr := doReq(t, h, http.MethodGet, "/api/v1/auth/me?token="+tok, "", nil, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("query token accepted on an API route: %d", rr.Code)
	}
	if rr := doReq(t, h, http.MethodGet, "/ws/live?token="+tok, "", nil, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("full session token accepted in a WebSocket URL: %d", rr.Code)
	}
	u, err := st.GetUserByEmail(t.Context(), ownerEmail)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := tm.SignScopedToken(u.ID, u.Email, u.Name, "owner", auth.ScopeSession, time.Hour)
	if got := status(t, h, old); got != http.StatusUnauthorized {
		t.Fatalf("token without a session accepted: %d", got)
	}
}

func TestRoleComesFromDatabaseNotToken(t *testing.T) {
	h, st, _, tm := setupTestServerFull(t)
	tok := mintSession(t, st, tm, "u-viewer", "viewer")
	sess, _ := st.ListSessions(t.Context(), "u-viewer")
	forged, _ := tm.Sign(auth.Claims{UserID: "u-viewer", Role: "owner", Scope: auth.ScopeSession, SessionID: sess[0].ID}, time.Hour)
	for _, tk := range []string{tok, forged} {
		if rr := doReq(t, h, http.MethodPut, "/api/v1/settings", tk, nil, map[string]any{"digest_hour": 9}); rr.Code != http.StatusForbidden {
			t.Fatalf("want 403, got %d", rr.Code)
		}
	}
}

func TestLoginLocksAfterFiveFailures(t *testing.T) {
	h, st, srv, _ := setupTestServerFull(t)
	now := time.Now()
	srv.guard.now = func() time.Time { return now }
	for i := 0; i < maxPasswordFails; i++ {
		if rr, _ := login(t, h, "wrong-password"); rr.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, rr.Code)
		}
	}
	rr, _ := login(t, h, testAdminPassword)
	if rr.Code != http.StatusTooManyRequests || rr.Header().Get("Retry-After") == "" {
		t.Fatalf("want 429 with Retry-After, got %d", rr.Code)
	}
	if n, _ := st.CountAuditActions(t.Context(), "auth.login_failed", now.Add(-time.Hour)); n != maxPasswordFails {
		t.Fatalf("want %d audited failures, got %d", maxPasswordFails, n)
	}
	events, _ := st.ListSecurityEvents(t.Context(), now.Add(-time.Hour), 10)
	if len(events) != 1 || events[0].Kind != "login_lockout" {
		t.Fatalf("want one lockout event, got %+v", events)
	}
	now = now.Add(guardWindow + time.Second)
	if rr, _ := login(t, h, testAdminPassword); rr.Code != http.StatusOK {
		t.Fatalf("lock should end after the window, got %d", rr.Code)
	}
}

func TestRecoveryCodesAndTOTPReplay(t *testing.T) {
	h, st := setupTestServer(t)
	_, tok := login(t, h, testAdminPassword)
	var setup struct{ Secret string }
	_ = json.Unmarshal(doReq(t, h, http.MethodPost, "/api/v1/auth/totp/setup", tok, nil, nil).Body.Bytes(), &setup)
	code, _ := auth.GenerateTOTPCode(setup.Secret, time.Now())
	var enabled struct {
		Codes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(doReq(t, h, http.MethodPost, "/api/v1/auth/totp/enable", tok, nil, map[string]string{"otp": code}).Body.Bytes(), &enabled)
	if len(enabled.Codes) != 8 {
		t.Fatalf("want 8 recovery codes, got %v", enabled.Codes)
	}
	try := func(otp string) int {
		return doReq(t, h, http.MethodPost, "/api/v1/auth/login", "", nil, map[string]string{"email": ownerEmail, "password": testAdminPassword, "otp": otp}).Code
	}
	if got := try(code); got != http.StatusOK {
		t.Fatalf("first use of the code: %d", got)
	}
	if got := try(code); got != http.StatusUnauthorized {
		t.Fatalf("a used code must not work again: %d", got)
	}
	typed := strings.ToUpper(strings.ReplaceAll(enabled.Codes[0], "-", " "))
	if got := try(typed); got != http.StatusOK {
		t.Fatalf("recovery code: %d", got)
	}
	if got := try(enabled.Codes[0]); got != http.StatusUnauthorized {
		t.Fatalf("a used recovery code must not work again: %d", got)
	}
	u, _ := st.GetUserByEmail(t.Context(), ownerEmail)
	if n, _ := st.CountRecoveryCodes(t.Context(), u.ID); n != 7 {
		t.Fatalf("want 7 codes left, got %d", n)
	}
}

func TestLoginFromNewAddressRaisesEventOnlyAfterFirst(t *testing.T) {
	h, st := setupTestServer(t)
	from := func(ip string) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"email":"`+ownerEmail+`","password":"`+testAdminPassword+`"}`))
		req.RemoteAddr = ip + ":5555"
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("login: %d", rr.Code)
		}
	}
	count := func() int {
		e, _ := st.ListSecurityEvents(t.Context(), time.Now().Add(-time.Hour), 10)
		return len(e)
	}
	from("198.51.100.1")
	from("198.51.100.1")
	if n := count(); n != 0 {
		t.Fatalf("known address raised %d events", n)
	}
	from("198.51.100.2")
	if n := count(); n != 1 {
		t.Fatalf("new address: want 1 event, got %d", n)
	}
}
