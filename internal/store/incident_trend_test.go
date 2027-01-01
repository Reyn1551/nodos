package store

import (
	"context"
	"testing"
	"time"
)

func TestIncidentTrend(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rule, err := st.CreateAlertRule(ctx, AlertRule{Name: "High CPU", MetricType: "cpu_pct", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 31, 15, 0, 0, 0, time.Local)
	add := func(ruleID, target, severity, status string, daysAgo int, open time.Duration) {
		t.Helper()
		created := now.AddDate(0, 0, -daysAgo)
		inc, _, err := st.CreateOrGetOpenIncident(ctx, Incident{RuleID: ruleID, TargetID: target, TargetName: target, Severity: severity, Title: "title", Status: status})
		if err != nil {
			t.Fatal(err)
		}
		var resolved any
		if open > 0 {
			resolved, status = created.Add(open).UTC(), "resolved"
		}
		if _, err := st.db.Exec(`UPDATE incidents SET created_at = ?, resolved_at = ?, status = ? WHERE id = ?`, created.UTC(), resolved, status, inc.ID); err != nil {
			t.Fatal(err)
		}
	}
	add(rule.ID, "web", "warning", "open", 0, 10*time.Minute)
	add(rule.ID, "web", "warning", "open", 0, 20*time.Minute)
	add(rule.ID, "web", "warning", "open", 6, time.Hour) // first day of the period
	add(rule.ID, "web", "warning", "open", 7, time.Hour) // the period before
	add(rule.ID, "web", "warning", "open", 14, time.Hour)
	add("gone", "db", "critical", "open", 1, 0)
	add("gone", "api", "warning", "suppressed", 1, 0)

	got, err := st.IncidentTrend(ctx, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 4 || got.Previous != 1 || len(got.Days) != 7 {
		t.Fatalf("%+v", got)
	}
	if got.Days[0].Date != "2026-12-25" || got.Days[0].Warning != 1 || got.Days[5].Critical != 1 || got.Days[6].Warning != 2 {
		t.Fatalf("%+v", got.Days)
	}
	if len(got.Top) != 2 || got.Top[0].RuleName != "High CPU" || got.Top[0].Count != 3 || got.Top[0].Minutes != 90 || got.Top[0].Open {
		t.Fatalf("%+v", got.Top)
	}
	if db := got.Top[1]; db.RuleName != "title" || !db.Open || db.Minutes != 24*60 {
		t.Fatalf("an open incident of a deleted rule: %+v", db)
	}
}
