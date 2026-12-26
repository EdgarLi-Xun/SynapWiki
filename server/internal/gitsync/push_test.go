// 本文件测试Git 回写与推送解析。
package gitsync

import (
	"testing"
)

// TestExtractChangedFilesAndMatchCodePaths 验证 Extract Changed Files And Match Code Paths。
func TestExtractChangedFilesAndMatchCodePaths(t *testing.T) {
	payload := []byte(`{
		"commits": [
			{"added": ["server/internal/auth/oidc.go"], "modified": ["web/src/App.vue"], "removed": ["old.md"]}
		],
		"head_commit": {"modified": ["web/src/App.vue", "docs/guide.md"]}
	}`)
	files := ExtractChangedFilesFromPush(payload)
	if len(files) != 4 {
		t.Fatalf("expected 4 unique files, got %v", files)
	}
	if !MatchCodePaths(files, []string{"server/internal/auth/**"}) {
		t.Fatal("expected glob prefix match")
	}
	if !MatchCodePaths(files, []string{"web/src/"}) {
		t.Fatal("expected directory prefix match")
	}
	if MatchCodePaths(files, []string{"pkg/billing/**"}) {
		t.Fatal("unexpected match for unrelated path")
	}
}

// TestParseOwnerRepo 验证 Parse Owner Repo。
func TestParseOwnerRepo(t *testing.T) {
	base, repo, err := parseOwnerRepo("https://github.com/org/wiki-docs.git")
	if err != nil || base != "https://github.com" || repo != "org/wiki-docs" {
		t.Fatalf("unexpected parse result: base=%q repo=%q err=%v", base, repo, err)
	}
	if _, _, err := parseOwnerRepo("https://github.com/only-one"); err == nil {
		t.Fatal("expected error for invalid repo path")
	}
}
