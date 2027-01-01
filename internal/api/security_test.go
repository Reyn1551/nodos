package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/store"
)

func TestHostSecurityChangesBecomeEvents(t *testing.T) {
	_, st, srv, _ := setupTestServerFull(t)
	ctx := t.Context()
	raw, _, _ := st.CreateBootstrapToken(ctx, "web-1", "owner")
	node, _, err := st.ConsumeBootstrapTokenAndEnroll(ctx, raw, "h", "web-1")
	if err != nil {
		t.Fatal(err)
	}
	snap := protocol.HostSecurity{SSHLogRead: true,
		AcceptedLogins: []protocol.SSHSource{{IP: "203.0.113.1", User: "root", LastAt: time.Now()}},
		ListeningPorts: []protocol.ListeningPort{{Proto: "tcp", Port: 22, Public: true}}}
	events := func() []store.SecurityEvent {
		e, _ := st.ListSecurityEvents(ctx, time.Now().Add(-time.Hour), 50)
		return e
	}
	srv.processHostSecurity(ctx, node.ID, snap)
	srv.processHostSecurity(ctx, node.ID, snap)
	if e := events(); len(e) != 0 {
		t.Fatalf("baseline must be quiet, got %+v", e)
	}
	next := snap
	next.AcceptedLogins = append(next.AcceptedLogins, protocol.SSHSource{IP: "198.51.100.9", User: "root", LastAt: time.Now()})
	next.ListeningPorts = append(next.ListeningPorts, protocol.ListeningPort{Proto: "tcp", Port: 4444, Public: true}, protocol.ListeningPort{Proto: "tcp", Port: 9000})
	srv.processHostSecurity(ctx, node.ID, next)
	srv.processHostSecurity(ctx, node.ID, snap) // the port closes
	srv.processHostSecurity(ctx, node.ID, next) // and opens again: not reported twice
	kinds := map[string]int{}
	for _, e := range events() {
		kinds[e.Kind]++
	}
	if kinds["ssh_login_new_ip"] != 1 || kinds["port_opened"] != 1 || len(kinds) != 2 {
		t.Fatalf("got %v", kinds)
	}
}

func TestNewSSHKeyRaisesOneEvent(t *testing.T) {
	_, st, srv, _ := setupTestServerFull(t)
	ctx := t.Context()
	raw, _, _ := st.CreateBootstrapToken(ctx, "web-1", "owner")
	node, _, err := st.ConsumeBootstrapTokenAndEnroll(ctx, raw, "h", "web-1")
	if err != nil {
		t.Fatal(err)
	}
	key := func(user, fp string) protocol.SSHKey {
		return protocol.SSHKey{User: user, Type: "ssh-ed25519", Fingerprint: fp, Comment: "a\nb"}
	}
	count := func() (n int) {
		events, _ := st.ListSecurityEvents(ctx, time.Now().Add(-time.Hour), 50)
		for _, e := range events {
			if e.Kind == "ssh_key_added" {
				n++
			}
		}
		return n
	}
	send := func(read bool, keys ...protocol.SSHKey) {
		srv.processHostSecurity(ctx, node.ID, protocol.HostSecurity{SSHKeysRead: read, SSHKeys: keys})
	}
	send(false) // an old agent reports no keys
	send(true, key("root", "A"))
	if count() != 0 {
		t.Fatal("keys that were there before the first full list are not new")
	}
	send(true, key("root", "A"), key("root", "B"), key("root", "B"))
	send(true, key("root", "A"), key("root", "B"))
	if count() != 1 {
		t.Fatalf("one added key, %d events", count())
	}
	send(false)
	send(true, key("root", "A"), key("root", "B"), key("dev", "A"))
	if count() != 1 {
		t.Fatal("a list after a failed read has nothing to compare with")
	}
	send(true, key("root", "A"), key("root", "B"), key("dev", "A"), key("dev", "C"))
	if count() != 2 {
		t.Fatalf("%d events", count())
	}
}

func TestOSUpdateCommandNeedsAdminAndKnownScope(t *testing.T) {
	h, st, _, tm := setupTestServerFull(t)
	admin, operator, viewer := mintSession(t, st, tm, "u-ad", "admin"), mintSession(t, st, tm, "u-op", "operator"), mintSession(t, st, tm, "u-vi", "viewer")
	send := func(tok, action, scope string) int {
		return doReq(t, h, http.MethodPost, "/api/v1/nodes/n1/command", tok, nil, map[string]any{"action": action, "args": map[string]string{"scope": scope}}).Code
	}
	for name, c := range map[string]struct {
		tok, action, scope string
		want               int
	}{
		"viewer":           {viewer, "os_update_start", "security", http.StatusForbidden},
		"operator":         {operator, "os_update_start", "security", http.StatusForbidden},
		"unknown scope":    {admin, "os_update_start", "all; reboot", http.StatusBadRequest},
		"no scope":         {admin, "os_update_start", "", http.StatusBadRequest},
		"admin, offline":   {admin, "os_update_start", "security", http.StatusServiceUnavailable},
		"operator, status": {operator, "os_update_status", "", http.StatusServiceUnavailable},
	} {
		if got := send(c.tok, c.action, c.scope); got != c.want {
			t.Errorf("%s: got %d, want %d", name, got, c.want)
		}
	}
	// Writing a compose file is root access too.
	if rr := doReq(t, h, http.MethodPut, "/api/v1/docker/n1/compose", operator, nil, map[string]any{"path": "/srv/a/docker-compose.yml", "content": "x"}); rr.Code != http.StatusForbidden {
		t.Errorf("operator wrote a compose file: %d", rr.Code)
	}
	if rr := doReq(t, h, http.MethodGet, "/api/v1/incidents/trend?days=30", viewer, nil, nil); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"top":[]`) {
		t.Errorf("trend: %d %s", rr.Code, rr.Body)
	}
}

func TestSecurityOverviewAndAcceptedRisk(t *testing.T) {
	h, st, srv, tm := setupTestServerFull(t)
	ctx := t.Context()
	raw, _, _ := st.CreateBootstrapToken(ctx, "web-1", "owner")
	node, _, _ := st.ConsumeBootstrapTokenAndEnroll(ctx, raw, "h", "web-1")
	srv.processHostSecurity(ctx, node.ID, protocol.HostSecurity{SSHRootLogin: "yes", SSHPasswordAuth: "yes", Firewall: "inactive", Fail2ban: "active"})
	_, tok := login(t, h, testAdminPassword)

	counts := func() map[string]int {
		var res struct {
			Counts map[string]int `json:"counts"`
		}
		rr := doReq(t, h, http.MethodGet, "/api/v1/security", tok, nil, nil)
		if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
			t.Fatalf("%v: %s", err, rr.Body)
		}
		return res.Counts
	}
	if c := counts(); c["critical"] != 1 || c["warning"] != 1 {
		t.Fatalf("before: %v", c)
	}
	key := "finding:" + node.ID + ":ssh_root_password"
	operator := mintSession(t, st, tm, "u-op", "operator")
	if rr := doReq(t, h, http.MethodPost, "/api/v1/dismissals", operator, nil, map[string]any{"key": key, "reason": "x"}); rr.Code != http.StatusForbidden {
		t.Fatalf("operator accepted a risk: %d", rr.Code)
	}
	if rr := doReq(t, h, http.MethodPost, "/api/v1/dismissals", tok, nil, map[string]any{"key": key}); rr.Code != http.StatusBadRequest {
		t.Fatalf("a reason is required: %d", rr.Code)
	}
	if rr := doReq(t, h, http.MethodPost, "/api/v1/dismissals", tok, nil, map[string]any{"key": key, "reason": "lab machine"}); rr.Code != http.StatusOK {
		t.Fatalf("dismiss: %d %s", rr.Code, rr.Body)
	}
	if c := counts(); c["critical"] != 0 || c["accepted"] != 1 {
		t.Fatalf("after accepting: %v", c)
	}
	doReq(t, h, http.MethodPost, "/api/v1/dismissals/restore", tok, nil, map[string]any{"key": key})
	if c := counts(); c["critical"] != 1 {
		t.Fatalf("after restoring: %v", c)
	}
}

func TestInboxHidesOnlyNonCriticalItems(t *testing.T) {
	h, st, srv, _ := setupTestServerFull(t)
	_, tok := login(t, h, testAdminPassword)
	srv.weakAdmin.Store(true)
	for _, id := range []string{"setup:notify", "security:default-password"} {
		if rr := doReq(t, h, http.MethodPost, "/api/v1/dismissals", tok, nil, map[string]any{"key": "inbox:" + id, "days": 7}); rr.Code != http.StatusOK {
			t.Fatalf("%s: %d", id, rr.Code)
		}
	}
	box := srv.buildInbox(t.Context(), time.Now().UTC())
	visible := map[string]bool{}
	for _, it := range box.Items {
		visible[it.ID] = true
	}
	if visible["setup:notify"] || !visible["security:default-password"] || len(box.Hidden) != 1 {
		t.Fatalf("visible=%v hidden=%+v", visible, box.Hidden)
	}
	_ = st.Restore(t.Context(), "inbox:setup:notify")
	if box := srv.buildInbox(t.Context(), time.Now().UTC()); len(box.Hidden) != 0 {
		t.Fatal("restore did not bring the item back")
	}
}

func TestLiveAuditChecks(t *testing.T) {
	bad := true
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if bad {
			w.Header().Set("Server", "nginx/1.18.0")
			w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "x"})
			switch r.URL.Path {
			case "/backup.sql":
				_, _ = w.Write([]byte("-- PostgreSQL database dump\nCREATE TABLE users"))
				return
			case "/.git/config":
				_, _ = w.Write([]byte("[core]\n\tbare = false"))
				return
			}
		} else {
			w.Header().Set("Content-Security-Policy", "default-src 'self'")
		}
		// Like many single-page apps, every other path answers 200 with the home page.
		_, _ = w.Write([]byte("<!doctype html><html>[core] CREATE TABLE DB_PASSWORD</html>"))
	}))
	defer site.Close()

	run := func() map[string]string {
		resp, err := http.Get(site.URL)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		out := map[string]string{}
		for _, c := range liveSecurityChecks(t.Context(), site.URL, resp, true, time.Now()) {
			out[c.ID] = c.Status
		}
		return out
	}
	got := run()
	for id, want := range map[string]string{"cors_policy": "fail", "cookie_flags": "warn", "csp": "warn", "info_disclosure": "warn"} {
		if got[id] != want {
			t.Errorf("%s: want %s, got %q", id, want, got[id])
		}
	}
	if files := strings.Join(probeExposedFiles(t.Context(), site.URL, true), ","); files != "/.git/config,/backup.sql" {
		t.Errorf("exposed files: %q", files)
	}
	bad = false
	got = run()
	for _, id := range []string{"cors_policy", "csp", "info_disclosure"} {
		if got[id] != "pass" {
			t.Errorf("clean site, %s: %q", id, got[id])
		}
	}
	if files := probeExposedFiles(t.Context(), site.URL, true); len(files) != 0 {
		t.Errorf("home page mistaken for a leak: %v", files)
	}
}

func TestAcceptedAuditRiskRescoresAndUpgradeIsNotARegression(t *testing.T) {
	h, st, _, _ := setupTestServerFull(t)
	_, tok := login(t, h, testAdminPassword)
	p, _, err := st.CreateProject(t.Context(), store.CreateProjectInput{Name: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	var before ProjectAuditReport
	_ = json.Unmarshal(doReq(t, h, http.MethodPost, "/api/v1/projects/"+p.ID+"/audit", tok, nil, nil).Body.Bytes(), &before)
	if rr := doReq(t, h, http.MethodPost, "/api/v1/dismissals", tok, nil, map[string]any{"key": auditKey(p.ID, "db_backup"), "reason": "no database"}); rr.Code != http.StatusOK {
		t.Fatalf("accept: %d %s", rr.Code, rr.Body)
	}
	got, _ := st.GetProject(t.Context(), p.ID)
	if got.HealthScore != before.Score+7 {
		t.Fatalf("want %d, got %d", before.Score+7, got.HealthScore)
	}
	trend, _ := st.ListAuditScores(t.Context(), p.ID, 10)
	if len(trend) != 1 {
		t.Fatalf("want one trend point, got %d", len(trend))
	}

	old := ProjectAuditReport{Version: 0, Checks: []ProjectAuditCheck{{ID: "a", Status: "pass"}}}
	cur := ProjectAuditReport{Version: 2, Checks: []ProjectAuditCheck{{ID: "a", Status: "fail"}, {ID: "brand_new", Status: "fail"}}}
	if f := newFailures(old, cur); len(f) != 1 || f[0].ID != "a" {
		t.Fatalf("got %+v", f)
	}
}

func TestEndpointEditPauseAndHistory(t *testing.T) {
	t.Setenv("NODOS_ALLOW_PRIVATE_TARGETS", "true")
	h, _ := setupTestServer(t)
	site := httptest.NewServer(http.NotFoundHandler())
	defer site.Close()
	_, tok := login(t, h, testAdminPassword)
	var made struct{ Endpoint store.APIEndpoint }
	_ = json.Unmarshal(doReq(t, h, http.MethodPost, "/api/v1/apis", tok, nil, map[string]any{"name": "Shop", "url": site.URL, "expected_status": 404}).Body.Bytes(), &made)
	path := "/api/v1/apis/" + made.Endpoint.ID
	if rr := doReq(t, h, http.MethodPost, path+"/check", tok, nil, nil); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"healthy"`) {
		t.Fatalf("check now: %d %s", rr.Code, rr.Body)
	}
	if rr := doReq(t, h, http.MethodPatch, path, tok, nil, map[string]any{"interval_sec": 1}); rr.Code != http.StatusBadRequest {
		t.Fatalf("bad interval accepted: %d", rr.Code)
	}
	if rr := doReq(t, h, http.MethodPatch, path, tok, nil, map[string]any{"paused": true, "name": "Shop 2"}); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"paused":true`) {
		t.Fatalf("pause: %d %s", rr.Code, rr.Body)
	}
	if rr := doReq(t, h, http.MethodPost, path+"/check", tok, nil, nil); rr.Code != http.StatusConflict {
		t.Fatalf("paused check ran: %d", rr.Code)
	}
	var hist struct {
		Buckets []store.UptimeBucket `json:"buckets"`
	}
	_ = json.Unmarshal(doReq(t, h, http.MethodGet, path+"/history?range=30d", tok, nil, nil).Body.Bytes(), &hist)
	if len(hist.Buckets) != 30 || hist.Buckets[29].Checks != 1 {
		t.Fatalf("history: %+v", hist.Buckets)
	}
}

func TestAgentVersionCompare(t *testing.T) {
	for v, want := range map[string]bool{"1.1.0": true, "1.0": true, protocol.AgentVersion: false, "9.0.0": false, "": false} {
		if got := agentOutdated(v); got != want {
			t.Errorf("%q: want %v, got %v", v, want, got)
		}
	}
}

func TestAgentDownloadChecksumAndInstallScript(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nodos-agent-linux-amd64"), []byte("abc"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODOS_AGENT_BIN_DIR", dir)
	h, _ := setupTestServer(t)
	rr := doReq(t, h, http.MethodGet, "/downloads/nodos-agent-linux-amd64.sha256", "", nil, nil)
	if !strings.HasPrefix(rr.Body.String(), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad  nodos-agent-linux-amd64") {
		t.Fatalf("checksum: %d %s", rr.Code, rr.Body)
	}
	if rr := doReq(t, h, http.MethodGet, "/downloads/nodos-agent-linux-amd64", "", nil, nil); rr.Body.String() != "abc" {
		t.Fatalf("binary: %d", rr.Code)
	}
	script := doReq(t, h, http.MethodGet, "/install.sh", "", nil, nil).Body.String()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh to parse the script")
	}
	cmd := exec.Command(sh, "-n")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install.sh does not parse: %v %s", err, out)
	}
	// apt maps about 57 MB of package cache, so a new unit needs more than the old 48M,
	// and an update has to raise that old default before it restarts the agent.
	raise, restart := strings.Index(script, `sed -i 's/^MemoryMax=48M$/MemoryMax=160M/'`), strings.Index(script, "systemctl restart nodos-agent")
	if !strings.Contains(script, "\nMemoryMax=160M\n") || strings.Contains(script, "\nMemoryMax=48M\n") || raise < 0 || restart < raise {
		t.Fatal("install.sh must set MemoryMax=160M on install and raise the old 48M on update")
	}
}

func TestProjectRenameAndSecretDelete(t *testing.T) {
	h, st, _, tm := setupTestServerFull(t)
	_, tok := login(t, h, testAdminPassword)
	rr := doReq(t, h, http.MethodPost, "/api/v1/projects", tok, nil, map[string]any{"name": "Shop"})
	var created struct{ Project store.Project }
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil || created.Project.ID == "" {
		t.Fatalf("create: %d %s", rr.Code, rr.Body)
	}
	base := "/api/v1/projects/" + created.Project.ID
	if rr := doReq(t, h, http.MethodPatch, base, tok, nil, map[string]any{"name": "  "}); rr.Code != http.StatusBadRequest {
		t.Fatalf("empty name accepted: %d", rr.Code)
	}
	doReq(t, h, http.MethodPatch, base, tok, nil, map[string]any{"name": "Shop 2"})
	doReq(t, h, http.MethodPatch, base, tok, nil, map[string]any{"repo_url": "https://example.com/r"})
	if p, _ := st.GetProject(t.Context(), created.Project.ID); p.Name != "Shop 2" || p.RepoURL != "https://example.com/r" {
		t.Fatalf("got %+v", p)
	}

	doReq(t, h, http.MethodPut, base+"/secrets", tok, nil, map[string]any{"key_name": "TOKEN", "value": "v"})
	list := func() []store.SecretEntry {
		var res struct{ Items []store.SecretEntry }
		_ = json.Unmarshal(doReq(t, h, http.MethodGet, base+"/secrets", tok, nil, nil).Body.Bytes(), &res)
		return res.Items
	}
	items := list()
	if len(items) != 1 {
		t.Fatalf("secrets: %+v", items)
	}
	path := base + "/secrets/" + items[0].ID
	if rr := doReq(t, h, http.MethodDelete, path, mintSession(t, st, tm, "u-op2", "operator"), nil, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("operator deleted a secret: %d", rr.Code)
	}
	if rr := doReq(t, h, http.MethodDelete, "/api/v1/projects/other/secrets/"+items[0].ID, tok, nil, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("wrong project: %d", rr.Code)
	}
	if rr := doReq(t, h, http.MethodDelete, path, tok, nil, nil); rr.Code != http.StatusOK || len(list()) != 0 {
		t.Fatalf("delete: %d", rr.Code)
	}
}
