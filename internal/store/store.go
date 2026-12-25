package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/crypto"
	_ "modernc.org/sqlite"
)

// Store manages persistence in SQLite with WAL mode and strict foreign keys.
type Store struct {
	db      *sql.DB
	dataDir string

	// InitialAdminPasswordFile is set when the first owner account was seeded with a
	// generated password; the file holds that password (mode 0600) until it is changed.
	InitialAdminPasswordFile string
	// SeedWarning explains why NODOS_ADMIN_PASSWORD was not used, if it was rejected.
	SeedWarning string
}

// LegacyDefaultAdminPassword is the password older releases shipped in .env.example.
// It is public, so it is never accepted for a newly seeded owner account.
const LegacyDefaultAdminPassword = "nodos-admin-123"

// MinAdminPasswordLen is the minimum length accepted for NODOS_ADMIN_PASSWORD.
const MinAdminPasswordLen = 12

func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
			return nil, err
		}
	}
	dsn := dbPath + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=cache_size(-2000)&_pragma=temp_store(MEMORY)&_pragma=journal_size_limit(2097152)&_pragma=mmap_size(0)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Single open connection avoids SQLITE_BUSY under concurrent Go goroutines while WAL reads remain fast.
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		return nil, err
	}

	s := &Store{db: db}
	if dbPath != ":memory:" {
		s.dataDir = filepath.Dir(dbPath)
	}
	if err := s.initSchema(); err != nil {
		return nil, err
	}
	if err := s.seedDefaults(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) initSchema() error {
	ddl := `
CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY,
	email TEXT UNIQUE NOT NULL,
	name TEXT NOT NULL,
	password_hash TEXT NOT NULL,
	role TEXT NOT NULL,
	totp_secret_enc TEXT NOT NULL DEFAULT '',
	totp_enabled INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS vps_nodes (
	id TEXT PRIMARY KEY,
	name TEXT UNIQUE NOT NULL,
	hostname TEXT NOT NULL DEFAULT '',
	agent_version TEXT NOT NULL DEFAULT '',
	spec_json TEXT NOT NULL DEFAULT '{}',
	agent_token_hash TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'pending',
	docker_status TEXT NOT NULL DEFAULT 'unknown',
	systemd_status TEXT NOT NULL DEFAULT 'unknown',
	latest_metrics_json TEXT NOT NULL DEFAULT '{}',
	processes_json TEXT NOT NULL DEFAULT '[]',
	systemd_json TEXT NOT NULL DEFAULT '[]',
	cron_json TEXT NOT NULL DEFAULT '[]',
	last_seen_at DATETIME,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS bootstrap_tokens (
	id TEXT PRIMARY KEY,
	token_hash TEXT UNIQUE NOT NULL,
	node_name TEXT NOT NULL,
	created_by TEXT NOT NULL,
	expires_at DATETIME NOT NULL,
	used_at DATETIME,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS node_metrics (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	node_id TEXT NOT NULL,
	time DATETIME NOT NULL,
	cpu_pct REAL NOT NULL,
	mem_used_bytes INTEGER NOT NULL,
	mem_total_bytes INTEGER NOT NULL,
	disk_used_pct REAL NOT NULL,
	net_rx_bps REAL NOT NULL,
	net_tx_bps REAL NOT NULL,
	load_1m REAL NOT NULL,
	FOREIGN KEY(node_id) REFERENCES vps_nodes(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_node_metrics_node_time ON node_metrics(node_id, time DESC);

CREATE TABLE IF NOT EXISTS projects (
	id TEXT PRIMARY KEY,
	slug TEXT UNIQUE NOT NULL,
	name TEXT NOT NULL,
	owner TEXT NOT NULL,
	repo_url TEXT NOT NULL DEFAULT '',
	branch TEXT NOT NULL DEFAULT 'main',
	active_commit TEXT NOT NULL DEFAULT '',
	environment TEXT NOT NULL DEFAULT 'production',
	project_type TEXT NOT NULL DEFAULT 'vps',
	node_ids_json TEXT NOT NULL DEFAULT '[]',
	containers_json TEXT NOT NULL DEFAULT '[]',
	systemd_units_json TEXT NOT NULL DEFAULT '[]',
	compose_path TEXT NOT NULL DEFAULT '',
	app_url TEXT NOT NULL DEFAULT '',
	health_score INTEGER NOT NULL DEFAULT 0,
	last_audit_json TEXT NOT NULL DEFAULT '',
	last_audit_at DATETIME,
	manifest_json TEXT NOT NULL DEFAULT '{}',
	ingest_key_hash TEXT NOT NULL,
	ingest_key_prefix TEXT NOT NULL,
	compliance_status TEXT NOT NULL DEFAULT 'Stale',
	last_heartbeat_at DATETIME,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS containers (
	id TEXT PRIMARY KEY,
	node_id TEXT NOT NULL,
	container_id TEXT NOT NULL,
	name TEXT NOT NULL,
	image TEXT NOT NULL,
	state TEXT NOT NULL,
	status TEXT NOT NULL,
	ports TEXT NOT NULL DEFAULT '',
	cpu_pct REAL NOT NULL DEFAULT 0,
	mem_used_mb REAL NOT NULL DEFAULT 0,
	mem_limit_mb REAL NOT NULL DEFAULT 0,
	net_rx_bps REAL NOT NULL DEFAULT 0,
	net_tx_bps REAL NOT NULL DEFAULT 0,
	restarts INTEGER NOT NULL DEFAULT 0,
	project_id TEXT NOT NULL DEFAULT '',
	updated_at DATETIME NOT NULL,
	UNIQUE(node_id, container_id),
	FOREIGN KEY(node_id) REFERENCES vps_nodes(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS databases (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	engine TEXT NOT NULL,
	node_id TEXT NOT NULL,
	project_id TEXT NOT NULL DEFAULT '',
	host TEXT NOT NULL DEFAULT '127.0.0.1',
	port INTEGER NOT NULL DEFAULT 5432,
	db_name TEXT NOT NULL,
	username TEXT NOT NULL DEFAULT '',
	encrypted_dsn TEXT NOT NULL DEFAULT '',
	backup_cron TEXT NOT NULL DEFAULT '0 2 * * *',
	status TEXT NOT NULL DEFAULT 'healthy',
	active_conns INTEGER NOT NULL DEFAULT 0,
	max_conns INTEGER NOT NULL DEFAULT 100,
	size_bytes INTEGER NOT NULL DEFAULT 0,
	cache_hit_ratio REAL NOT NULL DEFAULT 99.0,
	last_backup_at DATETIME,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS db_backups (
	id TEXT PRIMARY KEY,
	database_id TEXT NOT NULL,
	status TEXT NOT NULL,
	file_path TEXT NOT NULL,
	storage_target TEXT NOT NULL,
	size_bytes INTEGER NOT NULL DEFAULT 0,
	checksum_sha256 TEXT NOT NULL DEFAULT '',
	error_msg TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	FOREIGN KEY(database_id) REFERENCES databases(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS deployments (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	environment TEXT NOT NULL,
	commit_sha TEXT NOT NULL,
	branch TEXT NOT NULL,
	status TEXT NOT NULL,
	triggered_by TEXT NOT NULL,
	build_log TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	finished_at DATETIME,
	FOREIGN KEY(project_id) REFERENCES projects(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS secrets (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	environment TEXT NOT NULL,
	key_name TEXT NOT NULL,
	encrypted_value TEXT NOT NULL,
	version INTEGER NOT NULL DEFAULT 1,
	updated_by TEXT NOT NULL,
	updated_at DATETIME NOT NULL,
	UNIQUE(project_id, environment, key_name),
	FOREIGN KEY(project_id) REFERENCES projects(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS api_endpoints (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL,
	url TEXT NOT NULL,
	method TEXT NOT NULL DEFAULT 'GET',
	interval_sec INTEGER NOT NULL DEFAULT 30,
	expected_status INTEGER NOT NULL DEFAULT 200,
	status TEXT NOT NULL DEFAULT 'pending',
	last_status_code INTEGER NOT NULL DEFAULT 0,
	last_latency_ms REAL NOT NULL DEFAULT 0,
	ssl_expires_at DATETIME,
	last_checked_at DATETIME,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS api_metrics (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project_id TEXT NOT NULL,
	environment TEXT NOT NULL,
	route TEXT NOT NULL,
	method TEXT NOT NULL,
	time DATETIME NOT NULL,
	req_count INTEGER NOT NULL,
	err_4xx INTEGER NOT NULL,
	err_5xx INTEGER NOT NULL,
	p50_ms REAL NOT NULL,
	p95_ms REAL NOT NULL,
	p99_ms REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_api_metrics_proj_time ON api_metrics(project_id, time DESC);

CREATE TABLE IF NOT EXISTS error_groups (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	environment TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	message TEXT NOT NULL,
	route TEXT NOT NULL,
	method TEXT NOT NULL,
	count INTEGER NOT NULL DEFAULT 1,
	stacktrace TEXT NOT NULL,
	commit_sha TEXT NOT NULL DEFAULT '',
	last_seen_at DATETIME NOT NULL,
	UNIQUE(project_id, environment, fingerprint)
);

CREATE TABLE IF NOT EXISTS alert_rules (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	metric_type TEXT NOT NULL,
	target_id TEXT NOT NULL DEFAULT '*',
	threshold REAL NOT NULL,
	duration_sec INTEGER NOT NULL DEFAULT 60,
	cooldown_sec INTEGER NOT NULL DEFAULT 300,
	channel_type TEXT NOT NULL,
	channel_target TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS incidents (
	id TEXT PRIMARY KEY,
	rule_id TEXT NOT NULL,
	target_type TEXT NOT NULL,
	target_id TEXT NOT NULL,
	target_name TEXT NOT NULL,
	severity TEXT NOT NULL,
	title TEXT NOT NULL,
	details TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'open',
	suppressed_by_node_id TEXT NOT NULL DEFAULT '',
	ack_by TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	resolved_at DATETIME
);

CREATE TABLE IF NOT EXISTS maintenance_windows (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	target_type TEXT NOT NULL,
	target_id TEXT NOT NULL DEFAULT '*',
	starts_at DATETIME NOT NULL,
	ends_at DATETIME NOT NULL,
	created_by TEXT NOT NULL,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_logs (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	user_email TEXT NOT NULL,
	ip_addr TEXT NOT NULL,
	action TEXT NOT NULL,
	resource_type TEXT NOT NULL,
	resource_id TEXT NOT NULL,
	details TEXT NOT NULL,
	created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_logs(created_at DESC);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_containers_node_project ON containers(node_id, project_id);
CREATE INDEX IF NOT EXISTS idx_incidents_status_rule ON incidents(status, rule_id, target_id);
CREATE INDEX IF NOT EXISTS idx_deployments_project_created ON deployments(project_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_db_backups_db_created ON db_backups(database_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_error_groups_project_seen ON error_groups(project_id, last_seen_at DESC);
`
	if _, err := s.db.Exec(ddl + sessionDDL + securityDDL + uptimeDDL); err != nil {
		return err
	}
	if err := s.ensureColumns("users", []columnMigration{
		{"totp_last_step", `ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0`},
		{"totp_secret_enc", `ALTER TABLE users ADD COLUMN totp_secret_enc TEXT NOT NULL DEFAULT ''`},
		{"totp_enabled", `ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0`},
	}); err != nil {
		return err
	}
	if err := s.ensureColumns("projects", []columnMigration{
		{"app_url", `ALTER TABLE projects ADD COLUMN app_url TEXT NOT NULL DEFAULT ''`},
		{"project_type", `ALTER TABLE projects ADD COLUMN project_type TEXT NOT NULL DEFAULT 'vps'`},
		{"health_score", `ALTER TABLE projects ADD COLUMN health_score INTEGER NOT NULL DEFAULT 0`},
		{"last_audit_json", `ALTER TABLE projects ADD COLUMN last_audit_json TEXT NOT NULL DEFAULT ''`},
		{"last_audit_at", `ALTER TABLE projects ADD COLUMN last_audit_at DATETIME`},
	}); err != nil {
		return err
	}
	if err := s.ensureColumns("vps_nodes", []columnMigration{
		{"updates_json", `ALTER TABLE vps_nodes ADD COLUMN updates_json TEXT NOT NULL DEFAULT ''`},
		{"security_json", `ALTER TABLE vps_nodes ADD COLUMN security_json TEXT NOT NULL DEFAULT ''`},
	}); err != nil {
		return err
	}
	if err := s.ensureColumns("containers", []columnMigration{
		{"security_json", `ALTER TABLE containers ADD COLUMN security_json TEXT NOT NULL DEFAULT ''`},
	}); err != nil {
		return err
	}
	if err := s.ensureColumns("api_endpoints", []columnMigration{
		{"last_error", `ALTER TABLE api_endpoints ADD COLUMN last_error TEXT NOT NULL DEFAULT ''`},
		{"paused", `ALTER TABLE api_endpoints ADD COLUMN paused INTEGER NOT NULL DEFAULT 0`},
	}); err != nil {
		return err
	}
	if err := s.ensureColumns("error_groups", []columnMigration{
		{"resolved_at", `ALTER TABLE error_groups ADD COLUMN resolved_at DATETIME`},
	}); err != nil {
		return err
	}
	if err := s.ensureColumns("db_backups", []columnMigration{
		{"trigger_source", `ALTER TABLE db_backups ADD COLUMN trigger_source TEXT NOT NULL DEFAULT 'manual'`},
		{"verified", `ALTER TABLE db_backups ADD COLUMN verified INTEGER NOT NULL DEFAULT 0`},
		{"verify_detail", `ALTER TABLE db_backups ADD COLUMN verify_detail TEXT NOT NULL DEFAULT ''`},
		{"offsite_status", `ALTER TABLE db_backups ADD COLUMN offsite_status TEXT NOT NULL DEFAULT ''`},
	}); err != nil {
		return err
	}
	return s.ensureColumns("deployments", []columnMigration{
		{"previous_commit", `ALTER TABLE deployments ADD COLUMN previous_commit TEXT NOT NULL DEFAULT ''`},
		{"kind", `ALTER TABLE deployments ADD COLUMN kind TEXT NOT NULL DEFAULT 'deploy'`},
	})
}

type columnMigration struct {
	col string
	sql string
}

// ensureColumns adds missing columns to an existing table so older databases upgrade in place.
func (s *Store) ensureColumns(table string, migrations []columnMigration) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
			cols[name] = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, m := range migrations {
		if !cols[m.col] {
			if _, err := s.db.Exec(m.sql); err != nil {
				return fmt.Errorf("migrate %s.%s: %w", table, m.col, err)
			}
		}
	}
	return nil
}

// PruneExpiredMetrics deletes aged rows outside the hot ingestion path. auditDays is how long the
// audit log is kept; 0 keeps it forever.
func (s *Store) PruneExpiredMetrics(ctx context.Context, auditDays int) error {
	now := time.Now().UTC()
	aged := now.Add(-uptimeRetention).Unix()
	for _, d := range []struct {
		query string
		arg   any
	}{
		{`DELETE FROM node_metrics WHERE time < ?`, now.Add(-7 * 24 * time.Hour)},
		{`DELETE FROM api_metrics WHERE time < ?`, now.Add(-14 * 24 * time.Hour)},
		{`DELETE FROM endpoint_hourly WHERE hour < ?`, aged},
		{`DELETE FROM endpoint_outages WHERE ended_at > 0 AND ended_at < ?`, aged},
		{`DELETE FROM project_audit_history WHERE created_at < ?`, aged},
		{`DELETE FROM security_events WHERE created_at < ?`, aged},
		{`DELETE FROM sessions WHERE expires_at < ?`, now.Unix()},
		{`DELETE FROM dismissals WHERE until > 0 AND until < ?`, now.Unix()},
	} {
		if _, err := s.db.ExecContext(ctx, d.query, d.arg); err != nil {
			return err
		}
	}
	if auditDays > 0 {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM audit_logs WHERE created_at < ?`, now.AddDate(0, 0, -auditDays)); err != nil {
			return err
		}
	}
	_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	_, _ = s.db.ExecContext(ctx, `PRAGMA optimize`)
	return nil
}

func (s *Store) seedDefaults() error {
	var cnt int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&cnt); err != nil {
		return err
	}
	if cnt == 0 {
		email := strings.TrimSpace(os.Getenv("NODOS_ADMIN_EMAIL"))
		if email == "" {
			email = "admin@nodos.local"
		}
		pass := strings.TrimSpace(os.Getenv("NODOS_ADMIN_PASSWORD"))
		generated := false
		switch {
		case pass == "":
			generated = true
		case pass == LegacyDefaultAdminPassword || len(pass) < MinAdminPasswordLen:
			s.SeedWarning = fmt.Sprintf("NODOS_ADMIN_PASSWORD rejected: it is the published default or shorter than %d characters", MinAdminPasswordLen)
			generated = true
		}
		if generated {
			raw, err := crypto.GenerateToken("", 12)
			if err != nil {
				return err
			}
			pass = raw
		}
		hash, err := auth.HashPassword(pass)
		if err != nil {
			return err
		}
		if err := s.CreateUser(context.Background(), User{Email: email, Name: "Nodos Owner", PasswordHash: hash, Role: "owner"}); err != nil {
			return err
		}
		if generated {
			if s.dataDir == "" {
				s.InitialAdminPasswordFile = ""
			} else {
				path := filepath.Join(s.dataDir, InitialAdminPasswordFileName)
				content := fmt.Sprintf("email: %s\npassword: %s\n\nChange this password from Account Security after the first login; Nodos deletes this file when you do.\n", strings.ToLower(email), pass)
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					return fmt.Errorf("write initial admin password file: %w", err)
				}
				s.InitialAdminPasswordFile = path
			}
		}
	}

	var ruleCnt int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM alert_rules`).Scan(&ruleCnt); err != nil {
		return err
	}
	if ruleCnt == 0 {
		now := time.Now().UTC()
		rules := []AlertRule{
			{ID: uuid.NewString(), Name: "VPS Node Offline", MetricType: "node_offline", TargetID: "*", Threshold: 30, DurationSec: 30, CooldownSec: 300, ChannelType: "webhook", ChannelTarget: "", Enabled: true, CreatedAt: now},
			{ID: uuid.NewString(), Name: "High CPU Utilization (>90%)", MetricType: "cpu_pct", TargetID: "*", Threshold: 90, DurationSec: 60, CooldownSec: 300, ChannelType: "webhook", ChannelTarget: "", Enabled: true, CreatedAt: now},
			{ID: uuid.NewString(), Name: "High Disk Usage (>85%)", MetricType: "disk_pct", TargetID: "*", Threshold: 85, DurationSec: 60, CooldownSec: 600, ChannelType: "webhook", ChannelTarget: "", Enabled: true, CreatedAt: now},
			{ID: uuid.NewString(), Name: "API Endpoint Down", MetricType: "endpoint_down", TargetID: "*", Threshold: 1, DurationSec: 30, CooldownSec: 300, ChannelType: "webhook", ChannelTarget: "", Enabled: true, CreatedAt: now},
		}
		for _, r := range rules {
			_, _ = s.db.Exec(
				`INSERT INTO alert_rules (id, name, metric_type, target_id, threshold, duration_sec, cooldown_sec, channel_type, channel_target, enabled, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				r.ID, r.Name, r.MetricType, r.TargetID, r.Threshold, r.DurationSec, r.CooldownSec, r.ChannelType, r.ChannelTarget, 1, r.CreatedAt,
			)
		}
	}
	return nil
}

// InitialAdminPasswordFileName is created in the data directory when Nodos generates the owner password.
const InitialAdminPasswordFileName = "initial-admin-password.txt"

// RemoveInitialAdminPasswordFile deletes the generated-password file once the owner sets their own password.
func (s *Store) RemoveInitialAdminPasswordFile() {
	if s.dataDir == "" {
		return
	}
	_ = os.Remove(filepath.Join(s.dataDir, InitialAdminPasswordFileName))
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	var u User
	var totpEn int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, email, name, password_hash, role, totp_secret_enc, totp_enabled, created_at FROM users WHERE email = ?`,
		strings.ToLower(strings.TrimSpace(email)),
	).Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.Role, &u.TOTPSecretEnc, &totpEn, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	u.TOTPEnabled = totpEn == 1
	return &u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (*User, error) {
	var u User
	var totpEn int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, email, name, password_hash, role, totp_secret_enc, totp_enabled, created_at FROM users WHERE id = ?`,
		id,
	).Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.Role, &u.TOTPSecretEnc, &totpEn, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	u.TOTPEnabled = totpEn == 1
	return &u, nil
}

func (s *Store) UpdateUserTOTP(ctx context.Context, userID, secretEnc string, enabled bool) error {
	en := 0
	if enabled {
		en = 1
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET totp_secret_enc = ?, totp_enabled = ? WHERE id = ?`,
		secretEnc, en, userID,
	)
	return err
}

func (s *Store) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET password_hash = ? WHERE id = ?`,
		passwordHash, userID,
	)
	return err
}

func (s *Store) AppendAuditLog(ctx context.Context, userID, email, ip, action, resType, resID, details string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO audit_logs (id, user_id, user_email, ip_addr, action, resource_type, resource_id, details, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		uuid.NewString(), userID, email, ip, action, resType, resID, details, time.Now().UTC(),
	)
	return err
}

func (s *Store) ListAuditLogs(ctx context.Context, limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, user_id, user_email, ip_addr, action, resource_type, resource_id, details, created_at FROM audit_logs ORDER BY created_at DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuditLog, 0)
	for rows.Next() {
		var a AuditLog
		if err := rows.Scan(&a.ID, &a.UserID, &a.UserEmail, &a.IPAddr, &a.Action, &a.ResourceType, &a.ResourceID, &a.Details, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) CreateBootstrapToken(ctx context.Context, nodeName, createdBy string) (string, *BootstrapToken, error) {
	raw, err := crypto.GenerateToken("nbs_live_", 18)
	if err != nil {
		return "", nil, err
	}
	now := time.Now().UTC()
	bt := &BootstrapToken{
		ID:        uuid.NewString(),
		NodeName:  strings.TrimSpace(nodeName),
		CreatedBy: createdBy,
		ExpiresAt: now.Add(30 * time.Minute),
		CreatedAt: now,
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO bootstrap_tokens (id, token_hash, node_name, created_by, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		bt.ID, crypto.HashToken(raw), bt.NodeName, bt.CreatedBy, bt.ExpiresAt, bt.CreatedAt,
	)
	if err != nil {
		return "", nil, err
	}
	return raw, bt, nil
}

func (s *Store) ConsumeBootstrapTokenAndEnroll(ctx context.Context, rawToken, hostname, requestedName string) (node *VPSNode, agentSecret string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback() }()

	hash := crypto.HashToken(rawToken)
	var btID, btNodeName string
	var expiresAt time.Time
	var usedAt sql.NullTime
	err = tx.QueryRowContext(ctx,
		`SELECT id, node_name, expires_at, used_at FROM bootstrap_tokens WHERE token_hash = ?`,
		hash,
	).Scan(&btID, &btNodeName, &expiresAt, &usedAt)
	if err != nil {
		return nil, "", errors.New("invalid bootstrap token")
	}
	if usedAt.Valid {
		return nil, "", errors.New("bootstrap token already used")
	}
	if time.Now().UTC().After(expiresAt) {
		return nil, "", errors.New("bootstrap token expired")
	}

	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `UPDATE bootstrap_tokens SET used_at = ? WHERE id = ?`, now, btID); err != nil {
		return nil, "", err
	}

	name := strings.TrimSpace(requestedName)
	if name == "" {
		name = strings.TrimSpace(btNodeName)
	}
	if name == "" {
		name = strings.TrimSpace(hostname)
	}
	if name == "" {
		name = "vps-" + uuid.NewString()[:8]
	}

	rawSecret, err := crypto.GenerateToken("nag_sec_", 24)
	if err != nil {
		return nil, "", err
	}
	secretHash := crypto.HashToken(rawSecret)

	// Re-enroll if node with same name already exists, otherwise insert new node.
	var existingID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM vps_nodes WHERE name = ?`, name).Scan(&existingID)
	if err == nil && existingID != "" {
		if _, err := tx.ExecContext(ctx,
			`UPDATE vps_nodes SET hostname = ?, agent_token_hash = ?, status = 'online', last_seen_at = ? WHERE id = ?`,
			hostname, secretHash, now, existingID,
		); err != nil {
			return nil, "", err
		}
		if err := tx.Commit(); err != nil {
			return nil, "", err
		}
		n, err := s.GetNode(ctx, existingID)
		return n, rawSecret, err
	}

	nodeID := "node_" + uuid.NewString()[:12]
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO vps_nodes (id, name, hostname, agent_token_hash, status, last_seen_at, created_at) VALUES (?, ?, ?, ?, 'online', ?, ?)`,
		nodeID, name, hostname, secretHash, now, now,
	); err != nil {
		return nil, "", fmt.Errorf("create node: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	n, err := s.GetNode(ctx, nodeID)
	return n, rawSecret, err
}

func (s *Store) AuthenticateAgent(ctx context.Context, nodeID, rawSecret string) (*VPSNode, error) {
	hash := crypto.HashToken(rawSecret)
	var id string
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM vps_nodes WHERE id = ? AND agent_token_hash = ?`,
		nodeID, hash,
	).Scan(&id)
	if err != nil {
		return nil, errors.New("unauthorized agent credentials")
	}
	return s.GetNode(ctx, id)
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
