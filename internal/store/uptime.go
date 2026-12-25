package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const uptimeDDL = `
CREATE TABLE IF NOT EXISTS endpoint_hourly (
	endpoint_id TEXT NOT NULL,
	hour INTEGER NOT NULL,
	checks INTEGER NOT NULL DEFAULT 0,
	ok INTEGER NOT NULL DEFAULT 0,
	latency_sum REAL NOT NULL DEFAULT 0,
	latency_max REAL NOT NULL DEFAULT 0,
	PRIMARY KEY(endpoint_id, hour),
	FOREIGN KEY(endpoint_id) REFERENCES api_endpoints(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS endpoint_outages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	endpoint_id TEXT NOT NULL,
	started_at INTEGER NOT NULL,
	ended_at INTEGER NOT NULL DEFAULT 0,
	reason TEXT NOT NULL DEFAULT '',
	FOREIGN KEY(endpoint_id) REFERENCES api_endpoints(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_endpoint_outages ON endpoint_outages(endpoint_id, started_at DESC);

CREATE TABLE IF NOT EXISTS project_audit_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project_id TEXT NOT NULL,
	score INTEGER NOT NULL,
	warn INTEGER NOT NULL,
	fail INTEGER NOT NULL,
	created_at INTEGER NOT NULL,
	FOREIGN KEY(project_id) REFERENCES projects(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_project_audit_history ON project_audit_history(project_id, created_at DESC);
`

// uptimeRetention is how long hourly uptime, outages and audit scores are kept.
const uptimeRetention = 90 * 24 * time.Hour

// EndpointCheck is the outcome of one synthetic check.
type EndpointCheck struct {
	At           time.Time
	Status       string // healthy | degraded | down
	StatusCode   int
	LatencyMs    float64
	SSLExpiresAt *time.Time
	Error        string // why it is down, in words
}

// UptimeBucket is one bar of the uptime chart. Checks is 0 when nothing ran in that period.
type UptimeBucket struct {
	Start  time.Time `json:"start"`
	Checks int       `json:"checks"`
	OK     int       `json:"ok"`
	AvgMs  float64   `json:"avg_ms"`
	MaxMs  float64   `json:"max_ms"`
}

// UptimeSummary holds uptime percentages; a value of -1 means there is no data yet.
type UptimeSummary struct {
	Pct24h   float64        `json:"pct_24h"`
	Pct7d    float64        `json:"pct_7d"`
	Pct30d   float64        `json:"pct_30d"`
	AvgMs24h float64        `json:"avg_ms_24h"`
	Bars     []UptimeBucket `json:"bars"` // last 24 hours, one per hour, oldest first
}

// Outage is one continuous period in which an endpoint was down.
type Outage struct {
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Reason    string     `json:"reason"`
}

// RecordEndpointCheck updates the endpoint, its hourly uptime, and its outage log in one transaction.
func (s *Store) RecordEndpointCheck(ctx context.Context, id string, c EndpointCheck) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	at := c.At.UTC()
	res, err := tx.ExecContext(ctx,
		`UPDATE api_endpoints SET status = ?, last_status_code = ?, last_latency_ms = ?, ssl_expires_at = COALESCE(?, ssl_expires_at), last_error = ?, last_checked_at = ? WHERE id = ?`,
		c.Status, c.StatusCode, c.LatencyMs, c.SSLExpiresAt, c.Error, at, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err // the endpoint was deleted while it was being checked
	}

	ok, latSum := 0, 0.0
	if c.Status != "down" {
		ok, latSum = 1, c.LatencyMs
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO endpoint_hourly (endpoint_id, hour, checks, ok, latency_sum, latency_max) VALUES (?, ?, 1, ?, ?, ?)
		 ON CONFLICT(endpoint_id, hour) DO UPDATE SET checks = checks + 1, ok = ok + excluded.ok,
		   latency_sum = latency_sum + excluded.latency_sum, latency_max = MAX(latency_max, excluded.latency_max)`,
		id, at.Truncate(time.Hour).Unix(), ok, latSum, latSum); err != nil {
		return err
	}

	var openID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM endpoint_outages WHERE endpoint_id = ? AND ended_at = 0 LIMIT 1`, id).Scan(&openID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if c.Status == "down" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO endpoint_outages (endpoint_id, started_at, reason) VALUES (?, ?, ?)`, id, at.Unix(), c.Error); err != nil {
				return err
			}
		}
	case err != nil:
		return err
	case c.Status != "down":
		if _, err := tx.ExecContext(ctx, `UPDATE endpoint_outages SET ended_at = ? WHERE id = ?`, at.Unix(), openID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UptimeSummaries returns uptime for every endpoint, keyed by endpoint ID.
func (s *Store) UptimeSummaries(ctx context.Context, now time.Time) (map[string]UptimeSummary, error) {
	thisHour := now.UTC().Truncate(time.Hour)
	first24 := thisHour.Add(-23 * time.Hour)
	first7d := thisHour.Add(-7*24*time.Hour + time.Hour)
	first30d := thisHour.Add(-30*24*time.Hour + time.Hour)

	rows, err := s.db.QueryContext(ctx,
		`SELECT endpoint_id, hour, checks, ok, latency_sum, latency_max FROM endpoint_hourly WHERE hour >= ? ORDER BY hour ASC`, first30d.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type acc struct {
		c24, o24, c7, o7, c30, o30 int
		lat                        float64
		bars                       []UptimeBucket
	}
	accs := map[string]*acc{}
	for rows.Next() {
		var id string
		var hour int64
		var checks, ok int
		var sum, max float64
		if err := rows.Scan(&id, &hour, &checks, &ok, &sum, &max); err != nil {
			return nil, err
		}
		a := accs[id]
		if a == nil {
			a = &acc{bars: make([]UptimeBucket, 24)}
			for i := range a.bars {
				a.bars[i].Start = first24.Add(time.Duration(i) * time.Hour)
			}
			accs[id] = a
		}
		a.c30 += checks
		a.o30 += ok
		if hour >= first7d.Unix() {
			a.c7 += checks
			a.o7 += ok
		}
		if i := int((hour - first24.Unix()) / 3600); hour >= first24.Unix() && i < 24 {
			a.c24 += checks
			a.o24 += ok
			a.lat += sum
			b := &a.bars[i]
			b.Checks, b.OK, b.MaxMs = checks, ok, max
			if ok > 0 {
				b.AvgMs = sum / float64(ok)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	pct := func(ok, checks int) float64 {
		if checks == 0 {
			return -1
		}
		return float64(ok) / float64(checks) * 100
	}
	out := make(map[string]UptimeSummary, len(accs))
	for id, a := range accs {
		u := UptimeSummary{Pct24h: pct(a.o24, a.c24), Pct7d: pct(a.o7, a.c7), Pct30d: pct(a.o30, a.c30), Bars: a.bars}
		if a.o24 > 0 {
			u.AvgMs24h = a.lat / float64(a.o24)
		}
		out[id] = u
	}
	return out, nil
}

// EndpointHistory returns evenly sized uptime buckets covering span up to now, oldest first.
func (s *Store) EndpointHistory(ctx context.Context, id string, now time.Time, span, bucket time.Duration) ([]UptimeBucket, error) {
	end := now.UTC().Truncate(time.Hour).Add(time.Hour)
	start := end.Add(-span)
	n := int(span / bucket)
	out := make([]UptimeBucket, n)
	sums := make([]float64, n)
	for i := range out {
		out[i].Start = start.Add(time.Duration(i) * bucket)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT hour, checks, ok, latency_sum, latency_max FROM endpoint_hourly WHERE endpoint_id = ? AND hour >= ? ORDER BY hour ASC`, id, start.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var hour int64
		var checks, ok int
		var sum, max float64
		if err := rows.Scan(&hour, &checks, &ok, &sum, &max); err != nil {
			return nil, err
		}
		i := int((hour - start.Unix()) / int64(bucket/time.Second))
		if i < 0 || i >= n {
			continue
		}
		out[i].Checks += checks
		out[i].OK += ok
		sums[i] += sum
		if max > out[i].MaxMs {
			out[i].MaxMs = max
		}
	}
	for i := range out {
		if out[i].OK > 0 {
			out[i].AvgMs = sums[i] / float64(out[i].OK)
		}
	}
	return out, rows.Err()
}

// ListOutages returns an endpoint's outages, newest first.
func (s *Store) ListOutages(ctx context.Context, id string, limit int) ([]Outage, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT started_at, ended_at, reason FROM endpoint_outages WHERE endpoint_id = ? ORDER BY started_at DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Outage, 0)
	for rows.Next() {
		var o Outage
		var start, end int64
		if err := rows.Scan(&start, &end, &o.Reason); err != nil {
			return nil, err
		}
		o.StartedAt = time.Unix(start, 0).UTC()
		if end > 0 {
			t := time.Unix(end, 0).UTC()
			o.EndedAt = &t
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// UpdateAPIEndpoint edits a check. Pausing closes an open outage so downtime is not counted while paused.
func (s *Store) UpdateAPIEndpoint(ctx context.Context, ep APIEndpoint) error {
	paused := 0
	status := "pending"
	if ep.Paused {
		paused, status = 1, "paused"
		if _, err := s.db.ExecContext(ctx, `UPDATE endpoint_outages SET ended_at = ? WHERE endpoint_id = ? AND ended_at = 0`, time.Now().Unix(), ep.ID); err != nil {
			return err
		}
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE api_endpoints SET project_id = ?, name = ?, url = ?, method = ?, interval_sec = ?, expected_status = ?, paused = ?, status = ?, last_error = '', last_checked_at = NULL WHERE id = ?`,
		ep.ProjectID, strings.TrimSpace(ep.Name), ep.URL, ep.Method, ep.IntervalSec, ep.ExpectedStatus, paused, status, ep.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// AuditScore is one point of a project's audit trend.
type AuditScore struct {
	At    time.Time `json:"at"`
	Score int       `json:"score"`
	Warn  int       `json:"warn"`
	Fail  int       `json:"fail"`
}

// AddAuditScore appends to a project's audit trend.
func (s *Store) AddAuditScore(ctx context.Context, projectID string, a AuditScore) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO project_audit_history (project_id, score, warn, fail, created_at) VALUES (?, ?, ?, ?, ?)`,
		projectID, a.Score, a.Warn, a.Fail, a.At.Unix())
	return err
}

// ListAuditScores returns the latest audit scores of a project, oldest first.
func (s *Store) ListAuditScores(ctx context.Context, projectID string, limit int) ([]AuditScore, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT score, warn, fail, created_at FROM (SELECT * FROM project_audit_history WHERE project_id = ? ORDER BY created_at DESC, id DESC LIMIT ?) ORDER BY created_at ASC, id ASC`,
		projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuditScore, 0)
	for rows.Next() {
		var a AuditScore
		var at int64
		if err := rows.Scan(&a.Score, &a.Warn, &a.Fail, &at); err != nil {
			return nil, err
		}
		a.At = time.Unix(at, 0).UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}
