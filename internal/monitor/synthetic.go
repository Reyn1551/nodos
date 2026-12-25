package monitor

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

const (
	syntheticTimeout     = 8 * time.Second
	syntheticConcurrency = 10
	slowLatencyMs        = 1500
)

// SyntheticChecker polls registered URLs with an SSRF-safe HTTP client.
type SyntheticChecker struct {
	st         *store.Store
	client     *http.Client
	log        *slog.Logger
	retryDelay time.Duration

	sem      chan struct{}
	mu       sync.Mutex
	inFlight map[string]bool
}

// NewSyntheticChecker builds a checker; Run starts it.
func NewSyntheticChecker(st *store.Store, log *slog.Logger) *SyntheticChecker {
	return &SyntheticChecker{
		st:         st,
		client:     security.NewSafeHTTPClient(syntheticTimeout, security.AllowPrivateTargets()),
		log:        log,
		retryDelay: 2 * time.Second,
		sem:        make(chan struct{}, syntheticConcurrency),
		inFlight:   map[string]bool{},
	}
}

// Run polls until ctx ends. Checks are due every interval_sec, looked at every 5 seconds.
func (c *SyntheticChecker) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		c.startDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *SyntheticChecker) startDue(ctx context.Context) {
	eps, err := c.st.ListAPIEndpoints(ctx)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, ep := range eps {
		if ep.Paused || (ep.LastCheckedAt != nil && now.Sub(*ep.LastCheckedAt) < time.Duration(ep.IntervalSec)*time.Second) {
			continue
		}
		c.mu.Lock()
		busy := c.inFlight[ep.ID]
		c.inFlight[ep.ID] = true
		c.mu.Unlock()
		if busy {
			continue
		}
		go func() {
			defer func() {
				c.mu.Lock()
				delete(c.inFlight, ep.ID)
				c.mu.Unlock()
			}()
			select {
			case c.sem <- struct{}{}:
				defer func() { <-c.sem }()
			case <-ctx.Done():
				return
			}
			if err := c.CheckOne(ctx, ep); err != nil && ctx.Err() == nil {
				c.log.Warn("could not store check result", "endpoint", ep.Name, "err", err)
			}
		}()
	}
}

// CheckOne checks one endpoint now and stores the result. A failure is tried once more after a short
// pause, so a single dropped packet does not count as downtime.
func (c *SyntheticChecker) CheckOne(ctx context.Context, ep store.APIEndpoint) error {
	res := c.request(ctx, ep)
	if res.Status == "down" {
		select {
		case <-time.After(c.retryDelay):
			res = c.request(ctx, ep)
		case <-ctx.Done():
		}
	}
	if ctx.Err() != nil {
		return ctx.Err() // the server is stopping: this is not an outage of the endpoint
	}
	res.At = time.Now().UTC()
	return c.st.RecordEndpointCheck(ctx, ep.ID, res)
}

func (c *SyntheticChecker) request(ctx context.Context, ep store.APIEndpoint) store.EndpointCheck {
	down := func(reason string) store.EndpointCheck {
		return store.EndpointCheck{Status: "down", Error: reason}
	}
	if _, err := security.ValidateHTTPURL(ep.URL, security.AllowPrivateTargets()); err != nil {
		return down(err.Error())
	}
	reqCtx, cancel := context.WithTimeout(ctx, syntheticTimeout)
	defer cancel()
	method := ep.Method
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(reqCtx, method, ep.URL, nil)
	if err != nil {
		return down(err.Error())
	}
	req.Header.Set("User-Agent", "Nodos-Synthetic-Monitor/1.0")

	start := time.Now()
	resp, err := c.client.Do(req)
	latencyMs := float64(time.Since(start).Microseconds()) / 1000.0
	if err != nil {
		res := down(describeRequestError(err))
		res.LatencyMs = latencyMs
		return res
	}
	defer resp.Body.Close()

	res := store.EndpointCheck{Status: "healthy", StatusCode: resp.StatusCode, LatencyMs: latencyMs}
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		t := resp.TLS.PeerCertificates[0].NotAfter.UTC()
		res.SSLExpiresAt = &t
	}
	switch {
	case ep.ExpectedStatus > 0 && resp.StatusCode != ep.ExpectedStatus:
		res.Status = "down"
		res.Error = fmt.Sprintf("returned HTTP %d, expected %d", resp.StatusCode, ep.ExpectedStatus)
	case ep.ExpectedStatus == 0 && resp.StatusCode >= 500:
		res.Status = "down"
		res.Error = fmt.Sprintf("returned HTTP %d", resp.StatusCode)
	case latencyMs > slowLatencyMs:
		res.Status = "degraded"
	}
	return res
}

// describeRequestError turns a Go network error into a short reason a person can act on.
func describeRequestError(err error) string {
	var dnsErr *net.DNSError
	var certErr x509.CertificateInvalidError
	var hostErr x509.HostnameError
	var caErr x509.UnknownAuthorityError
	var netErr net.Error
	var opErr *net.OpError
	switch {
	case errors.As(err, &dnsErr):
		return "domain name does not resolve (DNS)"
	case errors.As(err, &certErr) && certErr.Reason == x509.Expired:
		return "TLS certificate has expired"
	case errors.As(err, &hostErr):
		return "TLS certificate belongs to another domain"
	case errors.As(err, &caErr), errors.As(err, &certErr):
		return "TLS certificate is not trusted"
	case errors.As(err, &netErr) && netErr.Timeout():
		return fmt.Sprintf("no answer within %d seconds", int(syntheticTimeout.Seconds()))
	case errors.As(err, &opErr) && opErr.Op == "dial":
		return "connection refused or host unreachable"
	}
	return firstLine(err.Error(), 200)
}
