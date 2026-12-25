package ratelimit

import (
	"net/http/httptest"
	"testing"
)

func TestExtractClientIP(t *testing.T) {
	cases := []struct {
		name, peer, trusted, xff, cf, want string
	}{
		{"direct visitor cannot set the header", "203.0.113.7:1", "", "1.2.3.4", "1.2.3.4", "203.0.113.7"},
		{"proxy on loopback", "127.0.0.1:1", "", "198.51.100.4", "", "198.51.100.4"},
		{"forged entry on the left is ignored", "127.0.0.1:1", "", "1.2.3.4, 198.51.100.4", "", "198.51.100.4"},
		{"forged Cloudflare header loses to the proxy's own", "127.0.0.1:1", "", "198.51.100.4", "1.2.3.4", "198.51.100.4"},
		{"Cloudflare header without X-Forwarded-For", "127.0.0.1:1", "", "", "198.51.100.4", "198.51.100.4"},
		{"Docker bridge is trusted when listed", "172.18.0.1:1", "172.16.0.0/12", "198.51.100.4", "", "198.51.100.4"},
		{"Docker bridge is not trusted by default", "172.18.0.1:1", "", "198.51.100.4", "", "172.18.0.1"},
		{"chain of trusted proxies", "127.0.0.1:1", "10.0.0.5", "198.51.100.4, 10.0.0.5", "", "198.51.100.4"},
		{"garbage stops the walk", "127.0.0.1:1", "", "junk", "", "127.0.0.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("NODOS_TRUSTED_PROXIES", c.trusted)
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.peer
			if c.xff != "" {
				r.Header.Set("X-Forwarded-For", c.xff)
			}
			if c.cf != "" {
				r.Header.Set("CF-Connecting-IP", c.cf)
			}
			if got := ExtractClientIP(r); got != c.want {
				t.Fatalf("want %s, got %s", c.want, got)
			}
		})
	}
}
