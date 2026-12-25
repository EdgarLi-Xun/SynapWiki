package publicsite

import (
	"bytes"
	"strings"
	"testing"

	"github.com/synapwiki/synapwiki/server/internal/version"
)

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
	if err := blogTmpl.Execute(&buf, map[string]any{"Space": sp, "Posts": nil, "AccentCSS": accentStyle(sp.BrandAccent)}); err != nil {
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
	_ = shareTmpl.Execute(&enabledBuf, map[string]any{"Title": "Doc", "Body": "hi", "Token": "tok1", "AllowAIQA": true})
	_ = shareTmpl.Execute(&disabledBuf, map[string]any{"Title": "Doc", "Body": "hi", "Token": "tok1", "AllowAIQA": false})
	if !strings.Contains(enabledBuf.String(), "/api/v1/public/shares/tok1/ask") || strings.Contains(disabledBuf.String(), "sw-ask") {
		t.Fatal("share template allow_ai_qa toggle mismatch")
	}
	wantFooter := "SynapWiki v" + version.Current
	if !strings.Contains(enabledBuf.String(), wantFooter) || !strings.Contains(disabledBuf.String(), wantFooter) {
		t.Fatalf("expected footer %q in share template", wantFooter)
	}
}
