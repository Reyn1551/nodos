package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
)

func TestSaveMetricsBatchPartialUpdateAndPrune(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "nodos_test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	rawToken, _, err := st.CreateBootstrapToken(ctx, "test-node", "tester")
	if err != nil {
		t.Fatalf("create bootstrap token: %v", err)
	}
	node, _, err := st.ConsumeBootstrapTokenAndEnroll(ctx, rawToken, "test-host", "test-node")
	if err != nil {
		t.Fatalf("enroll node: %v", err)
	}

	now := time.Now().UTC()
	fullPayload := protocol.MetricsBatchPayload{
		Host: protocol.HostMetrics{
			Time:          now.Add(-8 * 24 * time.Hour),
			CPUPct:        12.5,
			MemUsedBytes:  512 << 20,
			MemTotalBytes: 2048 << 20,
		},
		Processes: []protocol.ProcessInfo{
			{PID: 101, Name: "nodos-agent", MemMB: 9.5},
		},
		Containers: []protocol.ContainerInfo{
			{ID: "abc123def456", Name: "/api", Image: "nginx:alpine", State: "running"},
		},
		Systemd: []protocol.SystemdUnit{
			{Name: "nodos-agent.service", ActiveState: "active", SubState: "running"},
		},
		CronJobs: []protocol.CronJob{
			{User: "root", Schedule: "@daily", Command: "/usr/local/bin/backup", Source: "/var/spool/cron/crontabs/root"},
		},
	}
	if err := st.SaveMetricsBatch(ctx, node.ID, fullPayload); err != nil {
		t.Fatalf("save full batch: %v", err)
	}

	// Simulate wire JSON round-trip where slow collectors are omitted (nil).
	wire, err := json.Marshal(protocol.MetricsBatchPayload{
		Host: protocol.HostMetrics{
			Time:          now,
			CPUPct:        33.0,
			MemUsedBytes:  640 << 20,
			MemTotalBytes: 2048 << 20,
		},
	})
	if err != nil {
		t.Fatalf("marshal partial batch: %v", err)
	}
	var partial protocol.MetricsBatchPayload
	if err := json.Unmarshal(wire, &partial); err != nil {
		t.Fatalf("unmarshal partial batch: %v", err)
	}
	if err := st.SaveMetricsBatch(ctx, node.ID, partial); err != nil {
		t.Fatalf("save partial batch: %v", err)
	}

	gotNode, err := st.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatalf("get node: %v", err)
	}
	if gotNode.LatestMetrics == nil || gotNode.LatestMetrics.CPUPct != 33.0 {
		t.Fatalf("expected updated latest CPU 33.0, got %+v", gotNode.LatestMetrics)
	}
	if len(gotNode.Processes) != 1 || len(gotNode.SystemdUnits) != 1 || len(gotNode.CronJobs) != 1 {
		t.Fatalf("expected slow telemetry preserved: procs=%d systemd=%d cron=%d", len(gotNode.Processes), len(gotNode.SystemdUnits), len(gotNode.CronJobs))
	}
	ctrs, err := st.ListContainers(ctx, node.ID)
	if err != nil {
		t.Fatalf("list containers: %v", err)
	}
	if len(ctrs) != 1 || ctrs[0].Name != "api" {
		t.Fatalf("expected container preserved during partial update, got %+v", ctrs)
	}

	// Empty non-nil Containers slice must clear existing container rows while preserving systemd/cron/processes.
	wireClear, err := json.Marshal(protocol.MetricsBatchPayload{
		Host:       partial.Host,
		Containers: []protocol.ContainerInfo{},
	})
	if err != nil {
		t.Fatalf("marshal clear batch: %v", err)
	}
	var clearBatch protocol.MetricsBatchPayload
	if err := json.Unmarshal(wireClear, &clearBatch); err != nil {
		t.Fatalf("unmarshal clear batch: %v", err)
	}
	if clearBatch.Containers == nil {
		t.Fatalf("expected empty non-nil Containers slice after JSON round-trip")
	}
	if err := st.SaveMetricsBatch(ctx, node.ID, clearBatch); err != nil {
		t.Fatalf("save clear batch: %v", err)
	}
	ctrsAfterClear, err := st.ListContainers(ctx, node.ID)
	if err != nil {
		t.Fatalf("list containers after clear: %v", err)
	}
	if len(ctrsAfterClear) != 0 {
		t.Fatalf("expected 0 containers after empty slice update, got %d", len(ctrsAfterClear))
	}

	if err := st.PruneExpiredMetrics(ctx, 0); err != nil {
		t.Fatalf("prune expired metrics: %v", err)
	}
	var rows int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM node_metrics WHERE node_id = ?`, node.ID).Scan(&rows); err != nil {
		t.Fatalf("count node metrics: %v", err)
	}
	if rows != 2 {
		t.Fatalf("expected 2 recent metric rows remaining after pruning 8d-old row, got %d", rows)
	}
}
