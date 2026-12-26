package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResolveLocalePriority(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/spaces", nil)
	if got := ResolveLocale(req); got != LocaleZH {
		t.Fatalf("expected default %s, got %s", LocaleZH, got)
	}

	req.Header.Set("Accept-Language", "fr;q=0.9, en-US;q=0.8, zh-CN;q=0.4")
	if got := ResolveLocale(req); got != LocaleEN {
		t.Fatalf("expected %s from Accept-Language, got %s", LocaleEN, got)
	}

	req.AddCookie(&http.Cookie{Name: "locale", Value: "zh-CN"})
	if got := ResolveLocale(req); got != LocaleZH {
		t.Fatalf("expected cookie %s to override Accept-Language, got %s", LocaleZH, got)
	}

	reqQuery := httptest.NewRequest(http.MethodGet, "/api/v1/spaces?lang=en", nil)
	reqQuery.AddCookie(&http.Cookie{Name: "locale", Value: "zh-CN"})
	if got := ResolveLocale(reqQuery); got != LocaleEN {
		t.Fatalf("expected query %s to override cookie, got %s", LocaleEN, got)
	}

	reqQuery.Header.Set("X-Locale", "zh-CN")
	if got := ResolveLocale(reqQuery); got != LocaleZH {
		t.Fatalf("expected X-Locale %s to override query, got %s", LocaleZH, got)
	}
}

func TestErrorTranslation(t *testing.T) {
	reqEN := httptest.NewRequest(http.MethodGet, "/api/v1/x", nil)
	reqEN.Header.Set("X-Locale", "en-US")
	recEN := httptest.NewRecorder()
	Error(recEN, reqEN, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
	var bodyEN ErrorBody
	if err := json.Unmarshal(recEN.Body.Bytes(), &bodyEN); err != nil {
		t.Fatalf("decode en error: %v", err)
	}
	if bodyEN.Error.Message != "Session expired." {
		t.Fatalf("unexpected en error message: %q", bodyEN.Error.Message)
	}

	reqZH := httptest.NewRequest(http.MethodGet, "/api/v1/x", nil)
	reqZH.Header.Set("X-Locale", "zh-CN")
	recZH := httptest.NewRecorder()
	Error(recZH, reqZH, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
	var bodyZH ErrorBody
	if err := json.Unmarshal(recZH.Body.Bytes(), &bodyZH); err != nil {
		t.Fatalf("decode zh error: %v", err)
	}
	if bodyZH.Error.Message != "登录已失效" {
		t.Fatalf("unexpected zh error message: %q", bodyZH.Error.Message)
	}
}
