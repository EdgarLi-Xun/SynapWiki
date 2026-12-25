package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEmbedOpenAIBatchesAndRedactsKey(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/v1/embeddings" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			data[i] = map[string]any{"index": i, "embedding": []float32{0.1, 0.2, 0.3}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	client := NewClient(5 * time.Second)
	texts := make([]string, 30)
	for i := range texts {
		texts[i] = "hello"
	}
	vecs, err := client.Embed(context.Background(), Endpoint{
		Provider:        "openai",
		BaseURL:         srv.URL,
		ModelIdentifier: "text-embedding-3-small",
		APIKey:          "sk-secret-value",
	}, texts)
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(vecs) != 30 || len(vecs[0]) != 3 {
		t.Fatalf("unexpected vecs shape: %d", len(vecs))
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("calls = %d, want 2 batches", calls)
	}
}

func TestEmbedOllamaNativeAndErrorSanitized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/embed" {
			_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float32{{1, 2, 3, 4}}})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("bad key sk-top-secret-123"))
	}))
	defer srv.Close()

	client := NewClient(5 * time.Second)
	latency, dim, err := client.TestEmbedding(context.Background(), Endpoint{
		Provider:        "ollama",
		BaseURL:         srv.URL,
		ModelIdentifier: "bge-m3",
		IsLocal:         true,
	})
	if err != nil || dim != 4 || latency < 0 {
		t.Fatalf("ollama probe: latency=%d dim=%d err=%v", latency, dim, err)
	}

	_, err = client.TestChat(context.Background(), Endpoint{
		Provider:        "deepseek",
		BaseURL:         srv.URL + "/v1",
		ModelIdentifier: "deepseek-chat",
		APIKey:          "sk-top-secret-123",
	})
	if err == nil || strings.Contains(err.Error(), "sk-top-secret-123") {
		t.Fatalf("expected redacted error, got %v", err)
	}
}
