package monitor

import (
	"context"
	"log/slog"
	"time"

	"github.com/reynboo/nodos/internal/store"
)

// StartRetentionWorker periodically prunes expired time-series metrics outside hot ingestion paths.
func StartRetentionWorker(ctx context.Context, st *store.Store, log *slog.Logger) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := st.PruneExpiredMetrics(ctx); err != nil {
				log.Warn("metric retention cleanup failed", "err", err)
			}
		}
	}
}
