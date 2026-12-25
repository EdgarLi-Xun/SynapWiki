package bot

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestParseCommandAndFailClosed(t *testing.T) {
	if c, a := ParseCommand("/search pgvector"); c != "search" || a != "pgvector" {
		t.Fatalf("got %q %q", c, a)
	}
	if c, a := ParseCommand("/checkin read raft"); c != "checkin" || a != "read raft" {
		t.Fatalf("got %q %q", c, a)
	}
	if c, a := ParseCommand("ERR_CONN_RESET"); c != "search" || a != "ERR_CONN_RESET" {
		t.Fatalf("got %q %q", c, a)
	}

	h := NewHandler(nil, nil)
	r := chi.NewRouter()
	r.Post("/bots/{provider}", h.Webhook)
	req := httptest.NewRequest(http.MethodPost, "/bots/feishu", strings.NewReader(`{"text":"/search x"}`))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unconfigured bot status = %d, want 403", rec.Code)
	}
}
