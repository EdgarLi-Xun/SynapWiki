// Package middleware 提供 SynapWiki HTTP 服务的鉴权、请求 ID、运行时就绪检查、限流、安全响应头与 CSRF 防护等中间件。
package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
)

// 鉴权相关 Cookie 名称常量。
const (
	// CookieAccess 存储访问令牌（access token）的 Cookie 名称。
	CookieAccess = "sw_access"
	// CookieRefresh 存储刷新令牌（refresh token）的 Cookie 名称。
	CookieRefresh = "sw_refresh"
)

// ctxKey 为包内私有的 context key 类型，避免与其他包的上下文键名冲突。
type ctxKey int

// userKey 用于在请求上下文中存取当前登录用户 User 对象。
const userKey ctxKey = 1

// tokenClaims 定义访问令牌 JWT 的载荷结构。
type tokenClaims struct {
	// Role 为用户全局角色（如 "admin" 等）。
	Role string `json:"role"`
	// TokenType 为令牌类型标识，访问令牌固定为 "access"。
	TokenType string `json:"token_type"`
	// TokenVersion 为签发时的用户令牌版本号，用于与服务端实时校验是否已失效。
	TokenVersion int `json:"tv"`
	// RegisteredClaims 内嵌 JWT 标准声明（如 Subject、ExpiresAt 等）。
	jwt.RegisteredClaims
}

// TokenVersionChecker 查询用户当前服务端 token_version，用于立即失效已登出或改密前的旧 JWT。
type TokenVersionChecker func(ctx context.Context, userID uuid.UUID) (int, error)

// User 是注入到请求上下文中的登录用户。
type User struct {
	// ID 为用户唯一标识 UUID。
	ID uuid.UUID
	// Role 为用户全局角色（如 "admin"）。
	Role string
	// Username 为用户登录名（中间件仅注入 ID 与 Role 时可能为空字符串）。
	Username string
	// Email 为用户邮箱地址（未填充时为空字符串）。
	Email string
	// DisplayName 为用户展示名称（未填充时为空字符串）。
	DisplayName string
}

// RequestID 生成或透传请求 ID。
func RequestID(next http.Handler) http.Handler {
	// 返回包装后的 HTTP 处理器。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 优先读取上游或客户端透传的 X-Request-ID 请求头。
		requestID := r.Header.Get("X-Request-ID")
		// 请求头缺失时生成新的随机 UUID 字符串作为请求 ID。
		if requestID == "" {
			requestID = uuid.NewString()
		}
		// 将最终确定的请求 ID 回写到响应头，便于链路追踪。
		w.Header().Set("X-Request-ID", requestID)
		// 将请求 ID 注入请求上下文后继续调用下游处理器。
		next.ServeHTTP(w, httpx.WithRequestID(r, requestID))
	})
}

// RequireJWT 校验 Cookie 或 Bearer JWT，并注入用户 ID 与角色。
func RequireJWT(secret string) func(http.Handler) http.Handler {
	// 复用带版本校验的 JWT 中间件，不传入 TokenVersionChecker。
	return RequireJWTWithVersion(secret, nil)
}

// RequireJWTWithVersion 校验 JWT 签名、有效期与可选服务端 token_version。
func RequireJWTWithVersion(secret string, checker TokenVersionChecker) func(http.Handler) http.Handler {
	// 返回标准中间件包装函数。
	return func(next http.Handler) http.Handler {
		// 返回执行 JWT 鉴权逻辑的 HTTP 处理器。
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 优先从 Authorization: Bearer 请求头提取令牌。
			raw := bearerToken(r)
			// 未携带 Bearer 令牌时，尝试从访问令牌 Cookie 读取。
			if raw == "" {
				// 读取 sw_access Cookie，仅在读取成功时采纳其值。
				if cookie, err := r.Cookie(CookieAccess); err == nil {
					raw = cookie.Value
				}
			}
			// 请求头与 Cookie 均未提供令牌时拒绝访问。
			if raw == "" {
				// 记录缺少令牌的告警日志及请求上下文信息。
				slog.Warn("auth rejected: missing token",
					"path", r.URL.Path,
					"ip", ClientIP(r),
					"request_id", httpx.RequestIDFrom(r),
				)
				// 返回 401 未授权错误并终止请求链。
				httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "请先登录")
				return
			}
			// 使用 HS256 密钥解析并校验访问令牌。
			claims, err := parseAccessToken(secret, raw)
			// 签名无效、已过期或令牌类型不符时拒绝访问。
			if err != nil {
				// 记录非法令牌的告警日志。
				slog.Warn("auth rejected: invalid token",
					"path", r.URL.Path,
					"ip", ClientIP(r),
					"request_id", httpx.RequestIDFrom(r),
				)
				// 返回 401 登录失效错误并终止请求链。
				httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
				return
			}
			// 将令牌 Subject 声明解析为用户 UUID。
			userID, err := uuid.Parse(claims.Subject)
			// Subject 不是合法 UUID 时视为无效令牌并拒绝。
			if err != nil {
				// 记录 Subject 非法的告警日志。
				slog.Warn("auth rejected: invalid subject",
					"path", r.URL.Path,
					"ip", ClientIP(r),
					"request_id", httpx.RequestIDFrom(r),
				)
				// 返回 401 登录失效错误并终止请求链。
				httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
				return
			}
			// 若配置了服务端版本号校验器，则比对令牌版本号防止旧令牌复用。
			if checker != nil {
				// 从服务端查询该用户当前的 token_version。
				currentVersion, err := checker(r.Context(), userID)
				// 查询失败或版本号不一致（已登出/改密）时拒绝访问。
				if err != nil || currentVersion != claims.TokenVersion {
					// 记录令牌版本失效告警日志，含用户 ID。
					slog.Warn("auth rejected: revoked token version",
						"path", r.URL.Path,
						"user_id", userID.String(),
						"ip", ClientIP(r),
						"request_id", httpx.RequestIDFrom(r),
					)
					// 返回 401 提示重新登录并终止请求链。
					httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效，请重新登录")
					return
				}
			}
			// 若请求元数据存在，则回填已认证用户的 ID 与角色供日志等组件使用。
			if meta := httpx.RequestMetaFrom(r); meta != nil {
				meta.UserID = userID.String()
				meta.UserRole = claims.Role
			}
			// 构造仅含用户 ID 与角色的 User 写入请求上下文。
			ctx := context.WithValue(r.Context(), userKey, User{ID: userID, Role: claims.Role})
			// 携带更新后的上下文继续执行下游处理器。
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireRuntimeReady 在运行时未就绪时拦截业务接口。
func RequireRuntimeReady(isReady func() bool) func(http.Handler) http.Handler {
	// 返回标准中间件包装函数。
	return func(next http.Handler) http.Handler {
		// 返回执行运行时就绪检查的 HTTP 处理器。
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 未传入检查函数或检查返回未就绪时拦截请求。
			if isReady == nil || !isReady() {
				// 记录运行时未就绪导致的拦截告警日志。
				slog.Warn("request blocked: runtime not ready",
					"method", r.Method,
					"path", r.URL.Path,
					"ip", ClientIP(r),
					"request_id", httpx.RequestIDFrom(r),
				)
				// 返回 503 服务不可用错误并提示先完成数据库配置。
				httpx.Error(w, r, http.StatusServiceUnavailable, "RUNTIME_NOT_READY", "请先完成数据库配置")
				return
			}
			// 运行时就绪时直接放行给下游处理器。
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAdmin 要求当前用户为全局管理员。
func RequireAdmin(next http.Handler) http.Handler {
	// 返回执行管理员角色校验的 HTTP 处理器。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 从请求上下文获取当前登录用户信息。
		user, ok := UserFrom(r.Context())
		// 上下文无登录用户或角色不是 "admin" 时拒绝访问。
		if !ok || user.Role != "admin" {
			// 记录管理员接口越权拒绝告警日志。
			slog.Warn("admin access denied",
				"method", r.Method,
				"path", r.URL.Path,
				"user_id", user.ID.String(),
				"role", user.Role,
				"ip", ClientIP(r),
				"request_id", httpx.RequestIDFrom(r),
			)
			// 返回 403 禁止访问错误并终止请求链。
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "需要管理员权限")
			return
		}
		// 校验通过，放行给下游处理器。
		next.ServeHTTP(w, r)
	})
}

// UserFrom 读取上下文中的登录用户。
func UserFrom(ctx context.Context) (User, bool) {
	// 按私有键读取并断言为 User 值类型。
	user, ok := ctx.Value(userKey).(User)
	// 返回用户信息与是否成功读取标志。
	return user, ok
}

// bearerToken 从 Authorization 请求头中提取 Bearer 令牌内容。
func bearerToken(r *http.Request) string {
	// 读取原始 Authorization 请求头值。
	header := r.Header.Get("Authorization")
	// 不以 "Bearer " 前缀开头时返回空字符串。
	if !strings.HasPrefix(header, "Bearer ") {
		return ""
	}
	// 去除 "Bearer " 前缀与首尾空白字符后返回令牌。
	return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
}

// parseAccessToken 解析并校验 HS256 签名的访问令牌及其 claims。
func parseAccessToken(secret, raw string) (*tokenClaims, error) {
	// 调用 jwt.ParseWithClaims 解析令牌并校验签名算法与密钥。
	parsed, err := jwt.ParseWithClaims(raw, &tokenClaims{}, func(token *jwt.Token) (any, error) {
		// 仅允许 HS256 签名方法，防止算法混淆攻击。
		if token.Method != jwt.SigningMethodHS256 {
			return nil, fmt.Errorf("unexpected signing method")
		}
		// 返回用于验签的对称密钥字节切片。
		return []byte(secret), nil
	})
	// 解析或验签失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 断言载荷类型并校验令牌有效性及 TokenType 必须为 "access"。
	claims, ok := parsed.Claims.(*tokenClaims)
	if !ok || !parsed.Valid || claims.TokenType != "access" {
		// 类型断言失败、令牌无效或非访问令牌时返回错误。
		return nil, fmt.Errorf("invalid token")
	}
	// 返回校验通过的令牌载荷。
	return claims, nil
}
