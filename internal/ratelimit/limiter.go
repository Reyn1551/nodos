package ratelimit

import (
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type bucket struct {
	count    int
	resetAt  time.Time
	lastSeen time.Time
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

// ExtractClientIP resolves the caller IP. Proxy headers count only when the TCP peer is loopback or
// listed in NODOS_TRUSTED_PROXIES. X-Forwarded-For is read from the right, because every proxy appends
// the address it saw: the first untrusted entry from the right is the client, while anything further
// left was sent by the client itself and can be made up. CF-Connecting-IP is only a fallback for the
// same reason, since a proxy other than Cloudflare passes it through unchecked.
func ExtractClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || host == "" {
		host = r.RemoteAddr
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "unknown"
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	trusted := trustedProxies(os.Getenv("NODOS_TRUSTED_PROXIES"))
	if !isTrustedProxy(peer, trusted) {
		return peer.Unmap().String()
	}

	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	client := ""
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		client = addr.Unmap().String()
		if !isTrustedProxy(addr, trusted) {
			break
		}
	}
	if client != "" {
		return client
	}
	if cf, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); err == nil {
		return cf.Unmap().String()
	}
	return peer.Unmap().String()
}

func isTrustedProxy(addr netip.Addr, trusted []netip.Prefix) bool {
	addr = addr.Unmap()
	if addr.IsLoopback() {
		return true
	}
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// trustedProxies parses a comma-separated list of addresses and CIDR ranges, ignoring invalid entries.
func trustedProxies(raw string) []netip.Prefix {
	var out []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if p, err := netip.ParsePrefix(item); err == nil {
			out = append(out, p.Masked())
		} else if a, err := netip.ParseAddr(item); err == nil {
			a = a.Unmap()
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return out
}
