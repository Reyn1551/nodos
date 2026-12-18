package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reynboo/nodos/internal/monitor"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/store"
)

// fakeCommander stands in for the agent hub: it records requests and answers through handle.
type fakeCommander struct {
	mu        sync.Mutex
	connected bool
	calls     []protocol.CommandRequest
	handle    func(req protocol.CommandRequest) (*protocol.CommandResponse, error)
}

func (f *fakeCommander) SendCommand(_ context.Context, _ string, req protocol.CommandRequest) (*protocol.CommandResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	h := f.handle
	f.mu.Unlock()
	if h == nil {
		return nil, errors.New("no handler")
	}
	return h(req)
}

func (f *fakeCommander) IsNodeConnected(string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connected
}

func (f *fakeCommander) actions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.calls))
	for _, c := range f.calls {
		out = append(out, c.Action+":"+c.Args["commit_sha"]+c.Args["trigger"])
	}
	return out
}

func (f *fakeCommander) lastCall(action string) (protocol.CommandRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].Action == action {
			return f.calls[i], true
		}
	}
	return protocol.CommandRequest{}, false
}

func dataJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func loginOwner(t *testing.T, handler http.Handler) string {
	t.Helper()
	rr := doReq(t, handler, http.MethodPost, "/api/v1/auth/login", "", nil, map[string]string{
		"email": "admin@nodos.local", "password": testAdminPassword,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &res)
	return res.Token
}

func enrollTestNode(t *testing.T, handler http.Handler, tok, name string) string {
	t.Helper()
	bt := doReq(t, handler, http.MethodPost, "/api/v1/nodes/bootstrap-token", tok, nil, map[string]string{"node_name": name})
	var btRes struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(bt.Body.Bytes(), &btRes)
	enr := doReq(t, handler, http.MethodPost, "/api/v1/agents/enroll", "", nil, map[string]string{
		"token": btRes.Token, "hostname": name, "node_name": name,
	})
	var enrRes struct {
		NodeID string `json:"node_id"`
	}
	_ = json.Unmarshal(enr.Body.Bytes(), &enrRes)
	if enrRes.NodeID == "" {
		t.Fatalf("enroll failed: %d %s", enr.Code, enr.Body.String())
	}
	return enrRes.NodeID
}

func waitDeployment(t *testing.T, handler http.Handler, tok, id string) store.Deployment {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		rr := doReq(t, handler, http.MethodGet, "/api/v1/deployments/"+id, tok, nil, nil)
		var res struct {
			Deployment store.Deployment `json:"deployment"`
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &res)
		if res.Deployment.Status != "" && res.Deployment.Status != "running" {
			return res.Deployment
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("deployment %s did not finish", id)
	return store.Deployment{}
}

const (
	commitA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	commitB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	commitC = "cccccccccccccccccccccccccccccccccccccccc"
)

func TestDeployHealthCheckAndAutoRollback(t *testing.T) {
	t.Setenv("NODOS_ALLOW_PRIVATE_TARGETS", "true")
	oldPoll := healthPollInterval
	healthPollInterval = 20 * time.Millisecond
	t.Cleanup(func() { healthPollInterval = oldPoll })

	handler, st, srv, _ := setupTestServerFull(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.baseCtx = ctx

	var notes []monitor.Message
	var notesMu sync.Mutex
	srv.notifier.Send = func(_ context.Context, _ monitor.Channel, msg monitor.Message) error {
		notesMu.Lock()
		notes = append(notes, msg)
		notesMu.Unlock()
		return nil
	}
	go srv.notifier.Run(ctx)

	var healthy atomic.Bool
	healthy.Store(true)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if healthy.Load() {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer app.Close()

	tok := loginOwner(t, handler)
	rr := doReq(t, handler, http.MethodPut, "/api/v1/settings", tok, nil, map[string]any{
		"deploy_health_timeout_sec": 1,
		"notify":                    map[string]string{"channel_type": "webhook", "channel_target": app.URL + "/hook"},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("settings update failed: %d %s", rr.Code, rr.Body.String())
	}

	nodeID := enrollTestNode(t, handler, tok, "deploy-vps")
	fake := &fakeCommander{connected: true}
	srv.commander = fake
	current := commitA
	var curMu sync.Mutex
	fake.handle = func(req protocol.CommandRequest) (*protocol.CommandResponse, error) {
		if req.Action != "deploy_run" {
			return nil, errors.New("unexpected action " + req.Action)
		}
		curMu.Lock()
		defer curMu.Unlock()
		prev := current
		target := req.Args["commit_sha"]
		if target == "" {
			target = commitB
		}
		current = target
		// Commit C is broken; anything else serves fine.
		healthy.Store(target != commitC)
		return &protocol.CommandResponse{Success: true, Stdout: "compose up ok\n",
			Data: dataJSON(t, map[string]any{"previous_commit": prev, "deployed_commit": target, "git": true})}, nil
	}

	pr := doReq(t, handler, http.MethodPost, "/api/v1/projects", tok, nil, map[string]any{
		"name": "Shop", "node_ids": []string{nodeID}, "compose_path": "/srv/shop/docker-compose.yml", "app_url": app.URL,
	})
	if pr.Code != http.StatusCreated {
		t.Fatalf("create project: %d %s", pr.Code, pr.Body.String())
	}
	var prRes struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	_ = json.Unmarshal(pr.Body.Bytes(), &prRes)
	pid := prRes.Project.ID

	deploy := func(body map[string]any) store.Deployment {
		t.Helper()
		rr := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+pid+"/deploy", tok, nil, body)
		if rr.Code != http.StatusAccepted {
			t.Fatalf("deploy: expected 202, got %d %s", rr.Code, rr.Body.String())
		}
		var res struct {
			Deployment store.Deployment `json:"deployment"`
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &res)
		return waitDeployment(t, handler, tok, res.Deployment.ID)
	}

	// 1. Healthy deploy of the branch head.
	d1 := deploy(map[string]any{"branch": "main"})
	if d1.Status != "succeeded" || d1.CommitSHA != commitB || d1.PreviousCommit != commitA {
		t.Fatalf("first deploy: %+v", d1)
	}
	p, _ := st.GetProject(ctx, pid)
	if p.ActiveCommit != commitB {
		t.Fatalf("active commit should be B, got %q", p.ActiveCommit)
	}

	// 2. Broken commit: health check fails and Nodos rolls back to B by itself.
	d2 := deploy(map[string]any{"commit_sha": commitC})
	if d2.Status != "rolled_back" {
		t.Fatalf("expected rolled_back, got %s\n%s", d2.Status, d2.BuildLog)
	}
	if !strings.Contains(d2.BuildLog, "rolling back to "+commitB) {
		t.Fatalf("log should mention the rollback target:\n%s", d2.BuildLog)
	}
	p, _ = st.GetProject(ctx, pid)
	if p.ActiveCommit != commitB {
		t.Fatalf("active commit after rollback should be B, got %q", p.ActiveCommit)
	}
	want := []string{"deploy_run:", "deploy_run:" + commitC, "deploy_run:" + commitB}
	if got := fake.actions(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("agent calls = %v, want %v", got, want)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		notesMu.Lock()
		n := len(notes)
		notesMu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	notesMu.Lock()
	if len(notes) != 1 || !strings.Contains(notes[0].Title, "rolled back") {
		t.Fatalf("expected one rollback notification, got %+v", notes)
	}
	notesMu.Unlock()

	// 3. Input validation and offline agent.
	if rr := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+pid+"/deploy", tok, nil, map[string]any{"commit_sha": "$(reboot)"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("bad commit should give 400, got %d", rr.Code)
	}
	if rr := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+pid+"/deploy", tok, nil, map[string]any{"branch": "--upload-pack=x"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("bad branch should give 400, got %d", rr.Code)
	}
	fake.mu.Lock()
	fake.connected = false
	fake.mu.Unlock()
	if rr := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+pid+"/deploy", tok, nil, map[string]any{}); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("offline agent should give 503, got %d %s", rr.Code, rr.Body.String())
	}
}

func TestDeployRejectsUnconfiguredProject(t *testing.T) {
	handler, _, srv, _ := setupTestServerFull(t)
	srv.commander = &fakeCommander{connected: true}
	tok := loginOwner(t, handler)
	pr := doReq(t, handler, http.MethodPost, "/api/v1/projects", tok, nil, map[string]any{"name": "Nothing Set"})
	var prRes struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	_ = json.Unmarshal(pr.Body.Bytes(), &prRes)
	rr := doReq(t, handler, http.MethodPost, "/api/v1/projects/"+prRes.Project.ID+"/deploy", tok, nil, map[string]any{})
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 for a project without a deploy target, got %d %s", rr.Code, rr.Body.String())
	}
	bad := doReq(t, handler, http.MethodPost, "/api/v1/projects", tok, nil, map[string]any{"name": "Escape", "compose_path": "/etc/../root/docker-compose.yml"})
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("compose path outside the allowed roots should give 400, got %d", bad.Code)
	}
}

func TestBackupVerifyRestoreAndSchedule(t *testing.T) {
	handler, st, srv, _ := setupTestServerFull(t)
	ctx := context.Background()
	tok := loginOwner(t, handler)
	nodeID := enrollTestNode(t, handler, tok, "db-vps")
	fake := &fakeCommander{connected: true}
	srv.commander = fake
	verified := true
	fake.handle = func(req protocol.CommandRequest) (*protocol.CommandResponse, error) {
		switch req.Action {
		case "db_backup":
			return &protocol.CommandResponse{Success: true, Data: dataJSON(t, map[string]any{
				"file_path": "/var/backups/nodos/shop_" + req.Args["trigger"] + ".sql.gz", "checksum_sha256": strings.Repeat("ab", 32),
				"size_bytes": 2048, "verified": verified, "verify_detail": "pg_dump end marker found",
			})}, nil
		case "db_restore":
			return &protocol.CommandResponse{Success: true, Stdout: "restored"}, nil
		}
		return nil, errors.New("unexpected " + req.Action)
	}

	cr := doReq(t, handler, http.MethodPost, "/api/v1/databases", tok, nil, map[string]any{
		"name": "shop-db", "engine": "postgres", "node_id": nodeID, "host": "127.0.0.1", "port": 5432,
		"db_name": "shop", "username": "shop", "password": "s3cret-pass",
	})
	if cr.Code != http.StatusCreated {
		t.Fatalf("create database: %d %s", cr.Code, cr.Body.String())
	}
	var crRes struct {
		Database struct {
			ID         string `json:"id"`
			BackupCron string `json:"backup_cron"`
		} `json:"database"`
	}
	_ = json.Unmarshal(cr.Body.Bytes(), &crRes)
	dbID := crRes.Database.ID
	if crRes.Database.BackupCron == "" {
		t.Fatal("a supported engine should get a default backup schedule")
	}

	// Verified dump -> completed. The agent gets the retention and timeout settings.
	rr := doReq(t, handler, http.MethodPost, "/api/v1/databases/"+dbID+"/backups", tok, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("backup: %d %s", rr.Code, rr.Body.String())
	}
	call, _ := fake.lastCall("db_backup")
	if call.Args["keep"] != "7" || call.Args["trigger"] != "manual" || call.Args["dsn"] == "" {
		t.Fatalf("unexpected backup args: %v", call.Args)
	}
	var bRes struct {
		Backup store.DBBackup `json:"backup"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &bRes)
	good := bRes.Backup
	if good.Status != "completed" || !good.Verified {
		t.Fatalf("expected verified completed backup, got %+v", good)
	}

	// Unverified dump -> recorded as failed, 502.
	verified = false
	rr = doReq(t, handler, http.MethodPost, "/api/v1/databases/"+dbID+"/backups", tok, nil, nil)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("unverified backup should give 502, got %d", rr.Code)
	}
	verified = true

	// Restore: wrong confirmation, unknown backup, then a real restore with a safety snapshot first.
	if rr := doReq(t, handler, http.MethodPost, "/api/v1/databases/"+dbID+"/restore", tok, nil, map[string]any{"backup_id": good.ID, "confirm_name": "nope"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("wrong confirm_name should give 400, got %d", rr.Code)
	}
	if rr := doReq(t, handler, http.MethodPost, "/api/v1/databases/"+dbID+"/restore", tok, nil, map[string]any{"backup_path": "/etc/shadow", "confirm_name": "shop"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("unrecorded backup path should give 400, got %d", rr.Code)
	}
	before := len(fake.actions())
	rr = doReq(t, handler, http.MethodPost, "/api/v1/databases/"+dbID+"/restore", tok, nil, map[string]any{"backup_id": good.ID, "confirm_name": "shop"})
	if rr.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rr.Code, rr.Body.String())
	}
	acts := fake.actions()[before:]
	if strings.Join(acts, ",") != "db_backup:pre-restore,db_restore:" {
		t.Fatalf("restore should snapshot first, got %v", acts)
	}
	rc, _ := fake.lastCall("db_restore")
	if rc.Args["backup_path"] != good.FilePath || rc.Args["checksum_sha256"] != good.ChecksumSHA256 {
		t.Fatalf("restore args do not match the chosen backup: %v", rc.Args)
	}

	// A failing safety snapshot blocks the restore.
	verified = false
	before = len(fake.actions())
	rr = doReq(t, handler, http.MethodPost, "/api/v1/databases/"+dbID+"/restore", tok, nil, map[string]any{"backup_id": good.ID, "confirm_name": "shop"})
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("failed safety snapshot should give 502, got %d", rr.Code)
	}
	for _, a := range fake.actions()[before:] {
		if strings.HasPrefix(a, "db_restore") {
			t.Fatal("restore must not run after a failed safety snapshot")
		}
	}
	verified = true

	// Schedule editing.
	if rr := doReq(t, handler, http.MethodPatch, "/api/v1/databases/"+dbID+"/schedule", tok, nil, map[string]string{"backup_cron": "61 * * * *"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid cron should give 400, got %d", rr.Code)
	}
	rr = doReq(t, handler, http.MethodPatch, "/api/v1/databases/"+dbID+"/schedule", tok, nil, map[string]string{"backup_cron": "30 2 * * *"})
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "next_run") {
		t.Fatalf("schedule update: %d %s", rr.Code, rr.Body.String())
	}
	db, _ := st.GetDatabase(ctx, dbID)
	if db.BackupCron != "30 2 * * *" {
		t.Fatalf("cron not stored: %q", db.BackupCron)
	}

	// The scheduler runs a backup whose schedule came due and records it as scheduled.
	before = len(fake.actions())
	srv.runScheduledBackups(ctx, time.Now().Add(48*time.Hour))
	deadline := time.Now().Add(3 * time.Second)
	for len(fake.actions()) == before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if acts := fake.actions()[before:]; len(acts) != 1 || acts[0] != "db_backup:scheduled" {
		t.Fatalf("expected one scheduled backup, got %v", acts)
	}

	// An offline agent still leaves a failed record, so the inbox and alerts can see it.
	fake.mu.Lock()
	fake.connected = false
	fake.mu.Unlock()
	rr = doReq(t, handler, http.MethodPost, "/api/v1/databases/"+dbID+"/backups", tok, nil, nil)
	if rr.Code != http.StatusBadGateway || !strings.Contains(rr.Body.String(), "offline") {
		t.Fatalf("offline backup: %d %s", rr.Code, rr.Body.String())
	}
}

func TestSettingsMaskSecretsAndValidateAtomically(t *testing.T) {
	t.Setenv("NODOS_NOTIFY_TELEGRAM", "")
	t.Setenv("NODOS_NOTIFY_DISCORD", "")
	t.Setenv("NODOS_NOTIFY_SLACK", "")
	t.Setenv("NODOS_NOTIFY_WEBHOOK", "")
	handler, st, _, _ := setupTestServerFull(t)
	ctx := context.Background()
	tok := loginOwner(t, handler)
	const token = "123456789:AAH-abcdefghijklmnopqrstuvwxyz012345"

	rr := doReq(t, handler, http.MethodPut, "/api/v1/settings", tok, nil, map[string]any{
		"notify": map[string]string{"channel_type": "telegram", "channel_target": token + "|-100777"},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("settings: %d %s", rr.Code, rr.Body.String())
	}
	get := doReq(t, handler, http.MethodGet, "/api/v1/settings", tok, nil, nil)
	if strings.Contains(get.Body.String(), "abcdefghijklmnop") {
		t.Fatalf("settings view leaks the bot token: %s", get.Body.String())
	}
	if !strings.Contains(get.Body.String(), "-100777") {
		t.Fatalf("settings view should show the chat id hint: %s", get.Body.String())
	}
	raw := st.SettingString(ctx, "notify.channel_target", "")
	if !strings.HasPrefix(raw, "enc:v1:") || strings.Contains(raw, "abcdefghijklmnop") {
		t.Fatalf("channel target must be sealed at rest, got %q", raw)
	}

	// One bad field rejects the whole update.
	rr = doReq(t, handler, http.MethodPut, "/api/v1/settings", tok, nil, map[string]any{
		"backup_keep": 10,
		"digest_hour": 30,
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("out-of-range digest_hour should give 400, got %d", rr.Code)
	}
	if v := st.SettingInt(ctx, "backup.keep", 7); v != 7 {
		t.Fatalf("backup_keep must not change when the update is rejected, got %d", v)
	}
	rr = doReq(t, handler, http.MethodPut, "/api/v1/settings", tok, nil, map[string]any{
		"notify": map[string]string{"channel_type": "webhook", "channel_target": "http://169.254.169.254/x"},
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("metadata-IP webhook should give 400, got %d", rr.Code)
	}
}

func TestInboxListsSetupGaps(t *testing.T) {
	t.Setenv("NODOS_NOTIFY_TELEGRAM", "")
	t.Setenv("NODOS_NOTIFY_DISCORD", "")
	t.Setenv("NODOS_NOTIFY_SLACK", "")
	t.Setenv("NODOS_NOTIFY_WEBHOOK", "")
	handler, _, _, _ := setupTestServerFull(t)
	tok := loginOwner(t, handler)
	rr := doReq(t, handler, http.MethodGet, "/api/v1/inbox", tok, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("inbox: %d %s", rr.Code, rr.Body.String())
	}
	var res inboxPayload
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, it := range res.Items {
		ids[it.ID] = true
	}
	if !ids["setup:notify"] {
		t.Fatalf("inbox should ask for a notification channel: %+v", res.Items)
	}
	if ids["security:default-password"] {
		t.Fatal("a strong seeded password must not be flagged as the default")
	}
	if rr := doReq(t, handler, http.MethodGet, "/api/v1/inbox", "", nil, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("inbox without a token should give 401, got %d", rr.Code)
	}
}
