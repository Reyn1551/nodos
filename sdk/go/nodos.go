package nodos

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

// Config configures the Nodos Go telemetry middleware.
type Config struct {
	Endpoint    string
	IngestKey   string
	ProjectID   string
	Environment string
	CommitSHA   string
	FlushEvery  time.Duration
}

type Client struct {
	cfg        Config
	httpClient *http.Client
	startTime  time.Time

	mu     sync.Mutex
	routes map[string]*routeBucket
	errors map[string]*errorBucket
}

type routeBucket struct {
	Method    string
	Route     string
	Count     int64
	Status2xx int64
	Status4xx int64
	Status5xx int64
	Durations []float64
}

type errorBucket struct {
	Fingerprint string
	Message     string
	Route       string
	Method      string
	Count       int64
	Stacktrace  string
}

func New(cfg Config) *Client {
	if cfg.Endpoint == "" {
		cfg.Endpoint = os.Getenv("NODOS_ENDPOINT")
	}
	if cfg.IngestKey == "" {
		cfg.IngestKey = os.Getenv("NODOS_INGEST_KEY")
	}
	if cfg.Environment == "" {
		cfg.Environment = "production"
	}
	if cfg.FlushEvery <= 0 {
		cfg.FlushEvery = 5 * time.Second
	}
	c := &Client{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		startTime:  time.Now(),
		routes:     make(map[string]*routeBucket),
		errors:     make(map[string]*errorBucket),
	}
	if cfg.Endpoint != "" && cfg.IngestKey != "" {
		go c.flushLoop()
	}
	return c
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

// Middleware wraps an http.Handler to record latency percentiles, status codes, and panics.
func (c *Client) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		defer func() {
			if recPanic := recover(); recPanic != nil {
				rec.status = http.StatusInternalServerError
				c.RecordError(r.Method, r.URL.Path, fmt.Sprintf("panic: %v", recPanic), string(debug.Stack()))
				http.Error(rec, "internal server error", http.StatusInternalServerError)
			}
			durMs := float64(time.Since(start).Microseconds()) / 1000.0
			c.recordRoute(r.Method, r.URL.Path, rec.status, durMs)
		}()

		next.ServeHTTP(rec, r)
	})
}

func (c *Client) RecordError(method, route, msg, stack string) {
	sum := sha256.Sum256([]byte(method + "|" + route + "|" + msg))
	fp := "err_" + hex.EncodeToString(sum[:8])
	c.mu.Lock()
	defer c.mu.Unlock()
	eb, ok := c.errors[fp]
	if !ok {
		eb = &errorBucket{
			Fingerprint: fp,
			Message:     msg,
			Route:       route,
			Method:      method,
			Stacktrace:  stack,
		}
		c.errors[fp] = eb
	}
	eb.Count++
}

func (c *Client) recordRoute(method, route string, status int, durMs float64) {
	key := method + " " + route
	c.mu.Lock()
	defer c.mu.Unlock()
	rb, ok := c.routes[key]
	if !ok {
		rb = &routeBucket{Method: method, Route: route}
		c.routes[key] = rb
	}
	rb.Count++
	switch {
	case status >= 500:
		rb.Status5xx++
	case status >= 400:
		rb.Status4xx++
	default:
		rb.Status2xx++
	}
	if len(rb.Durations) < 2000 {
		rb.Durations = append(rb.Durations, durMs)
	}
}

func (c *Client) flushLoop() {
	t := time.NewTicker(c.cfg.FlushEvery)
	defer t.Stop()
	for range t.C {
		c.Flush(context.Background())
	}
}

func (c *Client) Flush(ctx context.Context) {
	c.mu.Lock()
	routes := c.routes
	errs := c.errors
	c.routes = make(map[string]*routeBucket)
	c.errors = make(map[string]*errorBucket)
	c.mu.Unlock()

	var routeStats []map[string]any
	for _, rb := range routes {
		sort.Float64s(rb.Durations)
		routeStats = append(routeStats, map[string]any{
			"method":     rb.Method,
			"route":      rb.Route,
			"count":      rb.Count,
			"status_2xx": rb.Status2xx,
			"status_4xx": rb.Status4xx,
			"status_5xx": rb.Status5xx,
			"p50_ms":     percentile(rb.Durations, 0.50),
			"p95_ms":     percentile(rb.Durations, 0.95),
			"p99_ms":     percentile(rb.Durations, 0.99),
		})
	}

	var errList []map[string]any
	for _, eb := range errs {
		errList = append(errList, map[string]any{
			"fingerprint": eb.Fingerprint,
			"message":     eb.Message,
			"route":       eb.Route,
			"method":      eb.Method,
			"count":       eb.Count,
			"stacktrace":  eb.Stacktrace,
		})
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	payload := map[string]any{
		"project_id":  c.cfg.ProjectID,
		"environment": c.cfg.Environment,
		"commit_sha":  c.cfg.CommitSHA,
		"sent_at":     time.Now().UTC(),
		"heartbeat": map[string]any{
			"pid":           os.Getpid(),
			"uptime_sec":    int64(time.Since(c.startTime).Seconds()),
			"memory_rss_mb": float64(ms.Alloc) / (1024 * 1024),
		},
		"route_stats": routeStats,
		"errors":      errList,
	}

	body, _ := json.Marshal(payload)
	url := strings.TrimRight(c.cfg.Endpoint, "/") + "/api/v1/ingest/telemetry"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Nodos-Key", c.cfg.IngestKey)
	resp, err := c.httpClient.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	return sorted[idx]
}
