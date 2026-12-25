package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/crypto"
	"github.com/reynboo/nodos/internal/hub"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/store"
)

const testAdminPassword = "nodos-test-admin-pw-42"

func setupTestServerFull(t *testing.T) (http.Handler, *store.Store, *Server, *auth.TokenManager) {
	t.Helper()
	t.Setenv("NODOS_ADMIN_EMAIL", "")
	t.Setenv("NODOS_ADMIN_PASSWORD", testAdminPassword)
	dir := t.TempDir()
	vault, err := crypto.LoadOrCreateVault(dir)
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	st, err := store.Open(dir + "/test.db")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tm := auth.NewTokenManager(vault.SigningKey())
	h := hub.New(st, log)
	srv := NewServer(st, h, vault, tm, log, nil)
	return srv.Router(), st, srv, tm
}

// mintSession creates a user with the given role and a signed-in session for it.
func mintSession(t *testing.T, st *store.Store, tm *auth.TokenManager, userID, role string) string {
	t.Helper()
	if err := st.CreateUser(t.Context(), store.User{ID: userID, Email: userID + "@nodos.local", Name: role, PasswordHash: "x", Role: role}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	sess, err := st.CreateSession(t.Context(), userID, "192.0.2.1", "test", time.Hour)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	tok, err := tm.Sign(auth.Claims{UserID: userID, Role: role, Scope: auth.ScopeSession, SessionID: sess.ID}, time.Hour)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return tok
}

func setupTestServer(t *testing.T) (http.Handler, *store.Store) {
	handler, st, _, _ := setupTestServerFull(t)
	return handler, st
}

func doReq(t *testing.T, handler http.Handler, method, path, token string, headers map[string]string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

func TestControlPlaneWorkflow(t *testing.T) {
	handler, _ := setupTestServer(t)

	// 1. Unauthenticated request blocked
	rr := doReq(t, handler, http.MethodGet, "/api/v1/nodes", "", nil, nil)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated request, got %d", rr.Code)
	}

	// 2. Invalid login rejected
	rr = doReq(t, handler, http.MethodPost, "/api/v1/auth/login", "", nil, map[string]string{
		"email": "admin@nodos.local", "password": "wrong-password",
	})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad password, got %d", rr.Code)
	}

	// 3. Valid login returns session token
	rr = doReq(t, handler, http.MethodPost, "/api/v1/auth/login", "", nil, map[string]string{
		"email": "admin@nodos.local", "password": testAdminPassword,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 login, got %d: %s", rr.Code, rr.Body.String())
	}
	var loginRes struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &loginRes)
	if loginRes.Token == "" {
		t.Fatal("empty login token")
	}

	// 4. Create bootstrap token and enroll a VPS node
	rr = doReq(t, handler, http.MethodPost, "/api/v1/nodes/bootstrap-token", loginRes.Token, nil, map[string]string{
		"node_name": "vps-sgp-test",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 bootstrap token, got %d: %s", rr.Code, rr.Body.String())
	}
	var btRes struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &btRes)

	rr = doReq(t, handler, http.MethodPost, "/api/v1/agents/enroll", "", nil, map[string]string{
		"token": btRes.Token, "hostname": "sgp-host-01", "node_name": "vps-sgp-test",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 enroll, got %d: %s", rr.Code, rr.Body.String())
	}
	var enrollRes struct {
		NodeID      string `json:"node_id"`
		AgentSecret string `json:"agent_secret"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &enrollRes)
	if enrollRes.NodeID == "" || enrollRes.AgentSecret == "" {
		t.Fatalf("expected node_id and agent_secret, got %+v", enrollRes)
	}

	// 5. Create Project, store encrypted secret, verify masked vs reveal
	rr = doReq(t, handler, http.MethodPost, "/api/v1/projects", loginRes.Token, nil, map[string]any{
		"name":     "Billing API",
		"repo_url": "github.com/reynboo/billing",
		"node_ids": []string{enrollRes.NodeID},
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 project, got %d: %s", rr.Code, rr.Body.String())
	}
	var projRes struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
		IngestKey string `json:"ingest_key"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &projRes)

	rr = doReq(t, handler, http.MethodPut, "/api/v1/projects/"+projRes.Project.ID+"/secrets", loginRes.Token, nil, map[string]string{
		"environment": "production",
		"key_name":    "STRIPE_SECRET",
		"value":       "sk_live_999888777",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 secret upsert, got %d", rr.Code)
	}

	rr = doReq(t, handler, http.MethodGet, "/api/v1/projects/"+projRes.Project.ID+"/secrets", loginRes.Token, nil, nil)
	if bytes.Contains(rr.Body.Bytes(), []byte("sk_live_999888777")) {
		t.Fatal("plaintext secret leaked when reveal=0")
	}

	rr = doReq(t, handler, http.MethodGet, "/api/v1/projects/"+projRes.Project.ID+"/secrets?reveal=1", loginRes.Token, nil, nil)
	if !bytes.Contains(rr.Body.Bytes(), []byte("sk_live_999888777")) {
		t.Fatal("expected decrypted secret when reveal=1")
	}

	// 6. SDK Telemetry ingest flips project compliance status to Connected
	rr = doReq(t, handler, http.MethodPost, "/api/v1/ingest/telemetry", "", map[string]string{
		"X-Nodos-Key": projRes.IngestKey,
	}, map[string]any{
		"project_id":  projRes.Project.ID,
		"environment": "production",
		"commit_sha":  "abc1234",
		"route_stats": []map[string]any{
			{"method": "POST", "route": "/v1/pay", "count": 42, "status_2xx": 40, "status_4xx": 1, "status_5xx": 1, "p50_ms": 12.1, "p95_ms": 38.4, "p99_ms": 75.0},
		},
		"errors": []map[string]any{
			{"fingerprint": "err_1", "message": "timeout", "route": "/v1/pay", "method": "POST", "count": 1, "stacktrace": "trace..."},
		},
	})
	if rr.Code != http.StatusAccepted {
		t.Fatalf("expected 202 ingest, got %d: %s", rr.Code, rr.Body.String())
	}

	rr = doReq(t, handler, http.MethodGet, "/api/v1/projects/"+projRes.Project.ID, loginRes.Token, nil, nil)
	if !bytes.Contains(rr.Body.Bytes(), []byte(`"compliance_status":"Connected"`)) {
		t.Fatalf("expected Connected compliance status after telemetry ingest: %s", rr.Body.String())
	}

	// 7. Read-only SQL query validation blocks mutating queries
	rr = doReq(t, handler, http.MethodPost, "/api/v1/databases", loginRes.Token, nil, map[string]any{
		"name": "Billing DB", "engine": "postgres", "node_id": enrollRes.NodeID, "db_name": "billing_prod",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 database, got %d", rr.Code)
	}
	var dbRes struct {
		Database struct {
			ID string `json:"id"`
		} `json:"database"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &dbRes)

	rr = doReq(t, handler, http.MethodPost, "/api/v1/databases/"+dbRes.Database.ID+"/query", loginRes.Token, nil, map[string]string{
		"query": "DROP TABLE users;",
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting DROP TABLE, got %d", rr.Code)
	}

	// 8. Audit logs captured
	rr = doReq(t, handler, http.MethodGet, "/api/v1/audit-logs", loginRes.Token, nil, nil)
	if rr.Code != http.StatusOK || !bytes.Contains(rr.Body.Bytes(), []byte("secrets.reveal")) {
		t.Fatalf("expected audit logs containing secrets.reveal, got %d: %s", rr.Code, rr.Body.String())
	}
}

func TestValidateReadOnlySQL(t *testing.T) {
	for _, good := range []string{
		"SELECT id, name FROM projects LIMIT 10;",
		"WITH recent AS (SELECT id FROM projects) SELECT * FROM recent;",
	} {
		if err := store.ValidateReadOnlySQL(good); err != nil {
			t.Fatalf("expected SQL %q to pass, got %v", good, err)
		}
	}
	for _, bad := range []string{
		"DELETE FROM users;",
		"INSERT INTO users VALUES ('a');",
		"SELECT 1; DROP TABLE users;",
		"UPDATE projects SET name='x';",
		"SELECT /* drop */ * FROM users; DELETE FROM users;",
		"SELECT\t1; DROP TABLE users;",
		"COPY users TO PROGRAM 'id';",
		"SELECT pg_read_file('/etc/passwd');",
		"SELECT pg_sleep(10);",
		"SELECT * FROM pg_ls_dir('.');",
		"PRAGMA query_only = 0;",
		"PRAGMA writable_schema = ON;",
		"SELECT 1 -- comment\n; INSERT INTO users VALUES('a');",
		"ATTACH DATABASE '/tmp/pwn.db' AS pwn;",
	} {
		if err := store.ValidateReadOnlySQL(bad); err == nil {
			t.Fatalf("expected error for mutating/bypass SQL %q", bad)
		}
	}
}

func TestSecurityHeadersAndStrictCORS(t *testing.T) {
	handler, _ := setupTestServer(t)

	// Security headers on standard endpoint
	rr := doReq(t, handler, http.MethodGet, "/healthz", "", map[string]string{
		"Origin": "https://evil.attacker.com",
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", rr.Code)
	}
	if rr.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("untrusted Origin reflected in ACAO header: %q", rr.Header().Get("Access-Control-Allow-Origin"))
	}
	if rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing X-Content-Type-Options: nosniff, got %q", rr.Header().Get("X-Content-Type-Options"))
	}
	if rr.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing X-Frame-Options: DENY, got %q", rr.Header().Get("X-Frame-Options"))
	}
	if rr.Header().Get("Referrer-Policy") != "strict-origin-when-cross-origin" {
		t.Fatalf("unexpected Referrer-Policy: %q", rr.Header().Get("Referrer-Policy"))
	}
	if !strings.Contains(rr.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("missing strict Content-Security-Policy, got %q", rr.Header().Get("Content-Security-Policy"))
	}

	// Untrusted preflight must not receive permissive CORS headers
	optRR := doReq(t, handler, http.MethodOptions, "/api/v1/nodes", "", map[string]string{
		"Origin": "https://evil.attacker.com",
	}, nil)
	if optRR.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("untrusted preflight reflected Origin: %q", optRR.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestLoginRateLimit(t *testing.T) {
	handler, _ := setupTestServer(t)

	sawRateLimit := false
	for i := 0; i < 15; i++ {
		rr := doReq(t, handler, http.MethodPost, "/api/v1/auth/login", "", nil, map[string]string{
			"email": "admin@nodos.local", "password": "wrong-password",
		})
		if rr.Code == http.StatusTooManyRequests {
			sawRateLimit = true
			if rr.Header().Get("Retry-After") == "" {
				t.Fatal("expected Retry-After header on login 429")
			}
			break
		}
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401 before rate limit, got %d", i+1, rr.Code)
		}
	}
	if !sawRateLimit {
		t.Fatal("expected login rate limiter to return 429 after burst of failed logins")
	}
}

func TestSSRFAndRBACAndDeployLock(t *testing.T) {
	handler, st, srv, tm := setupTestServerFull(t)

	// Log in as seeded owner
	rr := doReq(t, handler, http.MethodPost, "/api/v1/auth/login", "", nil, map[string]string{
		"email": "admin@nodos.local", "password": testAdminPassword,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rr.Code, rr.Body.String())
	}
	var loginRes struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &loginRes)
	ownerTok := loginRes.Token

	// Enroll a node & create a project
	btRR := doReq(t, handler, http.MethodPost, "/api/v1/nodes/bootstrap-token", ownerTok, nil, map[string]string{
		"node_name": "lock-test-vps",
	})
	var btRes struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(btRR.Body.Bytes(), &btRes)

	enrRR := doReq(t, handler, http.MethodPost, "/api/v1/agents/enroll", "", nil, map[string]string{
		"token": btRes.Token, "hostname": "lock-host", "node_name": "lock-test-vps",
	})
	var enrRes struct {
		NodeID string `json:"node_id"`
	}
	_ = json.Unmarshal(enrRR.Body.Bytes(), &enrRes)

	projRR := doReq(t, handler, http.MethodPost, "/api/v1/projects", ownerTok, nil, map[string]any{
		"name":     "Lock Service",
		"repo_url": "github.com/reynboo/lock-service",
		"node_ids": []string{enrRes.NodeID},
	})
	if projRR.Code != http.StatusCreated {
		t.Fatalf("create project failed: %d %s", projRR.Code, projRR.Body.String())
	}
	var projRes struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	_ = json.Unmarshal(projRR.Body.Bytes(), &projRes)

	// 1. SSRF rejection on synthetic API endpoints & alert webhooks
	t.Setenv("NODOS_ALLOW_PRIVATE_TARGETS", "")
	for _, ssrfURL := range []string{
		"http://169.254.169.254/latest/meta-data",
		"file:///etc/passwd",
		"http://127.0.0.1:8080/health",
	} {
		apiRR := doReq(t, handler, http.MethodPost, "/api/v1/apis", ownerTok, nil, map[string]any{
			"name": "SSRF Probe", "url": ssrfURL, "interval_sec": 30, "expected_status": 200,
		})
		if apiRR.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 SSRF block for API check URL %q, got %d (%s)", ssrfURL, apiRR.Code, apiRR.Body.String())
		}

		alertRR := doReq(t, handler, http.MethodPost, "/api/v1/alerts/rules", ownerTok, nil, map[string]any{
			"name": "SSRF Hook", "metric_type": "cpu_pct", "threshold": 80,
			"channel_type": "webhook", "channel_target": ssrfURL,
		})
		if alertRR.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 SSRF block for webhook URL %q, got %d (%s)", ssrfURL, alertRR.Code, alertRR.Body.String())
		}
	}

	// 2. shell_exec RBAC: operator must get 403 Forbidden, owner must pass RBAC gate
	opTok := mintSession(t, st, tm, "u-op-1", "operator")
	opCmdRR := doReq(t, handler, http.MethodPost, "/api/v1/nodes/"+enrRes.NodeID+"/command", opTok, nil, map[string]any{
		"action": "shell_exec", "target": "id",
	})
	if opCmdRR.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for operator shell_exec, got %d (%s)", opCmdRR.Code, opCmdRR.Body.String())
	}

	ownerCmdRR := doReq(t, handler, http.MethodPost, "/api/v1/nodes/"+enrRes.NodeID+"/command", ownerTok, nil, map[string]any{
		"action": "shell_exec", "target": "id",
	})
	if ownerCmdRR.Code == http.StatusForbidden || ownerCmdRR.Code == http.StatusUnauthorized {
		t.Fatalf("expected owner to pass shell_exec RBAC gate, got %d (%s)", ownerCmdRR.Code, ownerCmdRR.Body.String())
	}

	for _, unsafeCmd := range []string{"reboot", "sudo shutdown -h now", "rm -rf /", "systemctl poweroff"} {
		unsafeRR := doReq(t, handler, http.MethodPost, "/api/v1/nodes/"+enrRes.NodeID+"/command", ownerTok, nil, map[string]any{
			"action": "shell_exec", "target": unsafeCmd,
		})
		if unsafeRR.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 Bad Request for unsafe shell_exec %q, got %d (%s)", unsafeCmd, unsafeRR.Code, unsafeRR.Body.String())
		}
	}

	// 3. Deployment concurrency lock returns 409 Conflict when deploy is active
	release, locked := srv.acquireDeployLock(projRes.Project.ID, "production")
	if !locked {
		t.Fatal("expected initial deploy lock acquisition to succeed")
	}
	conflictRR := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+projRes.Project.ID+"/deploy", ownerTok, nil, map[string]any{
		"commit_sha": "deadbeef",
	})
	release()
	if conflictRR.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when concurrent deploy active, got %d (%s)", conflictRR.Code, conflictRR.Body.String())
	}

	// Verify lock released cleanly
	release2, locked2 := srv.acquireDeployLock(projRes.Project.ID, "production")
	if !locked2 {
		t.Fatal("expected deploy lock to be re-acquirable after release")
	}
	release2()
}

func TestInstallScriptAgentDownloadsAndOverviewRanges(t *testing.T) {
	handler, _ := setupTestServer(t)

	// 1. /install.sh serves binary download logic cleanly
	instRR := doReq(t, handler, http.MethodGet, "/install.sh", "", nil, nil)
	if instRR.Code != http.StatusOK {
		t.Fatalf("expected 200 on /install.sh, got %d", instRR.Code)
	}
	body := instRR.Body.String()
	if !strings.Contains(body, "/downloads/nodos-agent-linux-") || !strings.Contains(body, "--config /etc/nodos/agent.json") {
		t.Fatalf("unexpected /install.sh script body: %s", body)
	}

	// 2. Invalid architecture rejected
	badArchRR := doReq(t, handler, http.MethodGet, "/downloads/nodos-agent-linux-ppc64le", "", nil, nil)
	if badArchRR.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unsupported arch, got %d", badArchRR.Code)
	}

	// 3. Valid binary download from NODOS_AGENT_BIN_DIR
	binDir := t.TempDir()
	fakeBin := filepath.Join(binDir, "nodos-agent-linux-amd64")
	if err := os.WriteFile(fakeBin, []byte("ELF-TEST-BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODOS_AGENT_BIN_DIR", binDir)
	dlRR := doReq(t, handler, http.MethodGet, "/downloads/nodos-agent-linux-amd64", "", nil, nil)
	if dlRR.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid binary download, got %d: %s", dlRR.Code, dlRR.Body.String())
	}
	if dlRR.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("expected application/octet-stream, got %q", dlRR.Header().Get("Content-Type"))
	}
	if dlRR.Body.String() != "ELF-TEST-BINARY" {
		t.Fatalf("unexpected binary payload: %q", dlRR.Body.String())
	}

	headRR := doReq(t, handler, http.MethodHead, "/downloads/nodos-agent-linux-amd64", "", nil, nil)
	if headRR.Code != http.StatusOK {
		t.Fatalf("expected 200 on HEAD binary download, got %d", headRR.Code)
	}

	// 4. Overview endpoints accept live, 24h, and 7d ranges and return empty real latency array when no metrics exist
	loginRR := doReq(t, handler, http.MethodPost, "/api/v1/auth/login", "", nil, map[string]string{
		"email": "admin@nodos.local", "password": testAdminPassword,
	})
	if loginRR.Code != http.StatusOK {
		t.Fatalf("login failed: %d", loginRR.Code)
	}
	var loginRes struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(loginRR.Body.Bytes(), &loginRes)

	for _, r := range []string{"live", "24h", "7d"} {
		ovRR := doReq(t, handler, http.MethodGet, "/api/v1/overview?range="+r, loginRes.Token, nil, nil)
		if ovRR.Code != http.StatusOK {
			t.Fatalf("expected 200 for overview range=%s, got %d: %s", r, ovRR.Code, ovRR.Body.String())
		}
		var ov struct {
			LatencyTrendMs []float64 `json:"latency_trend_ms"`
		}
		if err := json.Unmarshal(ovRR.Body.Bytes(), &ov); err != nil {
			t.Fatalf("decode overview range=%s: %v", r, err)
		}
		if ov.LatencyTrendMs == nil || len(ov.LatencyTrendMs) != 0 {
			t.Fatalf("expected empty non-null latency_trend_ms for range=%s, got %#v", r, ov.LatencyTrendMs)
		}
	}
}

func TestTOTP2FAAndScopedWSTicketAndHSTS(t *testing.T) {
	handler, _ := setupTestServer(t)

	loginRR := doReq(t, handler, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"X-Forwarded-Proto": "https",
	}, map[string]string{
		"email": "admin@nodos.local", "password": testAdminPassword,
	})
	if loginRR.Code != http.StatusOK {
		t.Fatalf("login failed: %d", loginRR.Code)
	}
	if hsts := loginRR.Header().Get("Strict-Transport-Security"); hsts == "" {
		t.Fatal("expected Strict-Transport-Security header when X-Forwarded-Proto=https")
	}
	var loginRes struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(loginRR.Body.Bytes(), &loginRes)

	// 1. Setup & enable TOTP
	setupRR := doReq(t, handler, http.MethodPost, "/api/v1/auth/totp/setup", loginRes.Token, nil, nil)
	if setupRR.Code != http.StatusOK {
		t.Fatalf("totp setup failed: %d (%s)", setupRR.Code, setupRR.Body.String())
	}
	var setupRes struct {
		Secret     string `json:"secret"`
		OtpauthURI string `json:"otpauth_uri"`
	}
	_ = json.Unmarshal(setupRR.Body.Bytes(), &setupRes)
	if setupRes.Secret == "" || setupRes.OtpauthURI == "" {
		t.Fatalf("expected non-empty totp secret and uri, got %+v", setupRes)
	}

	code, err := auth.GenerateTOTPCode(setupRes.Secret, time.Now())
	if err != nil {
		t.Fatalf("generate totp code: %v", err)
	}
	enableRR := doReq(t, handler, http.MethodPost, "/api/v1/auth/totp/enable", loginRes.Token, nil, map[string]string{
		"otp": code,
	})
	if enableRR.Code != http.StatusOK {
		t.Fatalf("totp enable failed: %d (%s)", enableRR.Code, enableRR.Body.String())
	}

	// 2. Password login now returns requires_totp + scoped challenge_token
	step1RR := doReq(t, handler, http.MethodPost, "/api/v1/auth/login", "", nil, map[string]string{
		"email": "admin@nodos.local", "password": testAdminPassword,
	})
	if step1RR.Code != http.StatusOK {
		t.Fatalf("step1 login failed: %d", step1RR.Code)
	}
	var step1Res struct {
		RequiresTOTP   bool   `json:"requires_totp"`
		ChallengeToken string `json:"challenge_token"`
		Token          string `json:"token"`
	}
	_ = json.Unmarshal(step1RR.Body.Bytes(), &step1Res)
	if !step1Res.RequiresTOTP || step1Res.ChallengeToken == "" || step1Res.Token != "" {
		t.Fatalf("expected 2FA challenge without session token, got %+v", step1Res)
	}

	// Challenge token must NOT access REST API endpoints
	bypassRR := doReq(t, handler, http.MethodGet, "/api/v1/nodes", step1Res.ChallengeToken, nil, nil)
	if bypassRR.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when using totp_pending token on /api/v1/nodes, got %d", bypassRR.Code)
	}

	// Complete 2FA login
	step2RR := doReq(t, handler, http.MethodPost, "/api/v1/auth/login/totp", "", nil, map[string]string{
		"challenge_token": step1Res.ChallengeToken,
		"otp":             code,
	})
	if step2RR.Code != http.StatusOK {
		t.Fatalf("step2 totp login failed: %d (%s)", step2RR.Code, step2RR.Body.String())
	}
	var step2Res struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(step2RR.Body.Bytes(), &step2Res)
	if step2Res.Token == "" {
		t.Fatal("expected session token after valid TOTP verification")
	}

	// 3. WS ticket is valid ONLY for /ws/live, never for REST API routes
	ticketRR := doReq(t, handler, http.MethodPost, "/api/v1/auth/ws-ticket", step2Res.Token, nil, nil)
	if ticketRR.Code != http.StatusOK {
		t.Fatalf("ws-ticket failed: %d (%s)", ticketRR.Code, ticketRR.Body.String())
	}
	var ticketRes struct {
		Ticket string `json:"ticket"`
	}
	_ = json.Unmarshal(ticketRR.Body.Bytes(), &ticketRes)
	wsScopeCheck := doReq(t, handler, http.MethodGet, "/api/v1/nodes", ticketRes.Ticket, nil, nil)
	if wsScopeCheck.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when using ws_live ticket on REST route, got %d", wsScopeCheck.Code)
	}

	// 4. Disable TOTP
	disableRR := doReq(t, handler, http.MethodPost, "/api/v1/auth/totp/disable", step2Res.Token, nil, map[string]string{
		"password": testAdminPassword,
		"otp":      code,
	})
	if disableRR.Code != http.StatusOK {
		t.Fatalf("totp disable failed: %d (%s)", disableRR.Code, disableRR.Body.String())
	}
}

func TestProjectHealthAuditAndSettings(t *testing.T) {
	t.Setenv("NODOS_ALLOW_PRIVATE_TARGETS", "true")
	handler, st, _, tm := setupTestServerFull(t)

	tok := mintSession(t, st, tm, "u-owner-audit", "owner")

	exposeEnv := true
	mockApp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.env" && exposeEnv {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("DB_PASSWORD=supersecret\nAPI_KEY=12345\n"))
			return
		}
		if r.URL.Path == "/.env" {
			http.NotFound(w, r)
			return
		}
		if !exposeEnv {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "no-referrer")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html><body>OK</body></html>"))
	}))
	defer mockApp.Close()

	// Create project with no app_url first, then update via PATCH
	createRR := doReq(t, handler, http.MethodPost, "/api/v1/projects", tok, nil, map[string]any{
		"name":       "Vibe SaaS",
		"repo_url":   "https://github.com/reyn/vibe-saas",
		"containers": []string{"vibe-web"},
	})
	if createRR.Code != http.StatusCreated {
		t.Fatalf("create project: %d (%s)", createRR.Code, createRR.Body.String())
	}
	var createRes struct {
		Project store.Project `json:"project"`
	}
	_ = json.Unmarshal(createRR.Body.Bytes(), &createRes)

	patchRR := doReq(t, handler, http.MethodPatch, "/api/v1/projects/"+createRes.Project.ID, tok, nil, map[string]any{
		"app_url": mockApp.URL,
	})
	if patchRR.Code != http.StatusOK {
		t.Fatalf("patch project: %d (%s)", patchRR.Code, patchRR.Body.String())
	}

	// First audit must detect leaked /.env and http:// scheme
	audit1RR := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+createRes.Project.ID+"/audit", tok, nil, nil)
	if audit1RR.Code != http.StatusOK {
		t.Fatalf("audit 1 failed: %d (%s)", audit1RR.Code, audit1RR.Body.String())
	}
	var rep1 ProjectAuditReport
	_ = json.Unmarshal(audit1RR.Body.Bytes(), &rep1)
	if rep1.Summary.Fail == 0 {
		t.Fatalf("expected critical failures for exposed .env and plain http, got %+v", rep1)
	}
	var sawEnvLeak bool
	for _, c := range rep1.Checks {
		if c.ID == "secret_leak_probe" && c.Status == "fail" {
			sawEnvLeak = true
		}
	}
	if !sawEnvLeak {
		t.Fatalf("expected secret_leak_probe fail when /.env is exposed, got %+v", rep1.Checks)
	}

	// Fix /.env exposure and add headers, re-audit and verify improvement + GET persistence
	exposeEnv = false
	audit2RR := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+createRes.Project.ID+"/audit", tok, nil, nil)
	if audit2RR.Code != http.StatusOK {
		t.Fatalf("audit 2 failed: %d", audit2RR.Code)
	}
	var rep2 ProjectAuditReport
	_ = json.Unmarshal(audit2RR.Body.Bytes(), &rep2)
	if rep2.Score <= rep1.Score {
		t.Fatalf("expected score to improve after remediation (%d -> %d)", rep1.Score, rep2.Score)
	}

	getRR := doReq(t, handler, http.MethodGet, "/api/v1/projects/"+createRes.Project.ID, tok, nil, nil)
	if getRR.Code != http.StatusOK {
		t.Fatalf("get project failed: %d", getRR.Code)
	}
	var getRes struct {
		Project store.Project       `json:"project"`
		Audit   *ProjectAuditReport `json:"audit"`
	}
	_ = json.Unmarshal(getRR.Body.Bytes(), &getRes)
	if getRes.Audit == nil || getRes.Audit.Score != rep2.Score || getRes.Project.AppURL != mockApp.URL {
		t.Fatalf("expected persisted audit score %d and app_url %s, got %+v", rep2.Score, mockApp.URL, getRes)
	}

	// Switch project to static type: VPS/container/DB checks must be replaced by static/edge checks
	staticPatch := doReq(t, handler, http.MethodPatch, "/api/v1/projects/"+createRes.Project.ID, tok, nil, map[string]any{
		"project_type": "static",
	})
	if staticPatch.Code != http.StatusOK {
		t.Fatalf("patch static failed: %d", staticPatch.Code)
	}
	audit3RR := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+createRes.Project.ID+"/audit", tok, nil, nil)
	if audit3RR.Code != http.StatusOK {
		t.Fatalf("audit 3 failed: %d", audit3RR.Code)
	}
	var rep3 ProjectAuditReport
	_ = json.Unmarshal(audit3RR.Body.Bytes(), &rep3)
	for _, c := range rep3.Checks {
		if c.ID == "vps_health" || c.ID == "container_health" || c.ID == "db_backup" {
			t.Fatalf("static project audit should not include VPS check %q", c.ID)
		}
	}
}

func TestProcessStopPermanentPasswordAndAuditSanitization(t *testing.T) {
	handler, st, _, tm := setupTestServerFull(t)
	ctx := t.Context()

	rawBT, _, err := st.CreateBootstrapToken(ctx, "proc-node", "owner")
	if err != nil {
		t.Fatalf("bootstrap token: %v", err)
	}
	node, _, err := st.ConsumeBootstrapTokenAndEnroll(ctx, rawBT, "proc-host", "proc-node")
	if err != nil {
		t.Fatalf("enroll node: %v", err)
	}

	opTok := mintSession(t, st, tm, "u-op", "operator")
	// Operator cannot call process_stop_permanent
	opRR := doReq(t, handler, http.MethodPost, "/api/v1/nodes/"+node.ID+"/command", opTok, nil, map[string]any{
		"action": "process_stop_permanent", "target": "1234", "args": map[string]string{"password": testAdminPassword},
	})
	if opRR.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for operator, got %d", opRR.Code)
	}

	// Sign in real seeded owner so UserID exists in DB
	loginRR := doReq(t, handler, http.MethodPost, "/api/v1/auth/login", "", nil, map[string]string{
		"email": "admin@nodos.local", "password": testAdminPassword,
	})
	var loginRes struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(loginRR.Body.Bytes(), &loginRes)

	// Empty or wrong password -> 401
	wrongRR := doReq(t, handler, http.MethodPost, "/api/v1/nodes/"+node.ID+"/command", loginRes.Token, nil, map[string]any{
		"action": "process_stop_permanent", "target": "1234", "args": map[string]string{"password": "wrong-password"},
	})
	if wrongRR.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong password, got %d (%s)", wrongRR.Code, wrongRR.Body.String())
	}

	// PID 1 -> 400
	pid1RR := doReq(t, handler, http.MethodPost, "/api/v1/nodes/"+node.ID+"/command", loginRes.Token, nil, map[string]any{
		"action": "process_stop_permanent", "target": "1", "args": map[string]string{"password": testAdminPassword},
	})
	if pid1RR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on PID 1, got %d", pid1RR.Code)
	}

	// Valid owner password passes gate (returns 503 because test node agent is not connected via WS) and must scrub password from audit logs
	okGateRR := doReq(t, handler, http.MethodPost, "/api/v1/nodes/"+node.ID+"/command", loginRes.Token, nil, map[string]any{
		"action": "process_stop_permanent", "target": "4321", "args": map[string]string{"password": testAdminPassword},
	})
	if okGateRR.Code == http.StatusUnauthorized || okGateRR.Code == http.StatusForbidden || okGateRR.Code == http.StatusBadRequest {
		t.Fatalf("expected valid password to pass auth/validation gate, got %d (%s)", okGateRR.Code, okGateRR.Body.String())
	}

	logs, err := st.ListAuditLogs(ctx, 20)
	if err != nil {
		t.Fatalf("list audit logs: %v", err)
	}
	for _, entry := range logs {
		if strings.Contains(entry.Details, testAdminPassword) {
			t.Fatalf("audit log must never contain plaintext password: %+v", entry)
		}
	}
}

func TestProjectAutoDiscoverAPIs(t *testing.T) {
	t.Setenv("NODOS_ALLOW_PRIVATE_TARGETS", "true")
	handler, st, _, tm := setupTestServerFull(t)

	tok := mintSession(t, st, tm, "u-disc", "owner")

	var srvURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/openapi.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"paths":{"/api/items":{"get":{},"post":{}},"/api/items/{id}":{"get":{}}}}`))
		case "/sitemap.xml":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<urlset><url><loc>` + srvURL + `/</loc></url><url><loc>` + srvURL + `/about</loc></url><url><loc>` + srvURL + `/pricing</loc></url><url><loc>` + srvURL + `/logo.png</loc></url></urlset>`))
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><body>SPA</body></html>`))
		}
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	srvURL = ts.URL

	// Creating project with app_url auto-registers primary Home endpoint
	createRR := doReq(t, handler, http.MethodPost, "/api/v1/projects", tok, nil, map[string]any{
		"name":         "AutoApp",
		"project_type": "static",
		"app_url":      srvURL,
	})
	if createRR.Code != http.StatusCreated {
		t.Fatalf("create project failed: %d (%s)", createRR.Code, createRR.Body.String())
	}
	var createRes struct {
		Project store.Project `json:"project"`
	}
	_ = json.Unmarshal(createRR.Body.Bytes(), &createRes)

	// Discover endpoints from OpenAPI, health probe, and sitemap
	disc1RR := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+createRes.Project.ID+"/discover-apis", tok, nil, nil)
	if disc1RR.Code != http.StatusOK {
		t.Fatalf("discover 1 failed: %d (%s)", disc1RR.Code, disc1RR.Body.String())
	}
	var res1 DiscoverAPIsResult
	_ = json.Unmarshal(disc1RR.Body.Bytes(), &res1)
	if res1.AddedCount < 4 {
		t.Fatalf("expected at least 4 newly discovered routes (/healthz, /api/items, /about, /pricing), got %d (%+v)", res1.AddedCount, res1.Endpoints)
	}
	for _, ep := range res1.Endpoints {
		if strings.Contains(ep.URL, "{id}") || strings.HasSuffix(ep.URL, "/logo.png") || strings.HasSuffix(ep.URL, "/status") {
			t.Fatalf("unexpected parameterized/asset/HTML-fallback endpoint registered: %q", ep.URL)
		}
	}

	// Re-running discovery must deduplicate and add 0 duplicates
	disc2RR := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+createRes.Project.ID+"/discover-apis", tok, nil, nil)
	if disc2RR.Code != http.StatusOK {
		t.Fatalf("discover 2 failed: %d", disc2RR.Code)
	}
	var res2 DiscoverAPIsResult
	_ = json.Unmarshal(disc2RR.Body.Bytes(), &res2)
	if res2.AddedCount != 0 || res2.TotalCount != res1.TotalCount {
		t.Fatalf("expected 0 new routes on second discovery, got added=%d total=%d (want %d)", res2.AddedCount, res2.TotalCount, res1.TotalCount)
	}
}

func TestProjectAutoLinkDockerAndManualAssign(t *testing.T) {
	handler, st, _, tm := setupTestServerFull(t)
	ctx := t.Context()

	rawBT, _, err := st.CreateBootstrapToken(ctx, "docker-node", "owner")
	if err != nil {
		t.Fatalf("bootstrap token: %v", err)
	}
	node, _, err := st.ConsumeBootstrapTokenAndEnroll(ctx, rawBT, "docker-host", "docker-node")
	if err != nil {
		t.Fatalf("enroll node: %v", err)
	}

	tok := mintSession(t, st, tm, "u-docker", "owner")

	// Create Beta project first so label matching on metrics ingest can bind beta-worker to Beta App
	betaRR := doReq(t, handler, http.MethodPost, "/api/v1/projects", tok, nil, map[string]any{
		"name":         "Beta App",
		"slug":         "beta-app",
		"project_type": "vps",
	})
	if betaRR.Code != http.StatusCreated {
		t.Fatalf("create beta project failed: %d (%s)", betaRR.Code, betaRR.Body.String())
	}
	var betaRes struct {
		Project store.Project `json:"project"`
	}
	_ = json.Unmarshal(betaRR.Body.Bytes(), &betaRes)

	if err := st.SaveMetricsBatch(ctx, node.ID, protocol.MetricsBatchPayload{
		Host: protocol.HostMetrics{Time: time.Now().UTC(), CPUPct: 12.5},
		Containers: []protocol.ContainerInfo{
			{ID: "cid-alpha", Name: "/alpha-api", Image: "ghcr.io/test/alpha:latest", State: "running", Status: "Up 2m", MemLimit: 512},
			{ID: "cid-beta", Name: "/beta-worker", Image: "busybox:latest", State: "running", Status: "Up 2m", MemLimit: 256, Labels: map[string]string{"nodos.project": "beta-app"}},
			{ID: "cid-redis", Name: "/redis-shared", Image: "redis:7-alpine", State: "running", Status: "Up 2m", MemLimit: 256},
		},
	}); err != nil {
		t.Fatalf("save metrics batch: %v", err)
	}

	// Create Alpha App (no containers explicitly passed; auto-link should detect alpha-api + populate node_ids)
	alphaRR := doReq(t, handler, http.MethodPost, "/api/v1/projects", tok, nil, map[string]any{
		"name":         "Alpha App",
		"project_type": "vps",
		"repo_url":     "https://github.com/test/alpha.git",
	})
	if alphaRR.Code != http.StatusCreated {
		t.Fatalf("create alpha project failed: %d (%s)", alphaRR.Code, alphaRR.Body.String())
	}
	var alphaCreateRes struct {
		Project store.Project `json:"project"`
	}
	_ = json.Unmarshal(alphaRR.Body.Bytes(), &alphaCreateRes)
	alphaID := alphaCreateRes.Project.ID
	if len(alphaCreateRes.Project.NodeIDs) != 1 || alphaCreateRes.Project.NodeIDs[0] != node.ID {
		t.Fatalf("expected alpha node_ids=[%s], got %+v", node.ID, alphaCreateRes.Project.NodeIDs)
	}

	// Verify GET /projects/{id} returns alpha-api and NOT beta-worker or redis-shared
	detailRR := doReq(t, handler, http.MethodGet, "/api/v1/projects/"+alphaID, tok, nil, nil)
	if detailRR.Code != http.StatusOK {
		t.Fatalf("get alpha project failed: %d", detailRR.Code)
	}
	var detailRes struct {
		Containers []store.ContainerRecord `json:"containers"`
	}
	_ = json.Unmarshal(detailRR.Body.Bytes(), &detailRes)
	if len(detailRes.Containers) != 1 || detailRes.Containers[0].Name != "alpha-api" {
		t.Fatalf("expected only alpha-api linked to Alpha App, got %+v", detailRes.Containers)
	}

	// Re-running auto-link-docker must be idempotent (linked_count == 0, total_count == 1)
	linkAgainRR := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+alphaID+"/auto-link-docker", tok, nil, nil)
	if linkAgainRR.Code != http.StatusOK {
		t.Fatalf("auto-link-docker failed: %d (%s)", linkAgainRR.Code, linkAgainRR.Body.String())
	}
	var linkAgain AutoLinkDockerResult
	_ = json.Unmarshal(linkAgainRR.Body.Bytes(), &linkAgain)
	if linkAgain.LinkedCount != 0 || linkAgain.TotalCount != 1 {
		t.Fatalf("expected idempotent auto-link linked=0 total=1, got linked=%d total=%d", linkAgain.LinkedCount, linkAgain.TotalCount)
	}

	// Locate redis-shared and beta-worker in /docker/containers
	listRR := doReq(t, handler, http.MethodGet, "/api/v1/docker/containers", tok, nil, nil)
	if listRR.Code != http.StatusOK {
		t.Fatalf("list containers failed: %d", listRR.Code)
	}
	var listRes struct {
		Items []store.ContainerRecord `json:"items"`
	}
	_ = json.Unmarshal(listRR.Body.Bytes(), &listRes)
	var redisRowID string
	for _, c := range listRes.Items {
		if c.Name == "beta-worker" && c.ProjectID != betaRes.Project.ID {
			t.Fatalf("expected beta-worker matched to Beta App via nodos.project label, got %q", c.ProjectID)
		}
		if c.Name == "redis-shared" {
			redisRowID = c.ID
		}
	}
	if redisRowID == "" {
		t.Fatal("redis-shared container row not found")
	}

	// Manual link redis-shared -> Alpha App
	assignRR := doReq(t, handler, http.MethodPatch, "/api/v1/docker/containers/"+redisRowID+"/project", tok, nil, map[string]any{
		"project_id": alphaID,
	})
	if assignRR.Code != http.StatusOK {
		t.Fatalf("manual assign failed: %d (%s)", assignRR.Code, assignRR.Body.String())
	}
	var assignRes struct {
		Container store.ContainerRecord `json:"container"`
	}
	_ = json.Unmarshal(assignRR.Body.Bytes(), &assignRes)
	if assignRes.Container.ProjectID != alphaID {
		t.Fatalf("expected redis-shared linked to %s, got %q", alphaID, assignRes.Container.ProjectID)
	}

	// Unlink redis-shared -> ""
	unlinkRR := doReq(t, handler, http.MethodPatch, "/api/v1/docker/containers/"+redisRowID+"/project", tok, nil, map[string]any{
		"project_id": "",
	})
	if unlinkRR.Code != http.StatusOK {
		t.Fatalf("manual unlink failed: %d (%s)", unlinkRR.Code, unlinkRR.Body.String())
	}
	var unlinkRes struct {
		Container store.ContainerRecord `json:"container"`
	}
	_ = json.Unmarshal(unlinkRR.Body.Bytes(), &unlinkRes)
	if unlinkRes.Container.ProjectID != "" {
		t.Fatalf("expected redis-shared project_id empty after unlink, got %q", unlinkRes.Container.ProjectID)
	}
}

func TestProjectAutoDiscoverDatabasesAndAssign(t *testing.T) {
	handler, st, _, tm := setupTestServerFull(t)
	ctx := t.Context()

	rawBT, _, err := st.CreateBootstrapToken(ctx, "db-node", "owner")
	if err != nil {
		t.Fatalf("bootstrap token: %v", err)
	}
	node, _, err := st.ConsumeBootstrapTokenAndEnroll(ctx, rawBT, "db-host", "db-node")
	if err != nil {
		t.Fatalf("enroll node: %v", err)
	}

	if err := st.SaveMetricsBatch(ctx, node.ID, protocol.MetricsBatchPayload{
		Host: protocol.HostMetrics{Time: time.Now().UTC(), CPUPct: 9.0},
		Containers: []protocol.ContainerInfo{
			{ID: "cid-pg", Name: "/shop_db", Image: "postgres:16-alpine", State: "running", Status: "Up 5m", MemLimit: 512},
			{ID: "cid-rd", Name: "/shop_redis", Image: "redis:7-alpine", State: "running", Status: "Up 5m", MemLimit: 256},
			{ID: "cid-web", Name: "/shop_web", Image: "nginx:alpine", State: "running", Status: "Up 5m", MemLimit: 128},
		},
	}); err != nil {
		t.Fatalf("save metrics batch: %v", err)
	}

	tok := mintSession(t, st, tm, "u-db-owner", "owner")

	// Create Shop App (VPS project); auto-link Docker + DB discovery should bind shop_db and shop_redis
	createRR := doReq(t, handler, http.MethodPost, "/api/v1/projects", tok, nil, map[string]any{
		"name":         "Shop App",
		"project_type": "vps",
		"repo_url":     "https://github.com/test/shop.git",
	})
	if createRR.Code != http.StatusCreated {
		t.Fatalf("create project failed: %d (%s)", createRR.Code, createRR.Body.String())
	}
	var createRes struct {
		Project store.Project `json:"project"`
	}
	_ = json.Unmarshal(createRR.Body.Bytes(), &createRes)
	shopID := createRes.Project.ID

	// GET /api/v1/projects/{id} must include both auto-detected databases
	detailRR := doReq(t, handler, http.MethodGet, "/api/v1/projects/"+shopID, tok, nil, nil)
	if detailRR.Code != http.StatusOK {
		t.Fatalf("get project detail failed: %d", detailRR.Code)
	}
	var detailRes struct {
		Databases []store.DatabaseRecord `json:"databases"`
	}
	_ = json.Unmarshal(detailRR.Body.Bytes(), &detailRes)
	if len(detailRes.Databases) != 2 {
		t.Fatalf("expected 2 auto-detected databases, got %d (%+v)", len(detailRes.Databases), detailRes.Databases)
	}
	seenHosts := map[string]string{}
	for _, d := range detailRes.Databases {
		seenHosts[d.Host] = d.Engine
		if d.Name == "shop_web" {
			t.Fatalf("non-DB container shop_web should not be registered as a database")
		}
	}
	if seenHosts["docker:shop_db"] != "postgres" || seenHosts["docker:shop_redis"] != "redis" {
		t.Fatalf("unexpected discovered DBs: %+v", seenHosts)
	}

	// Re-running project DB discovery must be idempotent (added_count == 0, total_count == 2)
	discRR := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+shopID+"/discover-databases", tok, nil, nil)
	if discRR.Code != http.StatusOK {
		t.Fatalf("discover-databases failed: %d (%s)", discRR.Code, discRR.Body.String())
	}
	var discRes DiscoverDatabasesResult
	_ = json.Unmarshal(discRR.Body.Bytes(), &discRes)
	if discRes.AddedCount != 0 || discRes.TotalCount != 2 {
		t.Fatalf("expected idempotent added=0 total=2, got added=%d total=%d", discRes.AddedCount, discRes.TotalCount)
	}

	// Unlink and re-link via PATCH /api/v1/databases/{dbId}/project
	dbID := detailRes.Databases[0].ID
	unlinkRR := doReq(t, handler, http.MethodPatch, "/api/v1/databases/"+dbID+"/project", tok, nil, map[string]any{
		"project_id": "",
	})
	if unlinkRR.Code != http.StatusOK {
		t.Fatalf("unlink database failed: %d (%s)", unlinkRR.Code, unlinkRR.Body.String())
	}
	var unlinkRes struct {
		Database store.DatabaseRecord `json:"database"`
	}
	_ = json.Unmarshal(unlinkRR.Body.Bytes(), &unlinkRes)
	if unlinkRes.Database.ProjectID != "" {
		t.Fatalf("expected empty project_id after unlink, got %q", unlinkRes.Database.ProjectID)
	}

	relinkRR := doReq(t, handler, http.MethodPatch, "/api/v1/databases/"+dbID+"/project", tok, nil, map[string]any{
		"project_id": shopID,
	})
	if relinkRR.Code != http.StatusOK {
		t.Fatalf("relink database failed: %d (%s)", relinkRR.Code, relinkRR.Body.String())
	}
	var relinkRes struct {
		Database store.DatabaseRecord `json:"database"`
	}
	_ = json.Unmarshal(relinkRR.Body.Bytes(), &relinkRes)
	if relinkRes.Database.ProjectID != shopID {
		t.Fatalf("expected project_id %q after relink, got %q", shopID, relinkRes.Database.ProjectID)
	}
}
