package monitor

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

// StartSyntheticChecker polls registered API endpoints using an SSRF-safe HTTP client.
func StartSyntheticChecker(ctx context.Context, st *store.Store, log *slog.Logger) {
	client := security.NewSafeHTTPClient(8*time.Second, security.AllowPrivateTargets())
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	runCheck := func() {
		eps, err := st.ListAPIEndpoints(ctx)
		if err != nil {
			return
		}
		now := time.Now().UTC()
		for _, ep := range eps {
			if ep.LastCheckedAt != nil && now.Sub(*ep.LastCheckedAt) < time.Duration(ep.IntervalSec)*time.Second {
				continue
			}
			go checkOneEndpoint(ctx, client, st, ep)
		}
	}

	runCheck()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runCheck()
		}
	}
}

func checkOneEndpoint(ctx context.Context, client *http.Client, st *store.Store, ep store.APIEndpoint) {
	if _, err := security.ValidateHTTPURL(ep.URL, security.AllowPrivateTargets()); err != nil {
		_ = st.UpdateAPIEndpointCheck(ctx, ep.ID, "down", 0, 0, nil)
		return
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	method := ep.Method
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(reqCtx, method, ep.URL, nil)
	if err != nil {
		_ = st.UpdateAPIEndpointCheck(ctx, ep.ID, "down", 0, 0, nil)
		return
	}
	req.Header.Set("User-Agent", "Nodos-Synthetic-Monitor/1.0")

	start := time.Now()
	resp, err := client.Do(req)
	latencyMs := float64(time.Since(start).Microseconds()) / 1000.0
	if err != nil {
		_ = st.UpdateAPIEndpointCheck(ctx, ep.ID, "down", 0, latencyMs, nil)
		return
	}
	defer resp.Body.Close()

	var sslExp *time.Time
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		t := resp.TLS.PeerCertificates[0].NotAfter.UTC()
		sslExp = &t
	}

	status := "healthy"
	if ep.ExpectedStatus > 0 && resp.StatusCode != ep.ExpectedStatus {
		status = "down"
	} else if resp.StatusCode >= 500 {
		status = "down"
	} else if latencyMs > 1500 {
		status = "degraded"
	}
	_ = st.UpdateAPIEndpointCheck(ctx, ep.ID, status, resp.StatusCode, latencyMs, sslExp)
}
