package monitor

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reynboo/nodos/internal/crypto"
	"github.com/reynboo/nodos/internal/store"
)

type nopHub struct{}

func (nopHub) IsNodeConnected(string) bool { return false }
func (nopHub) BroadcastLive(string, any)   {}

// captureNotifier delivers synchronously into a slice so tests can assert on what was sent.
type captured struct {
	mu   sync.Mutex
	msgs []Message
}

func (c *captured) titles() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []string{}
	for _, m := range c.msgs {
		out = append(out, m.Title)
	}
	return out
}

func newCapturingNotifier(t *testing.T, ctx context.Context) (*Notifier, *captured) {
	t.Helper()
	c := &captured{}
	n := NewNotifier(discardLog(), func(context.Context) (Channel, bool) {
		return Channel{Type: "webhook", Target: "https://hooks.example.com/x"}, true
	})
	n.Send = func(_ context.Context, _ Channel, msg Message) error {
		c.mu.Lock()
		c.msgs = append(c.msgs, msg)
		c.mu.Unlock()
		return nil
	}
	go n.Run(ctx)
	return n, c
}

func waitTitles(c *captured, n int) []string {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := c.titles(); len(got) >= n {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	return c.titles()
}

func TestEvaluatorBackupFailedOpensNotifiesAndResolves(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	st, err := store.Open(dir + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	vault, err := crypto.LoadOrCreateVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := st.CreateDatabase(ctx, vault, store.DatabaseRecord{Name: "orders", Engine: "postgres", DBName: "orders", Host: "127.0.0.1", Port: 5432}, "")
	if err != nil {
		t.Fatal(err)
	}
	rule, err := st.CreateAlertRule(ctx, store.AlertRule{Name: "backup failed", MetricType: "backup_failed", Enabled: true, CooldownSec: 3600})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateDBBackup(ctx, store.DBBackup{DatabaseID: db.ID, Status: "failed", ErrorMsg: "pg_dump: connection refused", TriggerSource: "scheduled", StorageTarget: "agent-local"}); err != nil {
		t.Fatal(err)
	}

	n, got := newCapturingNotifier(t, ctx)
	ev := NewEvaluator(st, nopHub{}, n, nil, discardLog())
	ev.EvaluateOnce(ctx)
	ev.EvaluateOnce(ctx) // same failure again: no second notification inside the cooldown

	open := openIncidentsForRule(t, st, rule.ID)
	if len(open) != 1 || !strings.Contains(open[0].Title, "orders") {
		t.Fatalf("expected one open incident for orders, got %+v", open)
	}
	titles := waitTitles(got, 1)
	time.Sleep(50 * time.Millisecond)
	if titles = got.titles(); countPrefix(titles, "Backup of orders failed") != 1 {
		t.Fatalf("expected exactly one failure notification, got %v", titles)
	}

	// A good backup resolves the incident and sends one "Resolved" message.
	time.Sleep(5 * time.Millisecond) // created_at must sort after the failed attempt
	if _, err := st.CreateDBBackup(ctx, store.DBBackup{DatabaseID: db.ID, Status: "completed", Verified: true, FilePath: "/var/backups/nodos/o.sql.gz", TriggerSource: "manual", StorageTarget: "agent-local"}); err != nil {
		t.Fatal(err)
	}
	ev.EvaluateOnce(ctx)
	if open := openIncidentsForRule(t, st, rule.ID); len(open) != 0 {
		t.Fatalf("incident should be resolved, still open: %+v", open)
	}
	titles = waitTitles(got, 2)
	if countPrefix(titles, "Resolved: Backup of orders failed") != 1 {
		t.Fatalf("expected a resolved notification, got %v", titles)
	}

	// Deleting the database closes anything still open for it.
	if _, err := st.CreateDBBackup(ctx, store.DBBackup{DatabaseID: db.ID, Status: "failed", ErrorMsg: "again", StorageTarget: "agent-local"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	ev.EvaluateOnce(ctx)
	if len(openIncidentsForRule(t, st, rule.ID)) != 1 {
		t.Fatal("expected the new failure to open an incident")
	}
	if err := st.DeleteDatabase(ctx, db.ID); err != nil {
		t.Fatal(err)
	}
	ev.EvaluateOnce(ctx)
	if open := openIncidentsForRule(t, st, rule.ID); len(open) != 0 {
		t.Fatalf("incident of a deleted database should be closed, got %+v", open)
	}
}

func openIncidentsForRule(t *testing.T, st *store.Store, ruleID string) []store.Incident {
	t.Helper()
	all, err := st.ListIncidents(context.Background(), "all")
	if err != nil {
		t.Fatal(err)
	}
	out := []store.Incident{}
	for _, inc := range all {
		if inc.RuleID == ruleID && inc.Status != "resolved" {
			out = append(out, inc)
		}
	}
	return out
}

func countPrefix(list []string, prefix string) int {
	n := 0
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}
