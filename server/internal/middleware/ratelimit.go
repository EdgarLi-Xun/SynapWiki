package middleware

import (
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/synapwiki/synapwiki/server/internal/httpx"
)

type fixedWindowEntry struct {
	count   int
	resetAt time.Time
}

// RateLimiter 提供基于内存固定窗口的轻量按 Key（通常为客户端 IP）限流器。
type RateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	entries map[string]fixedWindowEntry
	now     func() time.Time
}

// NewRateLimiter 创建限流器。
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	if limit <= 0 {
		limit = 60
	}
	if window <= 0 {
		window = time.Minute
	}
	return &RateLimiter{
		limit:   limit,
		window:  window,
		entries: map[string]fixedWindowEntry{},
		now:     time.Now,
	}
}

// Allow 判断指定 key 是否在额度内；若超限返回 remaining=0 与建议重试秒数。
func (l *RateLimiter) Allow(key string) (allowed bool, retryAfterSec int) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.entries) > 4096 {
		for k, e := range l.entries {
			if !e.resetAt.After(now) {
				delete(l.entries, k)
			}
		}
	}

	entry, ok := l.entries[key]
	if !ok || !entry.resetAt.After(now) {
		l.entries[key] = fixedWindowEntry{count: 1, resetAt: now.Add(l.window)}
		return true, 0
	}
	if entry.count >= l.limit {
		sec := int(entry.resetAt.Sub(now).Seconds())
		if sec < 1 {
			sec = 1
		}
		return false, sec
	}
	entry.count++
	l.entries[key] = entry
	return true, 0
}

// Limit 返回基于客户端 IP 的 HTTP 限流中间件。
func (l *RateLimiter) Limit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if l == nil {
			next.ServeHTTP(w, r)
			return
		}
		ip := ClientIP(r)
		allowed, retry := l.Allow(ip)
		if !allowed {
			slog.Warn("rate limit exceeded",
				"ip", ip,
				"method", r.Method,
				"path", r.URL.Path,
				"retry_after_sec", retry,
				"request_id", httpx.RequestIDFrom(r),
			)
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			httpx.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "请求过于频繁，请稍后重试")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ClientIP 提取请求远端 IP（配合 chi RealIP 使用）。
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	return "unknown"
}

// DailyTokenGuard 用于公开匿名 AI 问答场景的每日全局 Token 熔断保护。
type DailyTokenGuard struct {
	mu      sync.Mutex
	maxDay  int64
	usedDay int64
	dayKey  string
	now     func() time.Time
}

// NewDailyTokenGuard 创建每日 Token 熔断器。
func NewDailyTokenGuard(maxTokensPerDay int64) *DailyTokenGuard {
	return &DailyTokenGuard{
		maxDay: maxTokensPerDay,
		now:    time.Now,
	}
}

// Allow 判断当前日额度是否仍可用。
func (g *DailyTokenGuard) Allow() bool {
	if g == nil || g.maxDay <= 0 {
		return true
	}
	today := g.now().UTC().Format("2006-01-02")
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.dayKey != today {
		g.dayKey = today
		g.usedDay = 0
	}
	return g.usedDay < g.maxDay
}

// Record 累加当天已消耗 Token。
func (g *DailyTokenGuard) Record(tokens int64) {
	if g == nil || tokens <= 0 {
		return
	}
	today := g.now().UTC().Format("2006-01-02")
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.dayKey != today {
		g.dayKey = today
		g.usedDay = 0
	}
	g.usedDay += tokens
}
