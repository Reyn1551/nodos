package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLimiterAllowAndWindowReset(t *testing.T) {
	lim := New(3, 30*time.Millisecond)

	for i := 0; i < 3; i++ {
		allowed, retry := lim.Allow("10.1.2.3")
		if !allowed || retry != 0 {
			t.Fatalf("request %d unexpectedly blocked: allowed=%v retry=%d", i+1, allowed, retry)
		}
	}

	allowed, retry := lim.Allow("10.1.2.3")
	if allowed || retry < 1 {
		t.Fatalf("expected 4th request to be blocked with retry>=1, got allowed=%v retry=%d", allowed, retry)
	}

	time.Sleep(40 * time.Millisecond)
	allowed, _ = lim.Allow("10.1.2.3")
	if !allowed {
		t.Fatal("expected request after window reset to succeed")
	}
}

func TestLimiterMiddleware(t *testing.T) {
	lim := New(2, time.Minute)
	h := lim.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "192.0.2.10:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 on request %d, got %d", i+1, rec.Code)
		}
	}

	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req3.RemoteAddr = "192.0.2.10:5678"
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 3rd request, got %d", rec3.Code)
	}
	if rec3.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header on 429 response")
	}

	// Independent client IP remains allowed.
	otherReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	otherReq.RemoteAddr = "192.0.2.11:9999"
	otherRec := httptest.NewRecorder()
	h.ServeHTTP(otherRec, otherReq)
	if otherRec.Code != http.StatusOK {
		t.Fatalf("expected separate client IP to get 200, got %d", otherRec.Code)
	}
}

func TestLimiterBoundedMemory(t *testing.T) {
	lim := New(5, time.Minute)
	total := lim.maxKeys + 250
	for i := 0; i < total; i++ {
		lim.Allow("ip-" + string(rune('a'+i%26)) + "-" + time.Duration(i).String())
	}
	lim.mu.Lock()
	count := len(lim.buckets)
	lim.mu.Unlock()
	if count > lim.maxKeys {
		t.Fatalf("expected buckets length <= %d, got %d", lim.maxKeys, count)
	}
}
