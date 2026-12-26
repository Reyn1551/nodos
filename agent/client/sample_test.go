package client

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
)

func newSampleRunner() *Runner {
	r := NewRunner(AgentConfig{}, "", "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	// Only the slow checks are under test: mark the quick ones as fresh.
	now := time.Now().Add(time.Hour)
	r.lastDockerAt, r.lastProcAt, r.lastSystemdAt, r.lastCronAt = now, now, now, now
	return r
}

func waitFor(t *testing.T, r *Runner, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		r.cacheMu.Lock()
		done := ok()
		r.cacheMu.Unlock()
		if done {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSlowChecksDoNotHoldBackMetrics(t *testing.T) {
	r := newSampleRunner()
	release := make(chan struct{})
	r.sampleUpdates = func(context.Context) *protocol.UpdateStatus {
		<-release
		return &protocol.UpdateStatus{PendingTotal: 7}
	}
	updatesDone := false
	r.sampleSecurity = func(context.Context) *protocol.HostSecurity {
		r.cacheMu.Lock()
		updatesDone = r.readyUpdates != nil
		r.cacheMu.Unlock()
		return &protocol.HostSecurity{}
	}

	got := make(chan protocol.MetricsBatchPayload, 1)
	go func() { got <- r.sampleMetricsPayload(context.Background()) }()
	select {
	case p := <-got:
		if p.Updates != nil || p.Security != nil {
			t.Fatal("first batch must not contain unfinished checks")
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("metrics batch waited for the package manager")
	}

	close(release)
	waitFor(t, r, "both snapshots", func() bool { return r.readyUpdates != nil && r.readySecurity != nil })
	if !updatesDone {
		t.Fatal("security check started before the update check finished")
	}
	p := r.sampleMetricsPayload(context.Background())
	if p.Updates == nil || p.Updates.PendingTotal != 7 || p.Security == nil {
		t.Fatalf("finished checks missing from the next batch: %+v", p)
	}
	if p = r.sampleMetricsPayload(context.Background()); p.Updates != nil || p.Security != nil {
		t.Fatal("a snapshot must be sent once")
	}
}

func TestSlowChecksRunAgainAfterReconnect(t *testing.T) {
	r := newSampleRunner()
	r.sampleUpdates = func(ctx context.Context) *protocol.UpdateStatus {
		<-ctx.Done()
		return &protocol.UpdateStatus{Error: "killed"}
	}
	r.sampleSecurity = func(context.Context) *protocol.HostSecurity { return &protocol.HostSecurity{} }
	ctx, cancel := context.WithCancel(context.Background())
	r.sampleMetricsPayload(ctx)
	cancel()
	waitFor(t, r, "the claimed slots to be released", func() bool {
		return r.lastUpdatesAt.IsZero() && r.lastSecurityAt.IsZero()
	})
	if r.readyUpdates != nil || r.readySecurity != nil {
		t.Fatal("a check cut short must not be reported")
	}
}
