// 本文件测试安全响应头、CSRF 与令牌版本校验。
package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// TestSecurityHeaders 验证 Security Headers。
func TestSecurityHeaders(t *testing.T) {
	h := SecurityHeaders(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app", nil))
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("X-Frame-Options = %q", rec.Header().Get("X-Frame-Options"))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", rec.Header().Get("X-Content-Type-Options"))
	}
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatal("expected HSTS header when cookieSecure=true")
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("expected CSP header")
	}
}

// TestCSRFProtect 验证 CSRF Protect。
func TestCSRFProtect(t *testing.T) {
	h := CSRFProtect([]string{"https://trusted.example.com"})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	// Cross-origin cookie-authenticated POST must be rejected
	req := httptest.NewRequest(http.MethodPost, "http://wiki.local/api/v1/spaces", nil)
	req.AddCookie(&http.Cookie{Name: CookieAccess, Value: "x"})
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d, want 403", rec.Code)
	}

	// Trusted origin allowed
	req = httptest.NewRequest(http.MethodPost, "http://wiki.local/api/v1/spaces", nil)
	req.AddCookie(&http.Cookie{Name: CookieAccess, Value: "x"})
	req.Header.Set("Origin", "https://trusted.example.com")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("trusted origin status = %d, want 204", rec.Code)
	}

	// Same-host origin allowed
	req = httptest.NewRequest(http.MethodPost, "http://wiki.local/api/v1/spaces", nil)
	req.AddCookie(&http.Cookie{Name: CookieAccess, Value: "x"})
	req.Header.Set("Origin", "http://wiki.local")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("same-origin status = %d, want 204", rec.Code)
	}

	// Bearer token bypasses cookie CSRF check
	req = httptest.NewRequest(http.MethodPost, "http://wiki.local/api/v1/spaces", nil)
	req.AddCookie(&http.Cookie{Name: CookieAccess, Value: "x"})
	req.Header.Set("Authorization", "Bearer sw_token")
	req.Header.Set("Origin", "https://evil.example.com")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("bearer status = %d, want 204", rec.Code)
	}

	// Browser Sec-Fetch-Site: same-origin allowed even when proxy rewrote Host
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/v1/spaces", nil)
	req.AddCookie(&http.Cookie{Name: CookieAccess, Value: "x"})
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("sec-fetch-site same-origin status = %d, want 204", rec.Code)
	}

	// X-Forwarded-Host allowed when Sec-Fetch-Site is absent
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/v1/spaces", nil)
	req.AddCookie(&http.Cookie{Name: CookieAccess, Value: "x"})
	req.Header.Set("Origin", "https://wiki.example.com")
	req.Header.Set("X-Forwarded-Host", "wiki.example.com, proxy.internal")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("xfh status = %d, want 204", rec.Code)
	}

	// X-Forwarded-Host MUST NOT allow explicit cross-site request
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/v1/spaces", nil)
	req.AddCookie(&http.Cookie{Name: CookieAccess, Value: "x"})
	req.Header.Set("Origin", "https://evil.example.com")
	req.Header.Set("X-Forwarded-Host", "evil.example.com")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site with xfh status = %d, want 403", rec.Code)
	}

	// Default port normalization (https://wiki.example.com vs wiki.example.com:443)
	req = httptest.NewRequest(http.MethodPost, "https://wiki.example.com:443/api/v1/spaces", nil)
	req.AddCookie(&http.Cookie{Name: CookieAccess, Value: "x"})
	req.Header.Set("Origin", "https://wiki.example.com")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("default port status = %d, want 204", rec.Code)
	}

	// Null origin remains rejected
	req = httptest.NewRequest(http.MethodPost, "http://wiki.local/api/v1/spaces", nil)
	req.AddCookie(&http.Cookie{Name: CookieAccess, Value: "x"})
	req.Header.Set("Origin", "null")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("null origin status = %d, want 403", rec.Code)
	}

	// Cross-port same-site without TRUSTED_ORIGINS remains rejected
	req = httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v1/spaces", nil)
	req.AddCookie(&http.Cookie{Name: CookieAccess, Value: "x"})
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("Sec-Fetch-Site", "same-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("same-site cross-port status = %d, want 403", rec.Code)
	}
}

// TestRequireJWTWithVersionRejectsRevoked 验证 Require JWT With Version Rejects Revoked。
func TestRequireJWTWithVersionRejectsRevoked(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	issue := func(tv int) string {
		raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, tokenClaims{
			Role:         "member",
			TokenType:    "access",
			TokenVersion: tv,
			RegisteredClaims: jwt.RegisteredClaims{
				Subject:   "11111111-1111-1111-1111-111111111111",
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
				ID:        uuid.NewString(),
			},
		}).SignedString([]byte(secret))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	h := RequireJWTWithVersion(secret, func(context.Context, uuid.UUID) (int, error) {
		return 2, nil
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	reqOld := httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
	reqOld.Header.Set("Authorization", "Bearer "+issue(1))
	recOld := httptest.NewRecorder()
	h.ServeHTTP(recOld, reqOld)
	if recOld.Code != http.StatusUnauthorized {
		t.Fatalf("revoked tv status = %d, want 401", recOld.Code)
	}

	reqOK := httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
	reqOK.Header.Set("Authorization", "Bearer "+issue(2))
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusNoContent {
		t.Fatalf("current tv status = %d, want 204", recOK.Code)
	}
}
