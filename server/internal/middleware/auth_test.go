// 本文件测试鉴权中间件。
package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// TestRequireJWTRejectsMissingToken 验证 Require JWT Rejects Missing Token。
func TestRequireJWTRejectsMissingToken(t *testing.T) {
	handler := RequireJWT("0123456789abcdef0123456789abcdef")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

// TestRequireJWTAcceptsBearerToken 验证 Require JWT Accepts Bearer Token。
func TestRequireJWTAcceptsBearerToken(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, tokenClaims{
		Role:      "admin",
		TokenType: "access",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "11111111-1111-1111-1111-111111111111",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
			ID:        uuid.NewString(),
		},
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	handler := RequireJWT(secret)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := UserFrom(r.Context())
		if !ok || user.Role != "admin" {
			t.Fatalf("user = %#v", user)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rec.Code)
	}
}
