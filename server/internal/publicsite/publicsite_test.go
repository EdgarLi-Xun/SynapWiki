package publicsite

import (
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
