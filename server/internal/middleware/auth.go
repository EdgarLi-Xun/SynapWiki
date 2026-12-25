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

const (
	CookieAccess  = "sw_access"
	CookieRefresh = "sw_refresh"
)

type ctxKey int

const userKey ctxKey = 1

type tokenClaims struct {
	Role      string `json:"role"`
	TokenType string `json:"token_type"`
	jwt.RegisteredClaims
}

// User 是注入到请求上下文中的登录用户。
type User struct {
	ID          uuid.UUID
	Role        string
	Username    string
	Email       string
	DisplayName string
}

// RequestID 生成或透传请求 ID。
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := r.Header.Get("X-Request-ID")
		if requestID == "" {
			requestID = uuid.NewString()
		}
		w.Header().Set("X-Request-ID", requestID)
		next.ServeHTTP(w, httpx.WithRequestID(r, requestID))
	})
}

// RequireJWT 校验 Cookie 或 Bearer JWT，并注入用户 ID 与角色。
func RequireJWT(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw := bearerToken(r)
			if raw == "" {
				if cookie, err := r.Cookie(CookieAccess); err == nil {
					raw = cookie.Value
				}
			}
			if raw == "" {
				slog.Warn("auth rejected: missing token",
					"path", r.URL.Path,
					"ip", ClientIP(r),
					"request_id", httpx.RequestIDFrom(r),
				)
				httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "请先登录")
				return
			}
			claims, err := parseAccessToken(secret, raw)
			if err != nil {
				slog.Warn("auth rejected: invalid token",
					"path", r.URL.Path,
					"ip", ClientIP(r),
					"request_id", httpx.RequestIDFrom(r),
				)
				httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
				return
			}
			userID, err := uuid.Parse(claims.Subject)
			if err != nil {
				slog.Warn("auth rejected: invalid subject",
					"path", r.URL.Path,
					"ip", ClientIP(r),
					"request_id", httpx.RequestIDFrom(r),
				)
				httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
				return
			}
			if meta := httpx.RequestMetaFrom(r); meta != nil {
				meta.UserID = userID.String()
				meta.UserRole = claims.Role
			}
			ctx := context.WithValue(r.Context(), userKey, User{ID: userID, Role: claims.Role})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireRuntimeReady 在运行时未就绪时拦截业务接口。
func RequireRuntimeReady(isReady func() bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isReady == nil || !isReady() {
				slog.Warn("request blocked: runtime not ready",
					"method", r.Method,
					"path", r.URL.Path,
					"ip", ClientIP(r),
					"request_id", httpx.RequestIDFrom(r),
				)
				httpx.Error(w, r, http.StatusServiceUnavailable, "RUNTIME_NOT_READY", "请先完成数据库配置")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAdmin 要求当前用户为全局管理员。
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFrom(r.Context())
		if !ok || user.Role != "admin" {
			slog.Warn("admin access denied",
				"method", r.Method,
				"path", r.URL.Path,
				"user_id", user.ID.String(),
				"role", user.Role,
				"ip", ClientIP(r),
				"request_id", httpx.RequestIDFrom(r),
			)
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "需要管理员权限")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// UserFrom 读取上下文中的登录用户。
func UserFrom(ctx context.Context) (User, bool) {
	user, ok := ctx.Value(userKey).(User)
	return user, ok
}

func bearerToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
}

func parseAccessToken(secret, raw string) (*tokenClaims, error) {
	parsed, err := jwt.ParseWithClaims(raw, &tokenClaims{}, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := parsed.Claims.(*tokenClaims)
	if !ok || !parsed.Valid || claims.TokenType != "access" {
		return nil, fmt.Errorf("invalid token")
	}
	return claims, nil
}
