// 本文件测试Markdown 语义分块。
package chunker

import (
	"strings"
	"testing"
)

// TestChunkEmptyAndFrontmatter 验证 Chunk Empty And Frontmatter。
func TestChunkEmptyAndFrontmatter(t *testing.T) {
	empty := ChunkMarkdown(Options{SpaceName: "Backend"}, "   \n\n  ")
	if len(empty.Chunks) != 0 {
		t.Fatalf("expected 0 chunks, got %d", len(empty.Chunks))
	}

	md := "---\ntitle: Redis 排障\ntags:\n  - redis\n  - ops\nstatus: published\n---\n\n# 简介\n\n连接池配置说明。"
	res := ChunkMarkdown(Options{SpaceName: "Backend", DirPath: "cache"}, md)
	if res.Frontmatter["title"] != "Redis 排障" {
		t.Fatalf("frontmatter title = %#v", res.Frontmatter)
	}
	if len(res.Tags) != 2 || res.Tags[0] != "redis" || res.Tags[1] != "ops" {
		t.Fatalf("tags = %#v", res.Tags)
	}
	if len(res.Chunks) != 1 {
		t.Fatalf("chunks = %d, want 1", len(res.Chunks))
	}
	if !strings.HasPrefix(res.Chunks[0].Content, "[Backend > cache > 简介]\n") {
		t.Fatalf("breadcrumb missing: %q", res.Chunks[0].Content)
	}
}

// TestProtectsFencedCodeTableAndMath 验证 Protects Fenced Code Table And Math。
func TestProtectsFencedCodeTableAndMath(t *testing.T) {
	var codeLines []string
	for i := 0; i < 60; i++ {
		codeLines = append(codeLines, "fmt.Println(\"hello redis connection pool retry\")")
	}
	bigCode := strings.Join(codeLines, "\n")
	md := "# 服务排障\n\n## 连接池\n\n初始化代码示例：\n\n```go\n" + bigCode + "\n```\n\n| 参数 | 默认值 |\n| --- | --- |\n| MaxActive | 256 |\n| Timeout | 5s |\n\n$$\nE = mc^2 + \\sum_{i=1}^n x_i\n$$\n"

	res := ChunkMarkdown(Options{
		SpaceName:     "Infra",
		TargetTokens:  120,
		MaxTokens:     180,
		OverlapTokens: 20,
	}, md)

	var sawCode, sawTable, sawMath bool
	for _, ch := range res.Chunks {
		if ch.ChunkKind == "code" {
			sawCode = true
			if ch.CodeLang != "go" {
				t.Fatalf("code lang = %q, want go", ch.CodeLang)
			}
			if !strings.Contains(ch.Content, "```go\n") || !strings.Contains(ch.Content, "\n```") {
				t.Fatalf("fenced code block was split: %q", ch.Content)
			}
			if strings.Count(ch.Content, "fmt.Println") != 60 {
				t.Fatalf("code block truncated, count=%d", strings.Count(ch.Content, "fmt.Println"))
			}
		}
		if strings.Contains(ch.Content, "| MaxActive | 256 |") {
			sawTable = true
			if !strings.Contains(ch.Content, "| Timeout | 5s |") {
				t.Fatalf("table was split: %q", ch.Content)
			}
		}
		if strings.Contains(ch.Content, "$$") {
			sawMath = true
			if strings.Count(ch.Content, "$$") < 2 {
				t.Fatalf("math block was split: %q", ch.Content)
			}
		}
	}
	if !sawCode || !sawTable || !sawMath {
		t.Fatalf("missing blocks: code=%v table=%v math=%v", sawCode, sawTable, sawMath)
	}
}

// TestHeadingStackResetsOnHigherLevel 验证 Heading Stack Resets On Higher Level。
func TestHeadingStackResetsOnHigherLevel(t *testing.T) {
	md := "# A\n\n## A1\n\ncontent a1\n\n### A1a\n\ncontent a1a\n\n# B\n\ncontent b\n"
	res := ChunkMarkdown(Options{SpaceName: "S"}, md)
	if len(res.Chunks) != 3 {
		t.Fatalf("chunks = %d, want 3", len(res.Chunks))
	}
	if res.Chunks[0].HeadingPath != "S > A > A1" {
		t.Fatalf("hp[0] = %q", res.Chunks[0].HeadingPath)
	}
	if res.Chunks[1].HeadingPath != "S > A > A1 > A1a" {
		t.Fatalf("hp[1] = %q", res.Chunks[1].HeadingPath)
	}
	if res.Chunks[2].HeadingPath != "S > B" {
		t.Fatalf("hp[2] = %q", res.Chunks[2].HeadingPath)
	}
}

// TestFlowchartTextExtraction 验证独立流程图 JSON 与嵌入式 flowchart 代码块的文本提取。
func TestFlowchartTextExtraction(t *testing.T) {
	standalone := `{"version":1,"nodes":[{"id":"n1","data":{"label":"提交订单"}},{"id":"n2","data":{"label":"库存扣减"}}],"edges":[{"source":"n1","target":"n2","label":"校验通过"}]}`
	res := ChunkMarkdown(Options{SpaceName: "Shop"}, standalone)
	if len(res.Chunks) != 1 {
		t.Fatalf("standalone chunks = %d, want 1", len(res.Chunks))
	}
	if !strings.Contains(res.Chunks[0].Content, "提交订单") || !strings.Contains(res.Chunks[0].Content, "提交订单 --(校验通过)--> 库存扣减") {
		t.Fatalf("unexpected standalone content: %q", res.Chunks[0].Content)
	}

	embedded := "# 订单流程\n\n```flowchart\n" + standalone + "\n```\n"
	res2 := ChunkMarkdown(Options{SpaceName: "Shop"}, embedded)
	if len(res2.Chunks) != 1 {
		t.Fatalf("embedded chunks = %d, want 1", len(res2.Chunks))
	}
	if res2.Chunks[0].ChunkKind != "text" || !strings.Contains(res2.Chunks[0].Content, "库存扣减") {
		t.Fatalf("unexpected embedded chunk: %+v", res2.Chunks[0])
	}
}
