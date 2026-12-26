// 本文件测试请求限流。
package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestRateLimiterWindowAndReset 验证 Rate Limiter Window And Reset。
func TestRateLimiterWindowAndReset(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	rl := NewRateLimiter(2, time.Minute)
	rl.now = func() time.Time { return now }

	okHandler := rl.Limit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "203.0.113.1:12345"
		rec := httptest.NewRecorder()
		okHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("req %d status = %d, want 200", i, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.1:12345"
	rec := httptest.NewRecorder()
	okHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("3rd req status = %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header")
	}

	now = now.Add(61 * time.Second)
	rec2 := httptest.NewRecorder()
	okHandler.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("after reset status = %d, want 200", rec2.Code)
	}
}

// TestDailyTokenGuard 验证 Daily Token Guard。
func TestDailyTokenGuard(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	g := NewDailyTokenGuard(100)
	g.now = func() time.Time { return now }
	if !g.Allow() {
		t.Fatal("should allow before usage")
	}
	g.Record(100)
	if g.Allow() {
		t.Fatal("should block once daily budget reached")
	}
	now = now.Add(24 * time.Hour)
	if !g.Allow() {
		t.Fatal("should reset next UTC day")
	}
}
