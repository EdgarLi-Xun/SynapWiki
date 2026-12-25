package publicsite

import (
	"bytes"
	"strings"
	"testing"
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
}
