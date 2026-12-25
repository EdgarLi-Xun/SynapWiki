package roadmap

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
)

func TestComputeStreak(t *testing.T) {
	today := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	active := map[string]bool{
		"2026-12-25": true,
		"2026-12-24": true,
		"2026-12-23": true,
		"2026-12-21": true,
	}
	if s := ComputeStreak(active, today); s != 3 {
		t.Fatalf("streak = %d, want 3", s)
	}
	delete(active, "2026-12-25")
	if s := ComputeStreak(active, today); s != 2 {
		t.Fatalf("streak from yesterday = %d, want 2", s)
	}
}

func TestBuildNodeQuizPromptAndStreamErrors(t *testing.T) {
	if _, err := BuildNodeQuizPrompt("   ", "required", nil, nil); err == nil {
		t.Fatal("expected empty node title rejected")
	}
	hours := 2.5
	goal := "理解 Agent 最小闭环与评估策略"
	msgs, err := BuildNodeQuizPrompt("Agent-Learning-Hub", "required", &hours, &goal)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("unexpected msgs=%+v err=%v", msgs, err)
	}
	if !strings.Contains(msgs[1].Content, "Agent-Learning-Hub") ||
		!strings.Contains(msgs[1].Content, "必学") ||
		!strings.Contains(msgs[1].Content, "2.5") ||
		!strings.Contains(msgs[1].Content, goal) {
		t.Fatalf("prompt missing node details: %q", msgs[1].Content)
	}

	code, msg := quizStreamErrorPayload(fmt.Errorf("wrap: %w", llm.ErrReasoningCutoff))
	if code != "LLM_REASONING_EXHAUSTED" || !strings.Contains(msg, "reasoning_effort") {
		t.Fatalf("unexpected reasoning cutoff payload: %s %s", code, msg)
	}
	code, msg = quizStreamErrorPayload(fmt.Errorf("wrap: %w", llm.ErrEmptyContent))
	if code != "LLM_EMPTY_CONTENT" || !strings.Contains(msg, "未返回正文") {
		t.Fatalf("unexpected empty payload: %s %s", code, msg)
	}
	code, msg = quizStreamErrorPayload(errors.New("boom"))
	if code != "LLM_STREAM_FAILED" || msg == "" {
		t.Fatalf("unexpected fallback payload: %s %s", code, msg)
	}
}
