package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestUptimeAndOutages(t *testing.T) {
	st, ctx := openTest(t), t.Context()
	ep, err := st.CreateAPIEndpoint(ctx, APIEndpoint{Name: "a", URL: "https://example.com"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Hour).Add(30 * time.Minute)
	rec := func(ago time.Duration, status string, ms float64) {
		if err := st.RecordEndpointCheck(ctx, ep.ID, EndpointCheck{At: now.Add(-ago), Status: status, LatencyMs: ms, Error: "boom"}); err != nil {
			t.Fatal(err)
		}
	}
	rec(48*time.Hour, "healthy", 100)
	rec(3*time.Hour, "healthy", 100)
	rec(2*time.Hour, "down", 0)
	rec(2*time.Hour-time.Minute, "down", 0)
	rec(time.Hour, "degraded", 2000)

	sums, err := st.UptimeSummaries(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	u := sums[ep.ID]
	if u.Pct24h != 50 || u.Pct7d != 60 || len(u.Bars) != 24 || u.AvgMs24h != 1050 {
		t.Fatalf("summary: %+v", u)
	}
	if b := u.Bars[21]; b.Checks != 2 || b.OK != 0 {
		t.Fatalf("the bar for two hours ago: %+v", b)
	}
	outs, _ := st.ListOutages(ctx, ep.ID, 10)
	if len(outs) != 1 || outs[0].EndedAt == nil || outs[0].EndedAt.Sub(outs[0].StartedAt) != time.Hour || outs[0].Reason != "boom" {
		t.Fatalf("outages: %+v", outs)
	}
	hist, _ := st.EndpointHistory(ctx, ep.ID, now, 7*24*time.Hour, 4*time.Hour)
	total := 0
	for _, b := range hist {
		total += b.Checks
	}
	if len(hist) != 42 || total != 5 {
		t.Fatalf("history: %d buckets, %d checks", len(hist), total)
	}

	rec(0, "down", 0)
	ep.Paused, ep.Method = true, "GET"
	if err := st.UpdateAPIEndpoint(ctx, *ep); err != nil {
		t.Fatal(err)
	}
	if outs, _ := st.ListOutages(ctx, ep.ID, 10); len(outs) != 2 || outs[0].EndedAt == nil {
		t.Fatalf("pausing must close the outage: %+v", outs)
	}
	if err := st.RecordEndpointCheck(ctx, "gone", EndpointCheck{At: now, Status: "down"}); err != nil {
		t.Fatalf("a deleted endpoint must be ignored: %v", err)
	}
}

func TestNodeMetricsCoverTheWholeRange(t *testing.T) {
	st, ctx := openTest(t), t.Context()
	raw, _, _ := st.CreateBootstrapToken(ctx, "n", "o")
	node, _, err := st.ConsumeBootstrapTokenAndEnroll(ctx, raw, "h", "n")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	tx, _ := st.db.Begin()
	for i := 0; i < 1440; i++ {
		cpu := 10.0
		if i == 700 {
			cpu = 99
		}
		if _, err := tx.Exec(`INSERT INTO node_metrics (node_id, time, cpu_pct, mem_used_bytes, mem_total_bytes, disk_used_pct, net_rx_bps, net_tx_bps, load_1m) VALUES (?, ?, ?, 1, 2, 3, 4, 5, 6)`,
			node.ID, now.Add(-time.Duration(i)*time.Minute), cpu); err != nil {
			t.Fatal(err)
		}
	}
	_ = tx.Commit()
	pts, err := st.GetNodeMetrics(ctx, node.ID, now.Add(-24*time.Hour), 300)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) < 250 || len(pts) > 301 {
		t.Fatalf("got %d points", len(pts))
	}
	if first, last := pts[0].Time, pts[len(pts)-1].Time; last.Sub(first) < 23*time.Hour || now.Sub(last) > time.Minute {
		t.Fatalf("range %s to %s", first, last)
	}
	peak := 0.0
	for _, p := range pts {
		peak = max(peak, p.CPUMaxPct)
	}
	if peak != 99 {
		t.Fatalf("the spike was averaged away: %v", peak)
	}
}

func TestResolvedErrorReopens(t *testing.T) {
	st, ctx := openTest(t), t.Context()
	p, _, err := st.CreateProject(ctx, CreateProjectInput{Name: "x"})
	if err != nil {
		t.Fatal(err)
	}
	send := func() {
		if err := st.RecordTelemetryIngest(ctx, p.ID, protocol.TelemetryIngestPayload{Errors: []protocol.SDKError{{Fingerprint: "f", Message: "m"}}}); err != nil {
			t.Fatal(err)
		}
	}
	send()
	g, _ := st.ListErrorGroups(ctx, p.ID)
	if err := st.ResolveErrorGroup(ctx, g[0].ID); err != nil {
		t.Fatal(err)
	}
	if g, _ := st.ListErrorGroups(ctx, p.ID); g[0].ResolvedAt == nil {
		t.Fatal("not resolved")
	}
	send()
	if g, _ := st.ListErrorGroups(ctx, p.ID); g[0].ResolvedAt != nil || g[0].Count != 2 {
		t.Fatalf("a new occurrence must reopen it: %+v", g[0])
	}
}
