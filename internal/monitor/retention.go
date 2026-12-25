package monitor

import (
	"context"
	"log/slog"
	"time"

	"github.com/reynboo/nodos/internal/store"
)

// StartRetentionWorker periodically prunes aged rows outside hot ingestion paths. auditDays returns
// how long the audit log is kept.
func StartRetentionWorker(ctx context.Context, st *store.Store, auditDays func(context.Context) int, log *slog.Logger) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := st.PruneExpiredMetrics(ctx, auditDays(ctx)); err != nil {
				log.Warn("metric retention cleanup failed", "err", err)
			}
		}
	}
}
