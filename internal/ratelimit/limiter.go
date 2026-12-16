package ratelimit

import (
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

type bucket struct {
	count     int
	resetAt   time.Time
	lastSeen  time.Time
}

// Limiter provides bounded-memory sliding/fixed-window rate limiting per key.
type Limiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	maxKeys int
	buckets map[string]*bucket
}

func New(limit int, window time.Duration) *Limiter {
	return &Limiter{
		limit:   limit,
		window:  window,
		maxKeys: 10000,
		buckets: make(map[string]*bucket),
	}
}

func (l *Limiter) Allow(key string) (allowed bool, retryAfterSec int) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) >= l.maxKeys {
		l.evictExpiredLocked(now)
		// If still full, clear oldest half to guarantee bounded memory
		if len(l.buckets) >= l.maxKeys {
			n := 0
			for k := range l.buckets {
				delete(l.buckets, k)
				n++
				if n >= l.maxKeys/2 {
					break
				}
			}
		}
	}

	b, ok := l.buckets[key]
	if !ok || now.After(b.resetAt) {
		l.buckets[key] = &bucket{
			count:    1,
			resetAt:  now.Add(l.window),
			lastSeen: now,
		}
		return true, 0
	}

	b.lastSeen = now
	if b.count >= l.limit {
		sec := int(b.resetAt.Sub(now).Seconds()) + 1
		if sec < 1 {
			sec = 1
		}
		return false, sec
	}
	b.count++
	return true, 0
}

func (l *Limiter) evictExpiredLocked(now time.Time) {
	for k, b := range l.buckets {
		if now.After(b.resetAt) {
			delete(l.buckets, k)
		}
	}
}

// Middleware enforces IP-based rate limits before expensive auth or ingestion handlers run.
func (l *Limiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := ExtractClientIP(r)
		allowed, retry := l.Allow(ip)
		if !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": "rate limit exceeded; retry later",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ExtractClientIP resolves the caller IP, trusting Cloudflare/proxy headers only when the TCP peer is loopback.
func ExtractClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || host == "" {
		host = r.RemoteAddr
	}
	if addr, perr := netip.ParseAddr(strings.TrimSpace(host)); perr == nil && addr.IsLoopback() {
		if cfIP := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cfIP != "" {
			if parsed, err := netip.ParseAddr(cfIP); err == nil {
				return parsed.Unmap().String()
			}
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if parsed, err := netip.ParseAddr(first); err == nil {
				return parsed.Unmap().String()
			}
		}
	}
	if host != "" {
		return host
	}
	return "unknown"
}
