package bot

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
)

func TestParseCommandAndFailClosed(t *testing.T) {
	if c, a := ParseCommand("/search pgvector"); c != "search" || a != "pgvector" {
		t.Fatalf("got %q %q", c, a)
	}
	if c, a := ParseCommand("/ask how to deploy"); c != "ask" || a != "how to deploy" {
		t.Fatalf("got %q %q", c, a)
	}
	if c, a := ParseCommand("/checkin read raft"); c != "checkin" || a != "read raft" {
		t.Fatalf("got %q %q", c, a)
	}
	if c, a := ParseCommand("ERR_CONN_RESET"); c != "search" || a != "ERR_CONN_RESET" {
		t.Fatalf("got %q %q", c, a)
	}

	h := NewHandler(nil, nil, nil)
	r := chi.NewRouter()
	r.Post("/bots/{provider}", h.Webhook)
	req := httptest.NewRequest(http.MethodPost, "/bots/feishu", strings.NewReader(`{"text":"/search x"}`))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unconfigured bot status = %d, want 403", rec.Code)
	}
}

func TestFormatSearchReplyAndTruncate(t *testing.T) {
	if got := formatSearchReply(nil); got != "未检索到相关文档。" {
		t.Fatalf("empty reply = %q", got)
	}
	got := formatSearchReply([]retriever.ChunkHit{{Title: "Deploy", HeadingPath: "Ops > K8s", Snippet: "Use helm"}})
	if !strings.Contains(got, "1. Deploy (Ops > K8s)") {
		t.Fatalf("unexpected reply: %q", got)
	}
	if tr := truncateRunes("你好世界测试", 4); tr != "你好世界…" {
		t.Fatalf("truncate = %q", tr)
	}
}
