// 本文件测试公开站点 llms 输出、模板、缓存与语言解析。
package publicsite

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/version"
)

// TestBuildLLMsOutputs 验证 Build LL Ms Outputs。
func TestBuildLLMsOutputs(t *testing.T) {
	sp := publicSpace{Slug: "backend", Name: "Backend Wiki", Description: "Go & PG"}
	docs := []publicDoc{
		{Slug: "redis-fix", Title: "Redis 排障", DocType: "faq", ContentMd: "---\ntitle: Redis 排障\n---\n\n检查连接池。"},
	}
	idx := BuildLLMsTxt(sp, docs, "https://kb.example.com")
	if !strings.Contains(idx, "https://kb.example.com/p/backend/redis-fix") || !strings.Contains(idx, "llms-full.txt") {
		t.Fatalf("unexpected llms.txt: %s", idx)
	}
	full := BuildLLMsFullTxt(sp, docs)
	if strings.Contains(full, "title: Redis 排障") || !strings.Contains(full, "检查连接池。") {
		t.Fatalf("unexpected llms-full.txt: %s", full)
	}
}

// TestSanitizeBrandAccentAndTemplates 验证 Sanitize Brand Accent And Templates。
func TestSanitizeBrandAccentAndTemplates(t *testing.T) {
	if got := sanitizeBrandAccent(" #10B981 "); got != "#10B981" {
		t.Fatalf("expected valid hex, got %q", got)
	}
	for _, bad := range []string{"red", "#12345", "#123456;background:url(x)", "javascript:alert(1)"} {
		if got := sanitizeBrandAccent(bad); got != "" {
			t.Fatalf("expected %q to be rejected, got %q", bad, got)
		}
	}
	var buf bytes.Buffer
	sp := publicSpace{Slug: "eng", Name: "Eng", BrandAccent: "#10B981"}
	if err := blogTmpl.Execute(&buf, map[string]any{"Space": sp, "Posts": nil, "AccentCSS": accentStyle(sp.BrandAccent), "T": getPublicTexts(LocaleZH)}); err != nil {
		t.Fatalf("execute blog template: %v", err)
	}
	html := buf.String()
	if !strings.Contains(html, "--accent:#10B981") || !strings.Contains(html, "mode-btn") || !strings.Contains(html, "document.cookie") {
		t.Fatalf("expected brand accent and theme toggle in blog html: %s", html)
	}
	wantFooter := "SynapWiki v" + version.Current
	if !strings.Contains(html, wantFooter) {
		t.Fatalf("expected footer %q in blog html: %s", wantFooter, html)
	}
}

// TestLogoWikiLinksAndShareAskTemplate 验证 Logo Wiki Links And Share Ask Template。
func TestLogoWikiLinksAndShareAskTemplate(t *testing.T) {
	if got := sanitizeLogoURL("https://example.com/logo.png"); got == "" {
		t.Fatal("expected https logo accepted")
	}
	for _, bad := range []string{"javascript:alert(1)", "http://insecure.local/x.png", "data:image/svg+xml,<svg/>"} {
		if got := sanitizeLogoURL(bad); got != "" {
			t.Fatalf("expected logo %q rejected, got %q", bad, got)
		}
	}
	docs := []publicDoc{{Title: "Redis Pool", Slug: "redis-pool", ContentMd: "pool connection timeout error"}}
	out := resolvePublicWikiLinks("see [[Redis Pool]] and [[Private Secret]] and [[Redis Pool|连接池]]", "eng", docs)
	if !strings.Contains(out, "[Redis Pool](/p/eng/redis-pool)") || !strings.Contains(out, "[连接池](/p/eng/redis-pool)") || strings.Contains(out, "(/p/eng/private") {
		t.Fatalf("unexpected resolved wikilinks: %s", out)
	}
	hits := selectRelevantSnippets("redis timeout", docs, 3)
	if len(hits) != 1 || hits[0].Slug != "redis-pool" {
		t.Fatalf("unexpected snippet hits: %+v", hits)
	}
	var enabledBuf, disabledBuf bytes.Buffer
	_ = shareTmpl.Execute(&enabledBuf, map[string]any{"Title": "Doc", "Body": "hi", "Token": "tok1", "AllowAIQA": true, "T": getPublicTexts(LocaleZH)})
	_ = shareTmpl.Execute(&disabledBuf, map[string]any{"Title": "Doc", "Body": "hi", "Token": "tok1", "AllowAIQA": false, "T": getPublicTexts(LocaleZH)})
	if !strings.Contains(enabledBuf.String(), "/api/v1/public/shares/tok1/ask") || strings.Contains(disabledBuf.String(), "sw-ask") {
		t.Fatal("share template allow_ai_qa toggle mismatch")
	}
	wantFooter := "SynapWiki v" + version.Current
	if !strings.Contains(enabledBuf.String(), wantFooter) || !strings.Contains(disabledBuf.String(), wantFooter) {
		t.Fatalf("expected footer %q in share template", wantFooter)
	}
}

// TestPublicCacheLRUAndInvalidateSpace 验证 Public Cache LRU And Invalidate Space。
func TestPublicCacheLRUAndInvalidateSpace(t *testing.T) {
	h := NewHandler(nil, config.Config{}, nil)
	for i := 0; i < maxPublicCacheEntries; i++ {
		h.setCached(fmt.Sprintf("doc:sp1:p%d", i), []byte("ok"), time.Minute)
	}
	// 访问最旧条目 p0 使其移到 LRU 头部，再写入新条目应淘汰 p1 而保留 p0
	if _, ok := h.getCached("doc:sp1:p0"); !ok {
		t.Fatal("expected p0 cached before eviction")
	}
	h.setCached("doc:sp2:new", []byte("new"), time.Minute)
	if _, ok := h.getCached("doc:sp1:p0"); !ok {
		t.Fatal("expected recently used p0 retained")
	}
	if _, ok := h.getCached("doc:sp1:p1"); ok {
		t.Fatal("expected LRU entry p1 evicted")
	}
	h.InvalidateSpace("sp1")
	if _, ok := h.getCached("doc:sp1:p0"); ok {
		t.Fatal("expected sp1 entry invalidated")
	}
	if _, ok := h.getCached("doc:sp2:new"); !ok {
		t.Fatal("expected sp2 entry untouched")
	}
}

// TestPublicLocaleResolutionAndEnglishTemplates 验证 Public Locale Resolution And English Templates。
func TestPublicLocaleResolutionAndEnglishTemplates(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/p/eng", nil)
	if got := resolvePublicLocale(req); got != LocaleZH {
		t.Fatalf("expected default zh-CN, got %q", got)
	}

	req.Header.Set("Accept-Language", "fr-FR;q=0.9, en-US;q=0.8, zh-CN;q=0.5")
	if got := resolvePublicLocale(req); got != LocaleEN {
		t.Fatalf("expected en-US from Accept-Language, got %q", got)
	}

	req.Header.Set("Accept-Language", "en;q=0.5, zh-Hans;q=0.9")
	if got := resolvePublicLocale(req); got != LocaleZH {
		t.Fatalf("expected zh-CN from weighted Accept-Language, got %q", got)
	}

	req.Header.Set("Accept-Language", "en-US")
	req.AddCookie(&http.Cookie{Name: "locale", Value: "zh-CN"})
	if got := resolvePublicLocale(req); got != LocaleZH {
		t.Fatalf("expected cookie zh-CN to override Accept-Language, got %q", got)
	}

	reqQuery := httptest.NewRequest(http.MethodGet, "/p/eng?lang=en", nil)
	reqQuery.AddCookie(&http.Cookie{Name: "locale", Value: "zh-CN"})
	if got := resolvePublicLocale(reqQuery); got != LocaleEN {
		t.Fatalf("expected query ?lang=en to override cookie, got %q", got)
	}

	sp := publicSpace{Slug: "eng", Name: "Eng"}
	en := getPublicTexts(LocaleEN)
	var idxBuf, blogBuf, pwdBuf, shareBuf bytes.Buffer
	if err := indexTmpl.Execute(&idxBuf, map[string]any{"Space": sp, "Docs": nil, "IsFAQ": false, "T": en}); err != nil {
		t.Fatalf("execute index template en: %v", err)
	}
	if !strings.Contains(idxBuf.String(), `lang="en-US"`) || !strings.Contains(idxBuf.String(), "No published public documents yet.") || !strings.Contains(idxBuf.String(), ">Blog</a>") {
		t.Fatalf("unexpected en index html: %s", idxBuf.String())
	}
	if err := blogTmpl.Execute(&blogBuf, map[string]any{"Space": sp, "Posts": nil, "T": en}); err != nil {
		t.Fatalf("execute blog template en: %v", err)
	}
	if !strings.Contains(blogBuf.String(), "Tech Blog") || !strings.Contains(blogBuf.String(), "No published blog posts yet.") {
		t.Fatalf("unexpected en blog html: %s", blogBuf.String())
	}
	if err := passwordTmpl.Execute(&pwdBuf, map[string]any{"Token": "tok1", "T": en}); err != nil {
		t.Fatalf("execute password template en: %v", err)
	}
	if !strings.Contains(pwdBuf.String(), "Enter Access Password") || !strings.Contains(pwdBuf.String(), "Verify &amp; View") {
		t.Fatalf("unexpected en password html: %s", pwdBuf.String())
	}
	if err := shareTmpl.Execute(&shareBuf, map[string]any{"Title": "Doc", "Body": "hi", "Token": "tok1", "AllowAIQA": true, "T": en}); err != nil {
		t.Fatalf("execute share template en: %v", err)
	}
	if !strings.Contains(shareBuf.String(), "SynapWiki Share") || !strings.Contains(shareBuf.String(), "Ask a question…") {
		t.Fatalf("unexpected en share html: %s", shareBuf.String())
	}
}
