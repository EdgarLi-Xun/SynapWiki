// 本文件测试群机器人接入。
package bot

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
)

// TestParseCommandAndFailClosed 验证 Parse Command And Fail Closed。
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

// TestFormatSearchReplyAndTruncate 验证 Format Search Reply And Truncate。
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

// TestParseCheckinArgsAndInboundPayloads 验证 Parse Checkin Args And Inbound Payloads。
func TestParseCheckinArgsAndInboundPayloads(t *testing.T) {
	if mins, note := ParseCheckinArgs("45m read grpc"); mins != 45 || note != "read grpc" {
		t.Fatalf("45m got (%d, %q)", mins, note)
	}
	if mins, note := ParseCheckinArgs("2h Raft lab"); mins != 120 || note != "Raft lab" {
		t.Fatalf("2h got (%d, %q)", mins, note)
	}
	if mins, note := ParseCheckinArgs("900 marathon"); mins != 720 || note != "marathon" {
		t.Fatalf("cap got (%d, %q)", mins, note)
	}
	if mins, note := ParseCheckinArgs("read raft"); mins != 30 || note != "read raft" {
		t.Fatalf("default got (%d, %q)", mins, note)
	}

	ch, _, err := ExtractInboundMessage("feishu", []byte(`{"type":"url_verification","challenge":"abc123"}`))
	if err != nil || ch != "abc123" {
		t.Fatalf("feishu challenge got (%q, %v)", ch, err)
	}
	_, txt, err := ExtractInboundMessage("feishu", []byte(`{"event":{"message":{"content":"{\"text\":\"/search k8s\"}"}}}`))
	if err != nil || txt != "/search k8s" {
		t.Fatalf("feishu event got (%q, %v)", txt, err)
	}
	_, txt, err = ExtractInboundMessage("wecom", []byte(`{"text":{"content":"/ask oom"}}`))
	if err != nil || txt != "/ask oom" {
		t.Fatalf("wecom got (%q, %v)", txt, err)
	}
	_, txt, err = ExtractInboundMessage("discord", []byte(`{"content":"/checkin 20m docs"}`))
	if err != nil || txt != "/checkin 20m docs" {
		t.Fatalf("discord got (%q, %v)", txt, err)
	}
}
