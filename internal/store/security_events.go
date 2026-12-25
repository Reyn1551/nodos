package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/reynboo/nodos/internal/protocol"
)

// SecurityEvent is something that happened once (a new SSH login address, a newly opened port, a lockout),
// as opposed to an incident, which stays open while a condition lasts.
type SecurityEvent struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // ssh_login_new_ip | port_opened | login_lockout | login_new_ip
	Severity  string    `json:"severity"`
	NodeID    string    `json:"node_id,omitempty"`
	NodeName  string    `json:"node_name,omitempty"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail"`
	CreatedAt time.Time `json:"created_at"`
}

// Dismissal hides an inbox item or accepts the risk of a security finding.
type Dismissal struct {
	Key       string     `json:"key"`
	Reason    string     `json:"reason"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	Until     *time.Time `json:"until,omitempty"` // nil = until restored
}

const securityDDL = `
CREATE TABLE IF NOT EXISTS security_events (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	severity TEXT NOT NULL,
	node_id TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL,
	detail TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_security_events_time ON security_events(created_at DESC);

CREATE TABLE IF NOT EXISTS node_ssh_sources (
	node_id TEXT NOT NULL,
	user TEXT NOT NULL,
	ip_addr TEXT NOT NULL,
	first_seen_at INTEGER NOT NULL,
	PRIMARY KEY(node_id, user, ip_addr),
	FOREIGN KEY(node_id) REFERENCES vps_nodes(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS dismissals (
	key TEXT PRIMARY KEY,
	reason TEXT NOT NULL DEFAULT '',
	created_by TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	until INTEGER NOT NULL DEFAULT 0
);
`

// AddSecurityEvent stores one event.
func (s *Store) AddSecurityEvent(ctx context.Context, e SecurityEvent) (*SecurityEvent, error) {
	e.ID = uuid.NewString()
	e.CreatedAt = time.Now().UTC().Truncate(time.Second)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO security_events (id, kind, severity, node_id, title, detail, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.Kind, e.Severity, e.NodeID, e.Title, e.Detail, e.CreatedAt.Unix(),
	)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// ListSecurityEvents returns events since a time, newest first.
func (s *Store) ListSecurityEvents(ctx context.Context, since time.Time, limit int) ([]SecurityEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.id, e.kind, e.severity, e.node_id, COALESCE(n.name, ''), e.title, e.detail, e.created_at
		 FROM security_events e LEFT JOIN vps_nodes n ON n.id = e.node_id
		 WHERE e.created_at >= ? ORDER BY e.created_at DESC LIMIT ?`, since.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SecurityEvent, 0)
	for rows.Next() {
		var e SecurityEvent
		var at int64
		if err := rows.Scan(&e.ID, &e.Kind, &e.Severity, &e.NodeID, &e.NodeName, &e.Title, &e.Detail, &at); err != nil {
			return nil, err
		}
		e.CreatedAt = time.Unix(at, 0).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// SwapHostSecurity stores a new security snapshot and returns the previous one (nil on the first report).
func (s *Store) SwapHostSecurity(ctx context.Context, nodeID string, cur protocol.HostSecurity) (*protocol.HostSecurity, error) {
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT security_json FROM vps_nodes WHERE id = ?`, nodeID).Scan(&raw); err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE vps_nodes SET security_json = ? WHERE id = ?`, mustJSON(cur), nodeID); err != nil {
		return nil, err
	}
	return decodeHostSecurity(raw), nil
}

func decodeHostSecurity(raw string) *protocol.HostSecurity {
	if raw == "" {
		return nil
	}
	var h protocol.HostSecurity
	if json.Unmarshal([]byte(raw), &h) != nil {
		return nil
	}
	return &h
}

// RememberSSHSource records a user/address pair that logged in over SSH and reports whether it is new.
func (s *Store) RememberSSHSource(ctx context.Context, nodeID, user, ip string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO node_ssh_sources (node_id, user, ip_addr, first_seen_at) VALUES (?, ?, ?, ?)`, nodeID, user, ip, time.Now().Unix())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Dismiss hides a key. A zero until keeps it hidden until it is restored.
func (s *Store) Dismiss(ctx context.Context, key, reason, by string, until time.Time) error {
	var u int64
	if !until.IsZero() {
		u = until.Unix()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO dismissals (key, reason, created_by, created_at, until) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET reason = excluded.reason, created_by = excluded.created_by, created_at = excluded.created_at, until = excluded.until`,
		key, reason, by, time.Now().Unix(), u)
	return err
}

// Restore brings a dismissed key back.
func (s *Store) Restore(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM dismissals WHERE key = ?`, key)
	return err
}

// ActiveDismissals returns every dismissal that still applies, by key.
func (s *Store) ActiveDismissals(ctx context.Context) (map[string]Dismissal, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, reason, created_by, created_at, until FROM dismissals WHERE until = 0 OR until > ?`, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Dismissal{}
	for rows.Next() {
		var d Dismissal
		var at, until int64
		if err := rows.Scan(&d.Key, &d.Reason, &d.CreatedBy, &at, &until); err != nil {
			return nil, err
		}
		d.CreatedAt = time.Unix(at, 0).UTC()
		if until > 0 {
			t := time.Unix(until, 0).UTC()
			d.Until = &t
		}
		out[d.Key] = d
	}
	return out, rows.Err()
}

// CountAuditActions counts audit entries for an action since a time.
func (s *Store) CountAuditActions(ctx context.Context, action string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs WHERE action = ? AND created_at >= ?`, action, since.UTC()).Scan(&n)
	return n, err
}
