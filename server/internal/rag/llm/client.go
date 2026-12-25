package llm

import (
	"bufio"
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

// Message 描述一条对话消息。
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatUsage 记录单次流式生成的 Token 消耗。
type ChatUsage struct {
	PromptTokens     int
	CompletionTokens int
}

// RerankItem 表示重排返回的单条得分。
type RerankItem struct {
	Index int
	Score float64
}

var (
	// ErrEmptyContent 表示模型流正常结束但未产出任何正文 content。
	ErrEmptyContent = errors.New("model returned empty content")
	// ErrReasoningCutoff 表示模型思考内容耗尽 max_tokens 上限，未产出正文 content。
	ErrReasoningCutoff = errors.New("model reasoning exhausted max_tokens without producing content")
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
	ReasoningEffort string
	MaxTokens       int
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
	_, err := c.Rerank(ctx, ep, "ping", []string{"ping document"}, 1)
	return time.Since(start).Milliseconds(), err
}

// Rerank 调用兼容 /rerank 协议的模型对候选片段精排。
func (c *Client) Rerank(ctx context.Context, ep Endpoint, query string, docs []string, topN int) ([]RerankItem, error) {
	if len(docs) == 0 {
		return []RerankItem{}, nil
	}
	if topN <= 0 || topN > len(docs) {
		topN = len(docs)
	}
	base := NormalizeBaseURL(ep.BaseURL)
	var resp struct {
		Results []struct {
			Index          int     `json:"index"`
			RelevanceScore float64 `json:"relevance_score"`
			Score          float64 `json:"score"`
		} `json:"results"`
	}
	if err := c.postJSONWithRetry(ctx, base+"/rerank", ep.APIKey, map[string]any{
		"model":     ep.ModelIdentifier,
		"query":     query,
		"documents": docs,
		"top_n":     topN,
	}, &resp); err != nil {
		return nil, err
	}
	out := make([]RerankItem, 0, len(resp.Results))
	for _, r := range resp.Results {
		score := r.RelevanceScore
		if score == 0 && r.Score != 0 {
			score = r.Score
		}
		out = append(out, RerankItem{Index: r.Index, Score: score})
	}
	return out, nil
}

// ChatStream 流式调用 OpenAI /chat/completions 或 Ollama /api/chat，绑定 ctx 支持即时取消。
func (c *Client) ChatStream(ctx context.Context, ep Endpoint, messages []Message, maxTokens int, onDelta func(string) error) (ChatUsage, error) {
	base := NormalizeBaseURL(ep.BaseURL)
	var (
		url     string
		payload map[string]any
		native  = isOllamaNative(ep)
	)
	effectiveMaxTokens, reasoningEffort := resolveChatStreamParams(ep, maxTokens)
	if native {
		url = base + "/api/chat"
		payload = map[string]any{
			"model":    ep.ModelIdentifier,
			"stream":   true,
			"messages": messages,
		}
	} else {
		url = base + "/chat/completions"
		if !strings.HasSuffix(base, "/v1") && strings.EqualFold(ep.Provider, "openai") {
			url = base + "/v1/chat/completions"
		}
		payload = map[string]any{
			"model":          ep.ModelIdentifier,
			"stream":         true,
			"stream_options": map[string]any{"include_usage": true},
			"messages":       messages,
		}
		if effectiveMaxTokens > 0 {
			payload["max_tokens"] = effectiveMaxTokens
		}
		if reasoningEffort != "" {
			payload["reasoning_effort"] = reasoningEffort
		}
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return ChatUsage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return ChatUsage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(ep.APIKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ep.APIKey))
	}

	// 流式响应使用无总超时的 Transport 客户端，由 request ctx 控制生命周期与断连取消。
	streamClient := &http.Client{Transport: c.httpClient.Transport}
	resp, err := streamClient.Do(req)
	if err != nil {
		return ChatUsage{}, sanitizeErr(err, ep.APIKey)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return ChatUsage{}, fmt.Errorf("upstream status %d: %s", resp.StatusCode, sanitizeSnippet(string(data), ep.APIKey))
	}

	var (
		usage        ChatUsage
		contentBytes int
		sawReasoning bool
		finishReason string
		rawError     string
	)
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	if native {
		for scanner.Scan() {
			if err := ctx.Err(); err != nil {
				return usage, err
			}
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			var chunk struct {
				Message struct {
					Content  string `json:"content"`
					Thinking string `json:"thinking"`
				} `json:"message"`
				Error           json.RawMessage `json:"error"`
				DoneReason      string          `json:"done_reason"`
				PromptEvalCount int             `json:"prompt_eval_count"`
				EvalCount       int             `json:"eval_count"`
				Done            bool            `json:"done"`
			}
			if err := json.Unmarshal(line, &chunk); err != nil {
				continue
			}
			if errMsg := parseStreamError(chunk.Error); errMsg != "" {
				return usage, fmt.Errorf("upstream stream error: %s", sanitizeSnippet(errMsg, ep.APIKey))
			}
			if chunk.Message.Thinking != "" {
				sawReasoning = true
			}
			if chunk.Message.Content != "" && onDelta != nil {
				contentBytes += len(chunk.Message.Content)
				if err := onDelta(chunk.Message.Content); err != nil {
					return usage, err
				}
			}
			if chunk.DoneReason != "" {
				finishReason = chunk.DoneReason
			}
			if chunk.Done {
				usage.PromptTokens = chunk.PromptEvalCount
				usage.CompletionTokens = chunk.EvalCount
				break
			}
		}
		if err := sanitizeErr(scanner.Err(), ep.APIKey); err != nil {
			return usage, err
		}
		return usage, validateStreamResult(contentBytes, sawReasoning, finishReason, effectiveMaxTokens, usage)
	}

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return usage, err
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			if rawError == "" && strings.HasPrefix(line, "{") {
				var errPayload struct {
					Error json.RawMessage `json:"error"`
				}
				if err := json.Unmarshal([]byte(line), &errPayload); err == nil {
					rawError = parseStreamError(errPayload.Error)
				}
			}
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					Reasoning        string `json:"reasoning"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Error json.RawMessage `json:"error"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if errMsg := parseStreamError(chunk.Error); errMsg != "" {
			return usage, fmt.Errorf("upstream stream error: %s", sanitizeSnippet(errMsg, ep.APIKey))
		}
		if chunk.Usage != nil {
			usage.PromptTokens = chunk.Usage.PromptTokens
			usage.CompletionTokens = chunk.Usage.CompletionTokens
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.ReasoningContent != "" || ch.Delta.Reasoning != "" {
				sawReasoning = true
			}
			if ch.FinishReason != "" {
				finishReason = ch.FinishReason
			}
			if ch.Delta.Content != "" && onDelta != nil {
				contentBytes += len(ch.Delta.Content)
				if err := onDelta(ch.Delta.Content); err != nil {
					return usage, err
				}
			}
		}
	}
	if err := sanitizeErr(scanner.Err(), ep.APIKey); err != nil {
		return usage, err
	}
	if rawError != "" && contentBytes == 0 {
		return usage, fmt.Errorf("upstream stream error: %s", sanitizeSnippet(rawError, ep.APIKey))
	}
	return usage, validateStreamResult(contentBytes, sawReasoning, finishReason, effectiveMaxTokens, usage)
}

func isMiniMaxM4(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "minimax-m4")
}

func resolveChatStreamParams(ep Endpoint, fallbackMaxTokens int) (int, string) {
	effectiveMax := fallbackMaxTokens
	if ep.MaxTokens > 0 {
		effectiveMax = ep.MaxTokens
	}
	effort := strings.TrimSpace(ep.ReasoningEffort)
	if isMiniMaxM4(ep.ModelIdentifier) {
		if ep.MaxTokens <= 0 && effectiveMax < 16384 {
			effectiveMax = 16384
		}
		if effort == "" {
			effort = "low"
		}
	}
	return effectiveMax, effort
}

func parseStreamError(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var msg string
	if err := json.Unmarshal(trimmed, &msg); err == nil {
		return strings.TrimSpace(msg)
	}
	var obj struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	}
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		if m := strings.TrimSpace(obj.Message); m != "" {
			return m
		}
		if t := strings.TrimSpace(obj.Type); t != "" {
			return t
		}
	}
	return string(trimmed)
}

func validateStreamResult(contentBytes int, sawReasoning bool, finishReason string, maxTokens int, usage ChatUsage) error {
	if contentBytes > 0 {
		return nil
	}
	if finishReason == "length" || (maxTokens > 0 && usage.CompletionTokens >= maxTokens) {
		if sawReasoning {
			return fmt.Errorf("%w (max_tokens=%d, completion_tokens=%d)", ErrReasoningCutoff, maxTokens, usage.CompletionTokens)
		}
		return fmt.Errorf("%w: finish_reason=length without content (max_tokens=%d, completion_tokens=%d)", ErrEmptyContent, maxTokens, usage.CompletionTokens)
	}
	if sawReasoning {
		return fmt.Errorf("%w: reasoning content received without final content", ErrEmptyContent)
	}
	return nil
}
