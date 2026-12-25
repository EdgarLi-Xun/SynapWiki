package qa

import (
	"strings"
	"testing"
)

func TestBuildRAGPromptsGroundedAndFallback(t *testing.T) {
	msgs := BuildRAGPrompts("如何排查 ERR_CONN_RESET", []Citation{
		{Index: 1, Title: "Redis 排障", HeadingPath: "Infra > 连接池", Snippet: "检查 MaxActive", StaleWarning: true},
	}, false)
	if len(msgs) != 2 || !strings.Contains(msgs[0].Content, "严禁") && !strings.Contains(msgs[0].Content, "绝不编造") {
		t.Fatalf("unexpected grounded system prompt: %+v", msgs)
	}
	if !strings.Contains(msgs[0].Content, "复审周期") {
		t.Fatal("expected stale warning reminder in prompt")
	}

	fb := BuildRAGPrompts("什么是 Raft", nil, true)
	if !strings.Contains(fb[0].Content, "通用技术知识补充") {
		t.Fatalf("expected fallback marker in prompt: %+v", fb)
	}
}

func TestBuildAssistPrompts(t *testing.T) {
	if _, err := BuildAssistPrompts("unknown", "hello", ""); err == nil {
		t.Fatal("expected invalid action error")
	}
	if _, err := BuildAssistPrompts("polish", "   ", ""); err == nil {
		t.Fatal("expected empty selection error")
	}
	msgs, err := BuildAssistPrompts("explain_code", "fmt.Println(1)", "ctx")
	if err != nil || len(msgs) != 2 || !strings.Contains(msgs[1].Content, "fmt.Println(1)") {
		t.Fatalf("assist msgs = %+v err=%v", msgs, err)
	}
}
