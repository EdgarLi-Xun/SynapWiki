// 本文件测试问答服务与拒答逻辑。
package qa

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
)

// TestBuildRAGPromptsGroundedAndFallback 验证 Build RAG Prompts Grounded And Fallback。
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

// TestBuildAssistPrompts 验证 Build Assist Prompts。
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

// TestStreamErrorPayload 验证 Stream Error Payload。
func TestStreamErrorPayload(t *testing.T) {
	code, msg := streamErrorPayload(fmt.Errorf("wrap: %w", llm.ErrReasoningCutoff), "fallback")
	if code != "LLM_REASONING_EXHAUSTED" || !strings.Contains(msg, "思考内容耗尽") {
		t.Fatalf("unexpected reasoning cutoff payload: code=%s msg=%s", code, msg)
	}

	code, msg = streamErrorPayload(fmt.Errorf("wrap: %w", llm.ErrEmptyContent), "fallback")
	if code != "LLM_EMPTY_CONTENT" || !strings.Contains(msg, "未返回正文") {
		t.Fatalf("unexpected empty content payload: code=%s msg=%s", code, msg)
	}

	code, msg = streamErrorPayload(errors.New("network timeout"), "AI 辅助生成失败")
	if code != "LLM_STREAM_FAILED" || msg != "AI 辅助生成失败" {
		t.Fatalf("unexpected default payload: code=%s msg=%s", code, msg)
	}
}

// TestParseSubQueriesAndSynthesisPrompts 验证 Parse Sub Queries And Synthesis Prompts。
func TestParseSubQueriesAndSynthesisPrompts(t *testing.T) {
	qs := ParseSubQueries("```json\n[\"Redis 连接池\", \"pgvector 调优\", \"Redis 连接池\"]\n```", "fallback", 4)
	if len(qs) != 2 || qs[0] != "Redis 连接池" || qs[1] != "pgvector 调优" {
		t.Fatalf("unexpected subqueries: %+v", qs)
	}
	fb := ParseSubQueries("  ", "原始问题", 4)
	if len(fb) != 1 || fb[0] != "原始问题" {
		t.Fatalf("expected fallback query, got %+v", fb)
	}
	msgs := BuildSynthesisPrompts("对比方案", []SynthesisDoc{{Index: 1, Title: "ADR-1", ContentMd: "内容", Stale: true}})
	if len(msgs) != 2 || !strings.Contains(msgs[1].Content, "ADR-1") || !strings.Contains(msgs[1].Content, "已过期") {
		t.Fatalf("unexpected synthesis prompt: %+v", msgs)
	}
}
