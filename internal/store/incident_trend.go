package store

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

// IncidentDay counts the incidents that started on one day.
type IncidentDay struct {
	Date     string `json:"date"` // YYYY-MM-DD in the time zone of the server
	Critical int    `json:"critical"`
	Warning  int    `json:"warning"`
}

// IncidentRepeat is one rule that fired on one target, with how often and for how long.
type IncidentRepeat struct {
	RuleID     string    `json:"rule_id"`
	RuleName   string    `json:"rule_name"`
	TargetName string    `json:"target_name"`
	Severity   string    `json:"severity"`
	Count      int       `json:"count"`
	Minutes    int       `json:"minutes"` // total time the problem lasted within the period
	LastAt     time.Time `json:"last_at"`
	Open       bool      `json:"open"`
}

// IncidentTrend sums up a period and compares it with the one before.
type IncidentTrend struct {
	Days     []IncidentDay    `json:"days"`
	Top      []IncidentRepeat `json:"top"`
	Total    int              `json:"total"`
	Previous int              `json:"previous"` // incidents in the equally long period before
}

const maxTrendRepeats = 10

// IncidentTrend covers the last n calendar days, today included. Incidents that Nodos suppressed because
// their server was offline are left out: the offline server already counts.
func (s *Store) IncidentTrend(ctx context.Context, n int, now time.Time) (IncidentTrend, error) {
	local := now.Local()
	start := time.Date(local.Year(), local.Month(), local.Day()-n+1, 0, 0, 0, 0, time.Local)
	before := start.AddDate(0, 0, -n)
	out := IncidentTrend{Days: make([]IncidentDay, n), Top: []IncidentRepeat{}}
	index := make(map[string]int, n)
	for i := range out.Days {
		d := start.AddDate(0, 0, i).Format("2006-01-02")
		out.Days[i].Date = d
		index[d] = i
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT i.rule_id, COALESCE(r.name, ''), i.target_id, i.target_name, i.severity, i.title, i.status, i.created_at, i.resolved_at
		 FROM incidents i LEFT JOIN alert_rules r ON r.id = i.rule_id
		 WHERE i.status != 'suppressed' AND i.suppressed_by_node_id = '' AND i.created_at >= ? ORDER BY i.created_at`, before.UTC())
	if err != nil {
		return out, err
	}
	defer rows.Close()
	groups := map[string]*IncidentRepeat{}
	for rows.Next() {
		var ruleID, ruleName, targetID, targetName, severity, title, status string
		var created time.Time
		var resolved sql.NullTime
		if err := rows.Scan(&ruleID, &ruleName, &targetID, &targetName, &severity, &title, &status, &created, &resolved); err != nil {
			return out, err
		}
		if created.Before(start) {
			out.Previous++
			continue
		}
		i, ok := index[created.Local().Format("2006-01-02")]
		if !ok {
			continue // a clock that ran ahead
		}
		out.Total++
		if severity == "critical" {
			out.Days[i].Critical++
		} else {
			out.Days[i].Warning++
		}
		g := groups[ruleID+"\x00"+targetID]
		if g == nil {
			if ruleName == "" { // the rule was deleted
				ruleName = title
			}
			g = &IncidentRepeat{RuleID: ruleID, RuleName: ruleName, Severity: severity}
			groups[ruleID+"\x00"+targetID] = g
		}
		g.Count++
		g.TargetName, g.LastAt, g.Open = targetName, created, status != "resolved"
		end := now
		if resolved.Valid {
			end = resolved.Time
		}
		if end.After(created) {
			g.Minutes += int(end.Sub(created).Minutes())
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	for _, g := range groups {
		out.Top = append(out.Top, *g)
	}
	sort.Slice(out.Top, func(a, b int) bool {
		x, y := out.Top[a], out.Top[b]
		if x.Count != y.Count {
			return x.Count > y.Count
		}
		return x.Minutes > y.Minutes || (x.Minutes == y.Minutes && x.TargetName < y.TargetName)
	})
	if len(out.Top) > maxTrendRepeats {
		out.Top = out.Top[:maxTrendRepeats]
	}
	return out, nil
}
