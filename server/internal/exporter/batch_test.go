// 本文件测试批量导出。
package exporter

import (
	"strings"
	"testing"
)

// TestUniqueZipNameAndRenderHTML 验证 Unique Zip Name And Render HTML。
func TestUniqueZipNameAndRenderHTML(t *testing.T) {
	used := map[string]int{}
	if a := uniqueZipName(used, "a/b", "md"); a != "a_b.md" {
		t.Fatalf("expected sanitized name a_b.md, got %s", a)
	}
	if b := uniqueZipName(used, "a/b", "md"); b != "a_b-2.md" {
		t.Fatalf("expected dedup name a_b-2.md, got %s", b)
	}
	if c := uniqueZipName(used, "", "docx"); c != "document.docx" {
		t.Fatalf("expected fallback name document.docx, got %s", c)
	}
	out := string(renderHTMLDoc("<Demo>", "**hello**"))
	if !strings.Contains(out, "&lt;Demo&gt;") || !strings.Contains(out, "<strong>hello</strong>") {
		t.Fatalf("unexpected html output: %s", out)
	}
}
