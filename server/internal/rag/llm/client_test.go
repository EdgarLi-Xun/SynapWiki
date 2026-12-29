// 本文件测试大模型客户端。
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestEmbedOpenAIBatchesAndRedactsKey 验证 Embed Open AI Batches And Redacts Key。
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

// TestEmbedOllamaNativeAndErrorSanitized 验证 Embed Ollama Native And Error Sanitized。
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

// TestChatStreamAndRerank 验证 Chat Stream And Rerank。
func TestChatStreamAndRerank(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hello \"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"SynapWiki\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":5}}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		case "/v1/rerank":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"index": 1, "relevance_score": 0.91},
					{"index": 0, "relevance_score": 0.22},
				},
			})
		}
	}))
	defer srv.Close()

	client := NewClient(5 * time.Second)
	var out strings.Builder
	usage, err := client.ChatStream(context.Background(), Endpoint{
		Provider:        "openai",
		BaseURL:         srv.URL + "/v1",
		ModelIdentifier: "gpt-4o-mini",
	}, []Message{{Role: "user", Content: "hi"}}, 64, func(delta string) error {
		out.WriteString(delta)
		return nil
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if out.String() != "Hello SynapWiki" || usage.PromptTokens != 12 || usage.CompletionTokens != 5 {
		t.Fatalf("out=%q usage=%+v", out.String(), usage)
	}

	items, err := client.Rerank(context.Background(), Endpoint{
		Provider:        "siliconflow",
		BaseURL:         srv.URL + "/v1",
		ModelIdentifier: "bge-reranker-v2-m3",
	}, "err", []string{"a", "b"}, 2)
	if err != nil || len(items) != 2 || items[0].Index != 1 || items[0].Score < 0.9 {
		t.Fatalf("rerank: %+v err=%v", items, err)
	}
}

// TestChatStreamReasoningCutoffAndErrors 验证 Chat Stream Reasoning Cutoff And Errors。
func TestChatStreamReasoningCutoffAndErrors(t *testing.T) {
	t.Run("openai reasoning exhausts max_tokens", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking...\"},\"finish_reason\":\"length\"}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":257,\"completion_tokens\":1024}}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer srv.Close()

		client := NewClient(5 * time.Second)
		usage, err := client.ChatStream(context.Background(), Endpoint{
			Provider:        "openai",
			BaseURL:         srv.URL + "/v1",
			ModelIdentifier: "MiniMax-M4",
		}, []Message{{Role: "user", Content: "quiz"}}, 1024, func(string) error { return nil })
		if !errors.Is(err, ErrReasoningCutoff) {
			t.Fatalf("expected ErrReasoningCutoff, got %v", err)
		}
		if usage.CompletionTokens != 1024 || usage.PromptTokens != 257 {
			t.Fatalf("unexpected usage: %+v", usage)
		}
	})

	t.Run("openai sse inline error redacts api key", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"error\":{\"message\":\"rate limit for sk-secret-abc\"}}\n\n"))
		}))
		defer srv.Close()

		client := NewClient(5 * time.Second)
		_, err := client.ChatStream(context.Background(), Endpoint{
			Provider:        "openai",
			BaseURL:         srv.URL + "/v1",
			ModelIdentifier: "MiniMax-M4",
			APIKey:          "sk-secret-abc",
		}, []Message{{Role: "user", Content: "quiz"}}, 4096, func(string) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "upstream stream error") || strings.Contains(err.Error(), "sk-secret-abc") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("ollama thinking without content and inline error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/chat":
				_, _ = w.Write([]byte("{\"message\":{\"thinking\":\"step 1\"},\"done\":false}\n"))
				_, _ = w.Write([]byte("{\"message\":{\"content\":\"\"},\"done_reason\":\"length\",\"done\":true,\"prompt_eval_count\":10,\"eval_count\":50}\n"))
			}
		}))
		defer srv.Close()

		client := NewClient(5 * time.Second)
		_, err := client.ChatStream(context.Background(), Endpoint{
			Provider:        "ollama",
			BaseURL:         srv.URL,
			ModelIdentifier: "qwen3:8b",
			IsLocal:         true,
		}, []Message{{Role: "user", Content: "quiz"}}, 1024, func(string) error { return nil })
		if !errors.Is(err, ErrReasoningCutoff) {
			t.Fatalf("expected ErrReasoningCutoff for ollama, got %v", err)
		}
	})

	t.Run("openai reasoning followed by content succeeds", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"plan\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"1. Q1\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer srv.Close()

		client := NewClient(5 * time.Second)
		var out strings.Builder
		_, err := client.ChatStream(context.Background(), Endpoint{
			Provider:        "openai",
			BaseURL:         srv.URL + "/v1",
			ModelIdentifier: "MiniMax-M4",
		}, []Message{{Role: "user", Content: "quiz"}}, 4096, func(delta string) error {
			out.WriteString(delta)
			return nil
		})
		if err != nil || out.String() != "1. Q1" {
			t.Fatalf("out=%q err=%v", out.String(), err)
		}
	})

	t.Run("openai non-sse json error body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{\"error\":{\"message\":\"quota exceeded\"}}\n"))
		}))
		defer srv.Close()

		client := NewClient(5 * time.Second)
		_, err := client.ChatStream(context.Background(), Endpoint{
			Provider:        "openai",
			BaseURL:         srv.URL + "/v1",
			ModelIdentifier: "MiniMax-M4",
		}, []Message{{Role: "user", Content: "quiz"}}, 4096, func(string) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "quota exceeded") {
			t.Fatalf("expected quota exceeded error, got %v", err)
		}
	})
}

// TestChatStreamReasoningEffortAndMaxTokens 验证 Chat Stream Reasoning Effort And Max Tokens。
func TestChatStreamReasoningEffortAndMaxTokens(t *testing.T) {
	captureBody := func(t *testing.T, ep Endpoint, fallbackMax int) map[string]any {
		t.Helper()
		var captured map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				t.Errorf("decode req: %v", err)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer srv.Close()

		ep.BaseURL = srv.URL + "/v1"
		client := NewClient(5 * time.Second)
		if _, err := client.ChatStream(context.Background(), ep, []Message{{Role: "user", Content: "hi"}}, fallbackMax, func(string) error { return nil }); err != nil {
			t.Fatalf("ChatStream: %v", err)
		}
		return captured
	}

	t.Run("minimax-m4 defaults", func(t *testing.T) {
		body := captureBody(t, Endpoint{Provider: "openai", ModelIdentifier: "MiniMax-M4"}, 4096)
		if body["max_tokens"] != float64(16384) || body["reasoning_effort"] != "low" {
			t.Fatalf("unexpected defaults: %+v", body)
		}
	})

	t.Run("minimax-m4 respects explicit extra config", func(t *testing.T) {
		body := captureBody(t, Endpoint{
			Provider:        "openai",
			ModelIdentifier: "MiniMax-M4-Highspeed",
			ReasoningEffort: "medium",
			MaxTokens:       8192,
		}, 4096)
		if body["max_tokens"] != float64(8192) || body["reasoning_effort"] != "medium" {
			t.Fatalf("unexpected overrides: %+v", body)
		}
	})

	t.Run("standard model omits reasoning_effort when unset", func(t *testing.T) {
		body := captureBody(t, Endpoint{Provider: "openai", ModelIdentifier: "gpt-4o-mini"}, 4096)
		if body["max_tokens"] != float64(4096) {
			t.Fatalf("unexpected max_tokens: %+v", body)
		}
		if _, exists := body["reasoning_effort"]; exists {
			t.Fatalf("reasoning_effort must be omitted for non-reasoning default: %+v", body)
		}
	})
}

// TestEmbedHTTP200ErrorAndEmptyDiagnostics 验证 HTTP 200 错误体或空向量响应能输出可读脱敏诊断。
func TestEmbedHTTP200ErrorAndEmptyDiagnostics(t *testing.T) {
	t.Run("minimax base_resp error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"base_resp":{"status_code":2013,"status_msg":"invalid model for sk-secret-mm"}}`))
		}))
		defer srv.Close()

		client := NewClient(5 * time.Second)
		_, err := client.Embed(context.Background(), Endpoint{
			Provider:        "minimax",
			BaseURL:         srv.URL + "/v1",
			ModelIdentifier: "MiniMax-M4",
			APIKey:          "sk-secret-mm",
		}, []string{"a", "b"})
		if err == nil || !strings.Contains(err.Error(), "status_code=2013") || !strings.Contains(err.Error(), "invalid model") || strings.Contains(err.Error(), "sk-secret-mm") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("openai inline error redacts key", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"error":{"message":"bad key sk-secret-oa"}}`))
		}))
		defer srv.Close()

		client := NewClient(5 * time.Second)
		_, err := client.Embed(context.Background(), Endpoint{
			Provider:        "openai",
			BaseURL:         srv.URL + "/v1",
			ModelIdentifier: "text-embedding-3-small",
			APIKey:          "sk-secret-oa",
		}, []string{"a"})
		if err == nil || !strings.Contains(err.Error(), "bad key") || strings.Contains(err.Error(), "sk-secret-oa") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("empty data includes response snippet", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[],"note":"empty"}`))
		}))
		defer srv.Close()

		client := NewClient(5 * time.Second)
		_, err := client.Embed(context.Background(), Endpoint{
			Provider:        "custom",
			BaseURL:         srv.URL + "/v1",
			ModelIdentifier: "m1",
		}, []string{"a", "b"})
		if err == nil || !strings.Contains(err.Error(), "got 0, want 2") || !strings.Contains(err.Error(), `"note":"empty"`) {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("ollama empty embeddings includes response snippet", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"embeddings":[],"detail":"no model"}`))
		}))
		defer srv.Close()

		client := NewClient(5 * time.Second)
		_, err := client.Embed(context.Background(), Endpoint{
			Provider:        "ollama",
			BaseURL:         srv.URL,
			ModelIdentifier: "bge-m3",
			IsLocal:         true,
		}, []string{"a"})
		if err == nil || !strings.Contains(err.Error(), "got 0, want 1") || !strings.Contains(err.Error(), `"detail":"no model"`) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
