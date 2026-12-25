package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultEmbedBatchSize = 24
	defaultMaxRetries     = 3
	maxErrorBodyBytes     = 512
)

// Endpoint 描述调用上游模型所需的解密配置，禁止直接序列化对外返回。
type Endpoint struct {
	Provider        string
	BaseURL         string
	ModelIdentifier string
	APIKey          string
	ModelType       string
	IsLocal         bool
}

// Client 是统一的 OpenAI-Compatible 与 Ollama HTTP 客户端。
type Client struct {
	httpClient *http.Client
	maxRetries int
}

// NewClient 创建模型客户端。
func NewClient(timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{
		httpClient: &http.Client{Timeout: timeout},
		maxRetries: defaultMaxRetries,
	}
}

// NormalizeBaseURL 去除末尾斜杠。
func NormalizeBaseURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

func isOllamaNative(ep Endpoint) bool {
	base := strings.ToLower(NormalizeBaseURL(ep.BaseURL))
	return strings.EqualFold(ep.Provider, "ollama") && !strings.HasSuffix(base, "/v1")
}

func (c *Client) postJSONWithRetry(ctx context.Context, url, apiKey string, body any, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < c.maxRetries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(1<<uint(attempt-1)) * 300 * time.Millisecond
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if strings.TrimSpace(apiKey) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = sanitizeErr(err, apiKey)
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = sanitizeErr(readErr, apiKey)
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if out == nil {
				return nil
			}
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("decode model response: %w", err)
			}
			return nil
		}
		msg := sanitizeSnippet(string(data), apiKey)
		lastErr = fmt.Errorf("upstream status %d: %s", resp.StatusCode, msg)
		if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			return lastErr
		}
	}
	return lastErr
}

func sanitizeSnippet(raw, apiKey string) string {
	s := strings.TrimSpace(raw)
	if apiKey != "" {
		s = strings.ReplaceAll(s, apiKey, "[REDACTED]")
	}
	if len(s) > maxErrorBodyBytes {
		s = s[:maxErrorBodyBytes]
	}
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return s
}

func sanitizeErr(err error, apiKey string) error {
	if err == nil {
		return nil
	}
	if apiKey == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), apiKey, "[REDACTED]"))
}

// Embed 批量生成文本向量（按 24 条分批，自动兼容 OpenAI /v1/embeddings 与 Ollama /api/embed）。
func (c *Client) Embed(ctx context.Context, ep Endpoint, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return [][]float32{}, nil
	}
	results := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += defaultEmbedBatchSize {
		end := start + defaultEmbedBatchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch, err := c.embedBatch(ctx, ep, texts[start:end])
		if err != nil {
			return nil, err
		}
		if len(batch) != end-start {
			return nil, fmt.Errorf("embedding count mismatch: got %d, want %d", len(batch), end-start)
		}
		results = append(results, batch...)
	}
	return results, nil
}

func (c *Client) embedBatch(ctx context.Context, ep Endpoint, texts []string) ([][]float32, error) {
	base := NormalizeBaseURL(ep.BaseURL)
	if isOllamaNative(ep) {
		var resp struct {
			Embeddings [][]float32 `json:"embeddings"`
		}
		err := c.postJSONWithRetry(ctx, base+"/api/embed", ep.APIKey, map[string]any{
			"model": ep.ModelIdentifier,
			"input": texts,
		}, &resp)
		if err != nil {
			return nil, err
		}
		return resp.Embeddings, nil
	}

	url := base + "/embeddings"
	if !strings.HasSuffix(base, "/v1") && strings.EqualFold(ep.Provider, "openai") {
		url = base + "/v1/embeddings"
	}
	var resp struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	err := c.postJSONWithRetry(ctx, url, ep.APIKey, map[string]any{
		"model": ep.ModelIdentifier,
		"input": texts,
	}, &resp)
	if err != nil {
		return nil, err
	}
	out := make([][]float32, len(resp.Data))
	for i, item := range resp.Data {
		idx := item.Index
		if idx < 0 || idx >= len(out) {
			idx = i
		}
		out[idx] = item.Embedding
	}
	return out, nil
}

// TestEmbedding 发起单条向量请求探测连通性与向量维度。
func (c *Client) TestEmbedding(ctx context.Context, ep Endpoint) (int64, int, error) {
	start := time.Now()
	vecs, err := c.Embed(ctx, ep, []string{"synapwiki connectivity probe"})
	if err != nil {
		return 0, 0, err
	}
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return 0, 0, fmt.Errorf("empty embedding returned")
	}
	return time.Since(start).Milliseconds(), len(vecs[0]), nil
}

// TestChat 发起最小 Token 聊天请求探测连通性。
func (c *Client) TestChat(ctx context.Context, ep Endpoint) (int64, error) {
	start := time.Now()
	base := NormalizeBaseURL(ep.BaseURL)
	if isOllamaNative(ep) {
		var resp map[string]any
		err := c.postJSONWithRetry(ctx, base+"/api/chat", ep.APIKey, map[string]any{
			"model":    ep.ModelIdentifier,
			"stream":   false,
			"messages": []map[string]string{{"role": "user", "content": "ping"}},
		}, &resp)
		return time.Since(start).Milliseconds(), err
	}
	url := base + "/chat/completions"
	if !strings.HasSuffix(base, "/v1") && strings.EqualFold(ep.Provider, "openai") {
		url = base + "/v1/chat/completions"
	}
	var resp map[string]any
	err := c.postJSONWithRetry(ctx, url, ep.APIKey, map[string]any{
		"model":      ep.ModelIdentifier,
		"max_tokens": 4,
		"stream":     false,
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
	}, &resp)
	return time.Since(start).Milliseconds(), err
}

// TestRerank 探测兼容 /rerank 协议的重排模型。
func (c *Client) TestRerank(ctx context.Context, ep Endpoint) (int64, error) {
	start := time.Now()
	base := NormalizeBaseURL(ep.BaseURL)
	url := base + "/rerank"
	var resp map[string]any
	err := c.postJSONWithRetry(ctx, url, ep.APIKey, map[string]any{
		"model":     ep.ModelIdentifier,
		"query":     "ping",
		"documents": []string{"ping document"},
		"top_n":     1,
	}, &resp)
	return time.Since(start).Milliseconds(), err
}
