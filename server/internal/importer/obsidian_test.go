// 本文件测试Obsidian 导入。
package importer

import (
	"strings"
	"testing"
)

// TestRewriteObsidianImages 验证 Rewrite Obsidian Images。
func TestRewriteObsidianImages(t *testing.T) {
	byPath := map[string]string{"assets/arch.png": "/api/v1/assets/1111"}
	byBase := map[string]string{"arch.png": "/api/v1/assets/1111", "logo.webp": "/api/v1/assets/2222"}

	in := "Text ![[logo.webp|200]] and ![diagram](./assets/arch.png) and ![ext](https://example.com/a.png)"
	out := RewriteObsidianImages(in, byPath, byBase)
	if !strings.Contains(out, "![logo.webp](/api/v1/assets/2222)") {
		t.Fatalf("missing obsidian embed rewrite: %s", out)
	}
	if !strings.Contains(out, "![diagram](/api/v1/assets/1111)") {
		t.Fatalf("missing relative md img rewrite: %s", out)
	}
	if !strings.Contains(out, "https://example.com/a.png") {
		t.Fatalf("external url should be untouched: %s", out)
	}
}
