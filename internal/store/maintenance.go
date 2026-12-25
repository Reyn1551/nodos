package store

import (
	"context"
	"time"
)

// NodeDiskSamples returns (time, disk_used_pct) observations for a node since the given time, oldest first.
func (s *Store) NodeDiskSamples(ctx context.Context, nodeID string, since time.Time) ([]time.Time, []float64, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT time, disk_used_pct FROM node_metrics WHERE node_id = ? AND time >= ? ORDER BY time ASC`,
		nodeID, since,
	)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var ts []time.Time
	var vals []float64
	for rows.Next() {
		var t time.Time
		var v float64
		if err := rows.Scan(&t, &v); err != nil {
			return nil, nil, err
		}
		ts = append(ts, t)
		vals = append(vals, v)
	}
	return ts, vals, rows.Err()
}

// OpenIncidentTargets returns target IDs of unresolved incidents for a rule.
func (s *Store) OpenIncidentTargets(ctx context.Context, ruleID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT target_id FROM incidents WHERE rule_id = ? AND status != 'resolved'`, ruleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ListUsers returns all user accounts (password hashes included for internal checks only).
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, email, name, password_hash, role, totp_secret_enc, totp_enabled, created_at FROM users ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]User, 0)
	for rows.Next() {
		var u User
		var en int
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.Role, &u.TOTPSecretEnc, &en, &u.CreatedAt); err != nil {
			return nil, err
		}
		u.TOTPEnabled = en == 1
		out = append(out, u)
	}
	return out, rows.Err()
}

// DefaultAlertRulesV2 are the maintenance rules added on top of the original four defaults.
// An empty channel target means "use the default notification channel from Settings".
func DefaultAlertRulesV2() []AlertRule {
	return []AlertRule{
		{Name: "High Memory Usage (>92%)", MetricType: "mem_pct", Threshold: 92, DurationSec: 120, CooldownSec: 900},
		{Name: "Disk Full Within 7 Days (forecast)", MetricType: "disk_forecast_days", Threshold: 7, DurationSec: 0, CooldownSec: 86400},
		{Name: "TLS Certificate Expires Within 14 Days", MetricType: "ssl_expiry_days", Threshold: 14, DurationSec: 0, CooldownSec: 86400},
		{Name: "Project Container Stopped or Unhealthy", MetricType: "container_unhealthy", Threshold: 0, DurationSec: 60, CooldownSec: 1800},
		{Name: "Systemd Service Failed", MetricType: "systemd_failed", Threshold: 0, DurationSec: 60, CooldownSec: 3600},
		{Name: "No Successful Backup in 36 Hours", MetricType: "backup_stale", Threshold: 36, DurationSec: 0, CooldownSec: 43200},
		{Name: "Database Backup Failed", MetricType: "backup_failed", Threshold: 0, DurationSec: 0, CooldownSec: 43200},
		{Name: "Pending OS Security Updates", MetricType: "os_updates", Threshold: 1, DurationSec: 0, CooldownSec: 604800},
	}
}

// SeedAlertRulesV2 adds the v2 default rules once; deleting one later keeps it deleted.
func (s *Store) SeedAlertRulesV2(ctx context.Context) error {
	return s.seedAlertRulesOnce(ctx, "seed.alert_rules.v2", DefaultAlertRulesV2())
}

// SeedAlertRulesV3 adds the security rule once.
func (s *Store) SeedAlertRulesV3(ctx context.Context) error {
	return s.seedAlertRulesOnce(ctx, "seed.alert_rules.v3", []AlertRule{
		{Name: "Critical Server Security Finding", MetricType: "host_security", Threshold: 1, DurationSec: 0, CooldownSec: 604800},
	})
}

func (s *Store) seedAlertRulesOnce(ctx context.Context, doneKey string, rules []AlertRule) error {
	if _, done, err := s.GetSetting(ctx, doneKey); err != nil || done {
		return err
	}
	existing, err := s.ListAlertRules(ctx)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, r := range existing {
		have[r.MetricType] = true
	}
	for _, r := range rules {
		if have[r.MetricType] {
			continue
		}
		r.TargetID = "*"
		r.ChannelType = "default"
		r.Enabled = true
		if _, err := s.CreateAlertRule(ctx, r); err != nil {
			return err
		}
	}
	return s.SetSetting(ctx, doneKey, time.Now().UTC().Format(time.RFC3339))
}
