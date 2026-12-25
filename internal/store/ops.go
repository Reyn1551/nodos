package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/reynboo/nodos/internal/crypto"
	"github.com/reynboo/nodos/internal/protocol"
)

func (s *Store) CreateDatabase(ctx context.Context, vault *crypto.Vault, rec DatabaseRecord, rawDSN string) (*DatabaseRecord, error) {
	if rec.Name == "" || rec.Engine == "" || rec.DBName == "" {
		return nil, errors.New("name, engine, and db_name are required")
	}
	if rec.ID == "" {
		rec.ID = "db_" + uuid.NewString()[:10]
	}
	if rec.Port == 0 {
		switch rec.Engine {
		case "postgres", "postgresql":
			rec.Port = 5432
		case "mysql", "mariadb":
			rec.Port = 3306
		case "redis":
			rec.Port = 6379
		case "mongodb":
			rec.Port = 27017
		}
	}
	if rec.MaxConns == 0 {
		rec.MaxConns = 100
	}
	if rec.BackupCron == "" && BackupSupported(rec.Engine) {
		rec.BackupCron = "0 2 * * *"
	}
	if !BackupSupported(rec.Engine) {
		rec.BackupCron = ""
	}
	encDSN := ""
	if rawDSN != "" && vault != nil {
		var err error
		encDSN, err = vault.Encrypt(rawDSN)
		if err != nil {
			return nil, err
		}
	}
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO databases (id, name, engine, node_id, project_id, host, port, db_name, username, encrypted_dsn, backup_cron, status, active_conns, max_conns, size_bytes, cache_hit_ratio, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'healthy', ?, ?, ?, 99.2, ?)`,
		rec.ID, rec.Name, rec.Engine, rec.NodeID, rec.ProjectID, rec.Host, rec.Port, rec.DBName, rec.Username, encDSN, rec.BackupCron, rec.ActiveConns, rec.MaxConns, rec.SizeBytes, now,
	)
	if err != nil {
		return nil, err
	}
	return s.GetDatabase(ctx, rec.ID)
}

func (s *Store) GetDatabase(ctx context.Context, id string) (*DatabaseRecord, error) {
	var d DatabaseRecord
	var lastBackup sql.NullTime
	err := s.db.QueryRowContext(ctx,
		`SELECT db.id, db.name, db.engine, db.node_id, COALESCE(n.name, ''), db.project_id, db.host, db.port, db.db_name, db.username, db.encrypted_dsn,
		        db.backup_cron, db.status, db.active_conns, db.max_conns, db.size_bytes, db.cache_hit_ratio, db.last_backup_at, db.created_at
		 FROM databases db LEFT JOIN vps_nodes n ON n.id = db.node_id WHERE db.id = ?`, id,
	).Scan(&d.ID, &d.Name, &d.Engine, &d.NodeID, &d.NodeName, &d.ProjectID, &d.Host, &d.Port, &d.DBName, &d.Username, &d.EncryptedDSN,
		&d.BackupCron, &d.Status, &d.ActiveConns, &d.MaxConns, &d.SizeBytes, &d.CacheHitRatio, &lastBackup, &d.CreatedAt)
	if err != nil {
		return nil, err
	}
	if lastBackup.Valid {
		t := lastBackup.Time
		d.LastBackupAt = &t
	}
	return &d, nil
}

func (s *Store) ListDatabases(ctx context.Context) ([]DatabaseRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT db.id, db.name, db.engine, db.node_id, COALESCE(n.name, ''), db.project_id, db.host, db.port, db.db_name, db.username,
		        db.backup_cron, db.status, db.active_conns, db.max_conns, db.size_bytes, db.cache_hit_ratio, db.last_backup_at, db.created_at
		 FROM databases db LEFT JOIN vps_nodes n ON n.id = db.node_id ORDER BY db.created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DatabaseRecord, 0)
	for rows.Next() {
		var d DatabaseRecord
		var lastBackup sql.NullTime
		if err := rows.Scan(&d.ID, &d.Name, &d.Engine, &d.NodeID, &d.NodeName, &d.ProjectID, &d.Host, &d.Port, &d.DBName, &d.Username,
			&d.BackupCron, &d.Status, &d.ActiveConns, &d.MaxConns, &d.SizeBytes, &d.CacheHitRatio, &lastBackup, &d.CreatedAt); err != nil {
			return nil, err
		}
		if lastBackup.Valid {
			t := lastBackup.Time
			d.LastBackupAt = &t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) DeleteDatabase(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM databases WHERE id = ?`, id)
	return err
}

// UpdateDatabaseHealth persists live health status, connection counts, byte size, and cache hit ratio.
func (s *Store) UpdateDatabaseHealth(ctx context.Context, id, status string, activeConns, maxConns int, sizeBytes int64, cacheHitRatio float64) (*DatabaseRecord, error) {
	normStatus := strings.ToLower(strings.TrimSpace(status))
	switch normStatus {
	case "healthy", "degraded", "down":
	default:
		normStatus = "healthy"
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE databases
		 SET status = ?, active_conns = ?, max_conns = CASE WHEN ? > 0 THEN ? ELSE max_conns END, size_bytes = ?, cache_hit_ratio = ?
		 WHERE id = ?`,
		normStatus, activeConns, maxConns, maxConns, sizeBytes, cacheHitRatio, id,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errors.New("database not found")
	}
	return s.GetDatabase(ctx, id)
}

// UpdateDatabaseTargetMeta updates db_name and username for a registered database when non-empty.
func (s *Store) UpdateDatabaseTargetMeta(ctx context.Context, id, dbName, username string) (*DatabaseRecord, error) {
	id = strings.TrimSpace(id)
	dbName = strings.TrimSpace(dbName)
	username = strings.TrimSpace(username)
	res, err := s.db.ExecContext(ctx,
		`UPDATE databases
		 SET db_name = COALESCE(NULLIF(?, ''), db_name),
		     username = COALESCE(NULLIF(?, ''), username)
		 WHERE id = ?`,
		dbName, username, id,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errors.New("database not found")
	}
	return s.GetDatabase(ctx, id)
}

// UpdateDatabaseProject links or unlinks a database record to a project.
func (s *Store) UpdateDatabaseProject(ctx context.Context, id, projectID string) (*DatabaseRecord, error) {
	id = strings.TrimSpace(id)
	projectID = strings.TrimSpace(projectID)
	if projectID != "" {
		if _, err := s.GetProject(ctx, projectID); err != nil {
			return nil, errors.New("target project not found")
		}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE databases SET project_id = ? WHERE id = ?`, projectID, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errors.New("database not found")
	}
	return s.GetDatabase(ctx, id)
}

func (s *Store) CreateDBBackup(ctx context.Context, b DBBackup) (*DBBackup, error) {
	if b.ID == "" {
		b.ID = "bkp_" + uuid.NewString()[:10]
	}
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now().UTC()
	}
	if b.TriggerSource == "" {
		b.TriggerSource = "manual"
	}
	verified := 0
	if b.Verified {
		verified = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO db_backups (id, database_id, status, file_path, storage_target, size_bytes, checksum_sha256, error_msg, trigger_source, verified, verify_detail, offsite_status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.DatabaseID, b.Status, b.FilePath, b.StorageTarget, b.SizeBytes, b.ChecksumSHA256, b.ErrorMsg, b.TriggerSource, verified, b.VerifyDetail, b.OffsiteStatus, b.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	if b.Status == "completed" {
		_, _ = s.db.ExecContext(ctx, `UPDATE databases SET last_backup_at = ? WHERE id = ?`, b.CreatedAt, b.DatabaseID)
	}
	return &b, nil
}

const dbBackupColumns = `id, database_id, status, file_path, storage_target, size_bytes, checksum_sha256, error_msg, trigger_source, verified, verify_detail, offsite_status, created_at`

func scanDBBackup(sc interface{ Scan(dest ...any) error }) (DBBackup, error) {
	var b DBBackup
	var verified int
	err := sc.Scan(&b.ID, &b.DatabaseID, &b.Status, &b.FilePath, &b.StorageTarget, &b.SizeBytes, &b.ChecksumSHA256, &b.ErrorMsg, &b.TriggerSource, &verified, &b.VerifyDetail, &b.OffsiteStatus, &b.CreatedAt)
	b.Verified = verified == 1
	return b, err
}

func (s *Store) ListDBBackups(ctx context.Context, databaseID string) ([]DBBackup, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+dbBackupColumns+` FROM db_backups WHERE database_id = ? ORDER BY created_at DESC LIMIT 30`, databaseID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DBBackup, 0)
	for rows.Next() {
		b, err := scanDBBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetDBBackup returns one backup record by ID.
func (s *Store) GetDBBackup(ctx context.Context, id string) (*DBBackup, error) {
	b, err := scanDBBackup(s.db.QueryRowContext(ctx, `SELECT `+dbBackupColumns+` FROM db_backups WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// LatestDBBackups returns the most recent backup attempt per database ID.
func (s *Store) LatestDBBackups(ctx context.Context) (map[string]DBBackup, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+dbBackupColumns+` FROM db_backups b
		 WHERE b.created_at = (SELECT MAX(created_at) FROM db_backups x WHERE x.database_id = b.database_id)`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]DBBackup{}
	for rows.Next() {
		b, err := scanDBBackup(rows)
		if err != nil {
			return nil, err
		}
		out[b.DatabaseID] = b
	}
	return out, rows.Err()
}

// UpdateDatabaseBackupCron changes the backup schedule of a database ("" disables scheduled backups).
func (s *Store) UpdateDatabaseBackupCron(ctx context.Context, id, cronExpr string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE databases SET backup_cron = ? WHERE id = ?`, cronExpr, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("database not found")
	}
	return nil
}

func (s *Store) CreateAPIEndpoint(ctx context.Context, ep APIEndpoint) (*APIEndpoint, error) {
	if ep.Name == "" || ep.URL == "" {
		return nil, errors.New("name and url are required")
	}
	if ep.ID == "" {
		ep.ID = "ep_" + uuid.NewString()[:10]
	}
	if ep.Method == "" {
		ep.Method = "GET"
	}
	if ep.IntervalSec <= 0 {
		ep.IntervalSec = 30
	}
	if ep.ExpectedStatus == 0 {
		ep.ExpectedStatus = 200
	}
	ep.Status = "pending"
	ep.CreatedAt = time.Now().UTC()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO api_endpoints (id, project_id, name, url, method, interval_sec, expected_status, status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ep.ID, ep.ProjectID, ep.Name, ep.URL, ep.Method, ep.IntervalSec, ep.ExpectedStatus, ep.Status, ep.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &ep, nil
}

func (s *Store) ListAPIEndpoints(ctx context.Context) ([]APIEndpoint, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, project_id, name, url, method, interval_sec, expected_status, status, last_status_code, last_latency_ms, ssl_expires_at, last_checked_at, last_error, paused, created_at
		 FROM api_endpoints ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]APIEndpoint, 0)
	for rows.Next() {
		var ep APIEndpoint
		var sslExp, lastChk sql.NullTime
		if err := rows.Scan(&ep.ID, &ep.ProjectID, &ep.Name, &ep.URL, &ep.Method, &ep.IntervalSec, &ep.ExpectedStatus, &ep.Status, &ep.LastStatusCode, &ep.LastLatencyMs, &sslExp, &lastChk, &ep.LastError, &ep.Paused, &ep.CreatedAt); err != nil {
			return nil, err
		}
		if sslExp.Valid {
			t := sslExp.Time
			ep.SSLExpiresAt = &t
		}
		if lastChk.Valid {
			t := lastChk.Time
			ep.LastCheckedAt = &t
		}
		out = append(out, ep)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAPIEndpoint(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM api_endpoints WHERE id = ?`, id)
	return err
}

func (s *Store) RecordTelemetryIngest(ctx context.Context, projectID string, p protocol.TelemetryIngestPayload) error {
	now := time.Now().UTC()
	if p.Environment == "" {
		p.Environment = "production"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if p.CommitSHA != "" {
		_, _ = tx.ExecContext(ctx, `UPDATE projects SET last_heartbeat_at = ?, active_commit = ?, compliance_status = 'Connected' WHERE id = ?`, now, p.CommitSHA, projectID)
	} else {
		_, _ = tx.ExecContext(ctx, `UPDATE projects SET last_heartbeat_at = ?, compliance_status = 'Connected' WHERE id = ?`, now, projectID)
	}

	for _, r := range p.RouteStats {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO api_metrics (project_id, environment, route, method, time, req_count, err_4xx, err_5xx, p50_ms, p95_ms, p99_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			projectID, p.Environment, r.Route, r.Method, now, r.Count, r.Status4xx, r.Status5xx, r.P50Ms, r.P95Ms, r.P99Ms,
		)
		if err != nil {
			return err
		}
	}

	for _, e := range p.Errors {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO error_groups (id, project_id, environment, fingerprint, message, route, method, count, stacktrace, commit_sha, last_seen_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(project_id, environment, fingerprint) DO UPDATE SET
			   count = error_groups.count + excluded.count,
			   message = excluded.message,
			   stacktrace = excluded.stacktrace,
			   commit_sha = excluded.commit_sha,
			   last_seen_at = excluded.last_seen_at,
			   resolved_at = NULL`,
			uuid.NewString(), projectID, p.Environment, e.Fingerprint, e.Message, e.Route, e.Method, maxInt64(1, e.Count), e.Stacktrace, p.CommitSHA, now,
		)
		if err != nil {
			return err
		}
	}

	return tx.Commit()
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func (s *Store) ListAPIMetrics(ctx context.Context, projectID string) ([]APIMetricAggregate, error) {
	since := time.Now().UTC().Add(-24 * time.Hour)
	q := `SELECT route, method, project_id, SUM(req_count), SUM(err_4xx), SUM(err_5xx), AVG(p50_ms), MAX(p95_ms), MAX(p99_ms)
	      FROM api_metrics WHERE time >= ?`
	var rows *sql.Rows
	var err error
	if projectID != "" {
		rows, err = s.db.QueryContext(ctx, q+` AND project_id = ? GROUP BY route, method, project_id ORDER BY SUM(req_count) DESC LIMIT 100`, since, projectID)
	} else {
		rows, err = s.db.QueryContext(ctx, q+` GROUP BY route, method, project_id ORDER BY SUM(req_count) DESC LIMIT 100`, since)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]APIMetricAggregate, 0)
	for rows.Next() {
		var a APIMetricAggregate
		if err := rows.Scan(&a.Route, &a.Method, &a.ProjectID, &a.TotalCount, &a.Err4xx, &a.Err5xx, &a.AvgP50Ms, &a.MaxP95Ms, &a.MaxP99Ms); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ListErrorGroups(ctx context.Context, projectID string) ([]ErrorGroup, error) {
	q := `SELECT id, project_id, environment, fingerprint, message, route, method, count, stacktrace, commit_sha, last_seen_at, resolved_at FROM error_groups`
	var rows *sql.Rows
	var err error
	if projectID != "" {
		rows, err = s.db.QueryContext(ctx, q+` WHERE project_id = ? ORDER BY resolved_at IS NOT NULL, last_seen_at DESC LIMIT 50`, projectID)
	} else {
		rows, err = s.db.QueryContext(ctx, q+` ORDER BY resolved_at IS NOT NULL, last_seen_at DESC LIMIT 50`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ErrorGroup, 0)
	for rows.Next() {
		var g ErrorGroup
		var resolved sql.NullTime
		if err := rows.Scan(&g.ID, &g.ProjectID, &g.Environment, &g.Fingerprint, &g.Message, &g.Route, &g.Method, &g.Count, &g.Stacktrace, &g.CommitSHA, &g.LastSeenAt, &resolved); err != nil {
			return nil, err
		}
		if resolved.Valid {
			g.ResolvedAt = &resolved.Time
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ResolveErrorGroup marks an error as fixed. The next occurrence reopens it.
func (s *Store) ResolveErrorGroup(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE error_groups SET resolved_at = ? WHERE id = ?`, time.Now().UTC(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListAlertRules(ctx context.Context) ([]AlertRule, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, metric_type, target_id, threshold, duration_sec, cooldown_sec, channel_type, channel_target, enabled, created_at FROM alert_rules ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AlertRule, 0)
	for rows.Next() {
		var r AlertRule
		var en int
		if err := rows.Scan(&r.ID, &r.Name, &r.MetricType, &r.TargetID, &r.Threshold, &r.DurationSec, &r.CooldownSec, &r.ChannelType, &r.ChannelTarget, &en, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Enabled = en == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) CreateAlertRule(ctx context.Context, r AlertRule) (*AlertRule, error) {
	if r.Name == "" || r.MetricType == "" {
		return nil, errors.New("name and metric_type are required")
	}
	if r.ID == "" {
		r.ID = "rule_" + uuid.NewString()[:10]
	}
	if r.TargetID == "" {
		r.TargetID = "*"
	}
	if r.CooldownSec == 0 {
		r.CooldownSec = 300
	}
	r.CreatedAt = time.Now().UTC()
	en := 0
	if r.Enabled {
		en = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO alert_rules (id, name, metric_type, target_id, threshold, duration_sec, cooldown_sec, channel_type, channel_target, enabled, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Name, r.MetricType, r.TargetID, r.Threshold, r.DurationSec, r.CooldownSec, r.ChannelType, r.ChannelTarget, en, r.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) UpdateAlertRuleEnabled(ctx context.Context, id string, enabled bool) error {
	en := 0
	if enabled {
		en = 1
	}
	_, err := s.db.ExecContext(ctx, `UPDATE alert_rules SET enabled = ? WHERE id = ?`, en, id)
	return err
}

func (s *Store) DeleteAlertRule(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM alert_rules WHERE id = ?`, id)
	return err
}

func (s *Store) CreateOrGetOpenIncident(ctx context.Context, inc Incident) (*Incident, bool, error) {
	var existing Incident
	var resAt sql.NullTime
	err := s.db.QueryRowContext(ctx,
		`SELECT id, rule_id, target_type, target_id, target_name, severity, title, details, status, suppressed_by_node_id, ack_by, created_at, resolved_at
		 FROM incidents WHERE rule_id = ? AND target_id = ? AND status != 'resolved' ORDER BY created_at DESC LIMIT 1`,
		inc.RuleID, inc.TargetID,
	).Scan(&existing.ID, &existing.RuleID, &existing.TargetType, &existing.TargetID, &existing.TargetName, &existing.Severity, &existing.Title,
		&existing.Details, &existing.Status, &existing.SuppressedByNode, &existing.AckBy, &existing.CreatedAt, &resAt)
	if err == nil && existing.ID != "" {
		// A suppressed incident whose root cause cleared becomes a real open incident.
		if existing.Status == "suppressed" && inc.Status != "suppressed" {
			_, _ = s.db.ExecContext(ctx,
				`UPDATE incidents SET status = 'open', severity = ?, title = ?, details = ?, suppressed_by_node_id = '' WHERE id = ?`,
				inc.Severity, inc.Title, inc.Details, existing.ID)
			existing.Status, existing.Severity, existing.Title, existing.Details, existing.SuppressedByNode = "open", inc.Severity, inc.Title, inc.Details, ""
			return &existing, true, nil
		}
		return &existing, false, nil
	}
	if inc.ID == "" {
		inc.ID = "inc_" + uuid.NewString()[:10]
	}
	if inc.Status == "" {
		inc.Status = "open"
	}
	inc.CreatedAt = time.Now().UTC()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO incidents (id, rule_id, target_type, target_id, target_name, severity, title, details, status, suppressed_by_node_id, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inc.ID, inc.RuleID, inc.TargetType, inc.TargetID, inc.TargetName, inc.Severity, inc.Title, inc.Details, inc.Status, inc.SuppressedByNode, inc.CreatedAt,
	)
	if err != nil {
		return nil, false, err
	}
	return &inc, true, nil
}

func (s *Store) ResolveIncidentsByRuleTarget(ctx context.Context, ruleID, targetID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE incidents SET status = 'resolved', resolved_at = ? WHERE rule_id = ? AND target_id = ? AND status != 'resolved'`,
		time.Now().UTC(), ruleID, targetID,
	)
	return err
}

func (s *Store) ListIncidents(ctx context.Context, statusFilter string) ([]Incident, error) {
	q := `SELECT id, rule_id, target_type, target_id, target_name, severity, title, details, status, suppressed_by_node_id, ack_by, created_at, resolved_at FROM incidents`
	var rows *sql.Rows
	var err error
	if statusFilter != "" && statusFilter != "all" {
		rows, err = s.db.QueryContext(ctx, q+` WHERE status = ? ORDER BY created_at DESC LIMIT 100`, statusFilter)
	} else {
		rows, err = s.db.QueryContext(ctx, q+` ORDER BY created_at DESC LIMIT 100`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Incident, 0)
	for rows.Next() {
		var i Incident
		var resAt sql.NullTime
		if err := rows.Scan(&i.ID, &i.RuleID, &i.TargetType, &i.TargetID, &i.TargetName, &i.Severity, &i.Title, &i.Details, &i.Status, &i.SuppressedByNode, &i.AckBy, &i.CreatedAt, &resAt); err != nil {
			return nil, err
		}
		if resAt.Valid {
			t := resAt.Time
			i.ResolvedAt = &t
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) AckIncident(ctx context.Context, id, userEmail string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE incidents SET status = 'acknowledged', ack_by = ? WHERE id = ? AND status = 'open'`, userEmail, id)
	return err
}

func (s *Store) ResolveIncident(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE incidents SET status = 'resolved', resolved_at = ? WHERE id = ?`, time.Now().UTC(), id)
	return err
}

func (s *Store) IsInMaintenance(ctx context.Context, targetID string) bool {
	now := time.Now().UTC()
	var cnt int
	_ = s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM maintenance_windows WHERE starts_at <= ? AND ends_at >= ? AND (target_id = '*' OR target_id = ?)`,
		now, now, targetID,
	).Scan(&cnt)
	return cnt > 0
}

func (s *Store) ListMaintenanceWindows(ctx context.Context) ([]MaintenanceWindow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, target_type, target_id, starts_at, ends_at, created_by, created_at FROM maintenance_windows ORDER BY starts_at DESC LIMIT 50`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MaintenanceWindow, 0)
	for rows.Next() {
		var m MaintenanceWindow
		if err := rows.Scan(&m.ID, &m.Name, &m.TargetType, &m.TargetID, &m.StartsAt, &m.EndsAt, &m.CreatedBy, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) CreateMaintenanceWindow(ctx context.Context, m MaintenanceWindow) (*MaintenanceWindow, error) {
	if m.Name == "" || m.EndsAt.Before(m.StartsAt) {
		return nil, errors.New("valid name and time range are required")
	}
	if m.ID == "" {
		m.ID = "mnt_" + uuid.NewString()[:10]
	}
	if m.TargetID == "" {
		m.TargetID = "*"
	}
	if m.TargetType == "" {
		m.TargetType = "all"
	}
	m.CreatedAt = time.Now().UTC()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO maintenance_windows (id, name, target_type, target_id, starts_at, ends_at, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.Name, m.TargetType, m.TargetID, m.StartsAt, m.EndsAt, m.CreatedBy, m.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Store) DeleteMaintenanceWindow(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM maintenance_windows WHERE id = ?`, id)
	return err
}

// UpdateAlertRuleChannel replaces the channel of an alert rule (target should already be sealed).
func (s *Store) UpdateAlertRuleChannel(ctx context.Context, id, channelType, channelTarget string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE alert_rules SET channel_type = ?, channel_target = ? WHERE id = ?`, channelType, channelTarget, id)
	return err
}

// BackupSupported reports whether nodos-agent can dump this engine.
func BackupSupported(engine string) bool {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "postgres", "postgresql", "mysql", "mariadb", "redis", "sqlite":
		return true
	}
	return false
}

// LastScheduledBackupAt returns, per database, the time of its most recent scheduled backup attempt.
func (s *Store) LastScheduledBackupAt(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT b.database_id, b.created_at FROM db_backups b
		 WHERE b.trigger_source = 'scheduled'
		   AND b.created_at = (SELECT MAX(x.created_at) FROM db_backups x WHERE x.database_id = b.database_id AND x.trigger_source = 'scheduled')`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var t time.Time
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}
