package monitor

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/store"
)

type onlineHub struct{ nopHub }

func (onlineHub) IsNodeConnected(string) bool { return true }

// cpuHarness runs the evaluator on one server with a clock the test controls. It uses the built-in rule: above 90%
// for 60 seconds, reminder after 5 minutes.
func cpuHarness(t *testing.T) (step func(cpu float64, d time.Duration), incidents func() []store.Incident, got *captured) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	raw, _, _ := st.CreateBootstrapToken(ctx, "web-1", "owner")
	node, _, err := st.ConsumeBootstrapTokenAndEnroll(ctx, raw, "h", "web-1")
	if err != nil {
		t.Fatal(err)
	}
	n, got := newCapturingNotifier(t, ctx)
	ev := NewEvaluator(st, onlineHub{}, n, nil, discardLog())
	now := time.Now().UTC()
	ev.now = func() time.Time { return now }
	step = func(cpu float64, d time.Duration) {
		t.Helper()
		if err := st.SaveMetricsBatch(ctx, node.ID, protocol.MetricsBatchPayload{Host: protocol.HostMetrics{Time: now, CPUPct: cpu}}); err != nil {
			t.Fatal(err)
		}
		for end := now.Add(d); now.Before(end); now = now.Add(15 * time.Second) {
			ev.EvaluateOnce(ctx)
		}
	}
	incidents = func() []store.Incident { i, _ := st.ListIncidents(ctx, "all"); return i }
	return step, incidents, got
}

func TestValueAroundTheLimitIsOneIncident(t *testing.T) {
	step, incidents, _ := cpuHarness(t)
	for range 10 {
		step(95, 2*time.Minute)
		step(85, 30*time.Second) // a short dip is not a recovery
	}
	if n := len(incidents()); n != 1 {
		t.Fatalf("%d incidents for one busy period", n)
	}
	step(20, 2*time.Minute)
	if i := incidents(); i[0].Status != "resolved" {
		t.Fatalf("a real recovery must close it: %+v", i[0])
	}
}

func TestRemindersSlowDown(t *testing.T) {
	step, _, got := cpuHarness(t)
	step(99, 24*time.Hour)
	// The first message, then after 5, 15, 35, 75, 155, 315, 635 and 1275 minutes. Every 5 minutes would be 288.
	waitTitles(got, 9)
	time.Sleep(50 * time.Millisecond)
	titles := got.titles()
	if len(titles) != 9 {
		t.Fatalf("%d messages: %v", len(titles), titles)
	}
	if !strings.HasPrefix(titles[0], "High CPU") || !strings.HasPrefix(titles[1], "Still open after 5 minutes: High CPU") {
		t.Fatalf("%v", titles[:2])
	}
}

func TestReminderGap(t *testing.T) {
	for _, c := range []struct {
		cooldown, sent int
		want           time.Duration
	}{{300, 0, 5 * time.Minute}, {300, 1, 10 * time.Minute}, {300, 50, maxReminderGap}, {0, 0, 5 * time.Minute}, {604800, 3, 7 * 24 * time.Hour}} {
		if got := reminderGap(c.cooldown, c.sent); got != c.want {
			t.Errorf("cooldown %d after %d: %s, want %s", c.cooldown, c.sent, got, c.want)
		}
	}
}
