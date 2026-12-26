// 本文件属于 middleware 包，提供内存固定窗口限流器、客户端 IP 提取及每日 Token 熔断保护。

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

// fixedWindowEntry 记录单个限流键在当前固定时间窗口内的计数与过期时间。
type fixedWindowEntry struct {
	// count 为当前窗口内已放行的请求次数。
	count int
	// resetAt 为当前窗口的过期重置时间点。
	resetAt time.Time
}

// RateLimiter 提供基于内存固定窗口的轻量按 Key（通常为客户端 IP）限流器。
type RateLimiter struct {
	// mu 保护 entries 映射的并发读写安全。
	mu sync.Mutex
	// limit 为单个时间窗口内允许的最大请求次数。
	limit int
	// window 为固定时间窗口长度。
	window time.Duration
	// entries 保存各限流键对应的窗口计数状态。
	entries map[string]fixedWindowEntry
	// now 返回当前时间，默认使用 time.Now，便于测试注入时钟。
	now func() time.Time
}

// NewRateLimiter 创建限流器。
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	// 限流阈值非正时回退到默认值 60 次。
	if limit <= 0 {
		limit = 60
	}
	// 时间窗口非正时回退到默认值 1 分钟。
	if window <= 0 {
		window = time.Minute
	}
	// 初始化并返回限流器实例。
	return &RateLimiter{
		limit:   limit,
		window:  window,
		entries: map[string]fixedWindowEntry{},
		now:     time.Now,
	}
}

// Allow 判断指定 key 是否在额度内；若超限返回 allowed=false 与建议重试秒数（最小为 1）。
func (l *RateLimiter) Allow(key string) (allowed bool, retryAfterSec int) {
	// 获取当前时间戳。
	now := l.now()
	// 加锁保护内存计数表并在函数退出时解锁。
	l.mu.Lock()
	defer l.mu.Unlock()

	// 条目数超过 4096 时惰性清理所有已过期窗口，防止内存无限增长。
	if len(l.entries) > 4096 {
		// 遍历当前所有键的窗口记录。
		for k, e := range l.entries {
			// 若窗口已到期（resetAt 不晚于当前时间），则删除该条目。
			if !e.resetAt.After(now) {
				delete(l.entries, k)
			}
		}
	}

	// 读取指定 key 的当前窗口记录。
	entry, ok := l.entries[key]
	// 记录不存在或旧窗口已过期时，开启新窗口并计为第 1 次请求。
	if !ok || !entry.resetAt.After(now) {
		l.entries[key] = fixedWindowEntry{count: 1, resetAt: now.Add(l.window)}
		return true, 0
	}
	// 当前窗口请求次数已达上限时拒绝请求并计算建议等待秒数。
	if entry.count >= l.limit {
		// 计算距离窗口重置的剩余整秒数。
		sec := int(entry.resetAt.Sub(now).Seconds())
		// 剩余不足 1 秒时向上取整为 1 秒，避免返回 0。
		if sec < 1 {
			sec = 1
		}
		// 返回拒绝标志和 Retry-After 建议秒数。
		return false, sec
	}
	// 额度未满，累加计数并写回映射后放行。
	entry.count++
	l.entries[key] = entry
	return true, 0
}

// Limit 返回基于客户端 IP 的 HTTP 限流中间件。
func (l *RateLimiter) Limit(next http.Handler) http.Handler {
	// 返回包装后的 HTTP 处理器。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 限流器为 nil 时不启用限流，直接放行请求。
		if l == nil {
			next.ServeHTTP(w, r)
			return
		}
		// 提取请求客户端 IP 作为限流键。
		ip := ClientIP(r)
		// 检查该 IP 当前窗口是否允许通过。
		allowed, retry := l.Allow(ip)
		// 触发限流时记录告警日志并返回 429 响应。
		if !allowed {
			// 记录超限 IP、请求方法、路径、建议等待秒数与请求 ID。
			slog.Warn("rate limit exceeded",
				"ip", ip,
				"method", r.Method,
				"path", r.URL.Path,
				"retry_after_sec", retry,
				"request_id", httpx.RequestIDFrom(r),
			)
			// 设置 HTTP Retry-After 响应头告知客户端重试间隔（秒）。
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			// 返回 429 请求过于频繁错误并终止请求链。
			httpx.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "请求过于频繁，请稍后重试")
			return
		}
		// 未超限时继续执行下游处理器。
		next.ServeHTTP(w, r)
	})
}

// ClientIP 提取请求远端 IP（配合 chi RealIP 使用）。
func ClientIP(r *http.Request) string {
	// 尝试将 host:port 形式的 RemoteAddr 拆分为主机 IP 与端口。
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	// 拆分成功且主机部分非空时返回 IP。
	if err == nil && host != "" {
		return host
	}
	// 无法拆分（如无端口）但 RemoteAddr 非空时原样返回。
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	// RemoteAddr 为空时返回兜底标识 "unknown"。
	return "unknown"
}

// DailyTokenGuard 用于公开匿名 AI 问答场景的每日全局 Token 熔断保护。
type DailyTokenGuard struct {
	// mu 保护 usedDay 与 dayKey 的并发读写安全。
	mu sync.Mutex
	// maxDay 为每日（UTC 日期）允许消耗的最大 Token 数；<= 0 表示不限制。
	maxDay int64
	// usedDay 为当日已累计消耗的 Token 数。
	usedDay int64
	// dayKey 为当前统计口径对应的 UTC 日期字符串（格式 "2006-01-02"）。
	dayKey string
	// now 返回当前时间，默认使用 time.Now，便于测试注入时钟。
	now func() time.Time
}

// NewDailyTokenGuard 创建每日 Token 熔断器。
func NewDailyTokenGuard(maxTokensPerDay int64) *DailyTokenGuard {
	// 初始化并返回每日 Token 熔断器实例。
	return &DailyTokenGuard{
		maxDay: maxTokensPerDay,
		now:    time.Now,
	}
}

// Allow 判断当前日额度是否仍可用。
func (g *DailyTokenGuard) Allow() bool {
	// 熔断器为空或未配置正数上限时视为不限额，直接放行。
	if g == nil || g.maxDay <= 0 {
		return true
	}
	// 按 UTC 日期生成当天日期键。
	today := g.now().UTC().Format("2006-01-02")
	// 加锁读取并按需跨天重置统计计数。
	g.mu.Lock()
	defer g.mu.Unlock()
	// 跨天时更新日期键并将当日已用量清零。
	if g.dayKey != today {
		g.dayKey = today
		g.usedDay = 0
	}
	// 当日已用 Token 小于上限时允许继续调用。
	return g.usedDay < g.maxDay
}

// Record 累加当天已消耗 Token。
func (g *DailyTokenGuard) Record(tokens int64) {
	// 熔断器为空或 Token 数非正时忽略本次记录。
	if g == nil || tokens <= 0 {
		return
	}
	// 按 UTC 日期生成当天日期键。
	today := g.now().UTC().Format("2006-01-02")
	// 加锁更新当日累计消耗并在函数退出时解锁。
	g.mu.Lock()
	defer g.mu.Unlock()
	// 跨天时切换日期键并重置已用量。
	if g.dayKey != today {
		g.dayKey = today
		g.usedDay = 0
	}
	// 累加本次消耗的 Token 数。
	g.usedDay += tokens
}
