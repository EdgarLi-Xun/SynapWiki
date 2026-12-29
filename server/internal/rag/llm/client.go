// Package llm 提供统一的 OpenAI-Compatible 与 Ollama 大模型 HTTP 客户端封装，
// 支持向量化、重排、连通性探测与流式对话。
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
	// Role 为消息角色标识（如 system、user、assistant）。
	Role string `json:"role"`
	// Content 为消息正文内容。
	Content string `json:"content"`
}

// ChatUsage 记录单次流式生成的 Token 消耗。
type ChatUsage struct {
	// PromptTokens 为输入提示词消耗的 Token 数量。
	PromptTokens int
	// CompletionTokens 为模型生成内容消耗的 Token 数量。
	CompletionTokens int
}

// RerankItem 表示重排返回的单条得分。
type RerankItem struct {
	// Index 为候选文档在请求切片中的原始下标。
	Index int
	// Score 为重排模型计算的相关性得分。
	Score float64
}

// 流式对话结束校验相关的哨兵错误。
var (
	// ErrEmptyContent 表示模型流正常结束但未产出任何正文 content。
	ErrEmptyContent = errors.New("model returned empty content")
	// ErrReasoningCutoff 表示模型思考内容耗尽 max_tokens 上限，未产出正文 content。
	ErrReasoningCutoff = errors.New("model reasoning exhausted max_tokens without producing content")
)

// 客户端默认批处理、重试与错误截断参数。
const (
	// defaultEmbedBatchSize 为单次向量化请求的默认分批条数。
	defaultEmbedBatchSize = 24
	// defaultMaxRetries 为可重试 HTTP JSON 请求的最大尝试次数。
	defaultMaxRetries = 3
	// maxErrorBodyBytes 为上游错误响应体摘要保留的最大字节数。
	maxErrorBodyBytes = 512
)

// Endpoint 描述调用上游模型所需的解密配置，禁止直接序列化对外返回。
type Endpoint struct {
	// Provider 为模型供应商标识（如 openai、ollama 或兼容服务名称）。
	Provider string
	// BaseURL 为上游模型服务的基础地址。
	BaseURL string
	// ModelIdentifier 为上游模型的唯一标识名称。
	ModelIdentifier string
	// APIKey 为解密后的上游鉴权密钥，为空表示不附加 Bearer 头。
	APIKey string
	// ModelType 为模型能力类型（如 chat、embedding、rerank）。
	ModelType string
	// IsLocal 标识是否为本地部署模型。
	IsLocal bool
	// ReasoningEffort 为推理强度参数（为空表示不向请求体写入）。
	ReasoningEffort string
	// MaxTokens 为最大输出 Token 数上限，小于等于 0 表示使用调用方回退值或上游默认。
	MaxTokens int
}

// Client 是统一的 OpenAI-Compatible 与 Ollama HTTP 客户端。
type Client struct {
	// httpClient 用于非流式 HTTP 请求，并向流式客户端复用底层 Transport。
	httpClient *http.Client
	// maxRetries 为可重试请求的最大尝试次数。
	maxRetries int
}

// NewClient 创建模型客户端。
func NewClient(timeout time.Duration) *Client {
	// 非法或零超时时回退为 30 秒默认超时。
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	// 初始化底层 HTTP 客户端及默认最大重试次数。
	return &Client{
		httpClient: &http.Client{Timeout: timeout},
		maxRetries: defaultMaxRetries,
	}
}

// NormalizeBaseURL 去除末尾斜杠。
func NormalizeBaseURL(raw string) string {
	// 先去首尾空白，再裁掉末尾连续斜杠。
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

// isOllamaNative 判断当前端点是否应走 Ollama 原生接口协议（而非 OpenAI 兼容 /v1 路径）。
func isOllamaNative(ep Endpoint) bool {
	// 规整并转小写，便于稳定判断路径后缀。
	base := strings.ToLower(NormalizeBaseURL(ep.BaseURL))
	// 供应商为 ollama（忽略大小写）且未以 /v1 结尾时走原生接口。
	return strings.EqualFold(ep.Provider, "ollama") && !strings.HasSuffix(base, "/v1")
}

// postJSONWithRetry 发送 JSON POST 请求，并在网络错误、429 或 5xx 响应下按指数退避重试。
func (c *Client) postJSONWithRetry(ctx context.Context, url, apiKey string, body any, out any) error {
	// 发送请求并获取原始响应体字节。
	data, err := c.postJSONRawWithRetry(ctx, url, apiKey, body)
	if err != nil {
		return err
	}
	// 调用方不关心响应体时直接返回成功。
	if out == nil {
		return nil
	}
	// 将响应 JSON 解码到目标对象。
	if err := json.Unmarshal(data, out); err != nil {
		// 包装解码错误并返回，不重试。
		return fmt.Errorf("decode model response: %w", err)
	}
	// 解码成功返回 nil。
	return nil
}

// postJSONRawWithRetry 发送 JSON POST 请求并返回 2xx 原始响应体，网络错误、429 或 5xx 按指数退避重试。
func (c *Client) postJSONRawWithRetry(ctx context.Context, url, apiKey string, body any) ([]byte, error) {
	// 将请求体序列化为 JSON。
	payload, err := json.Marshal(body)
	if err != nil {
		// 序列化失败属于不可重试错误，直接返回。
		return nil, err
	}
	// 保存最后一次失败原因，供重试耗尽后返回。
	var lastErr error
	// 最多执行 c.maxRetries 次尝试。
	for attempt := 0; attempt < c.maxRetries; attempt++ {
		// 从第二次尝试起执行指数退避等待。
		if attempt > 0 {
			// 计算退避时长：300ms * 2^(attempt-1)。
			backoff := time.Duration(1<<uint(attempt-1)) * 300 * time.Millisecond
			// 退避期间同时监听上下文取消信号。
			select {
			case <-ctx.Done():
				// 上下文已取消或超时，立即中止重试。
				return nil, ctx.Err()
			case <-time.After(backoff):
				// 等待结束，继续下一次尝试。
			}
		}
		// 构造绑定上下文的 HTTP POST 请求，每次尝试重置 Reader。
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			// 请求构造失败（如 URL 非法），直接返回。
			return nil, err
		}
		// 设置 JSON 请求体内容类型头。
		req.Header.Set("Content-Type", "application/json")
		// 存在非空 API Key 时附加 Bearer 鉴权头。
		if strings.TrimSpace(apiKey) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		}
		// 发起 HTTP 请求。
		resp, err := c.httpClient.Do(req)
		if err != nil {
			// 网络或传输层错误先脱敏再记录，然后进入下次重试。
			lastErr = sanitizeErr(err, apiKey)
			continue
		}
		// 限制最多读取 8 MiB 响应体，防止异常响应占满内存。
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		// 无论读取成功与否立即关闭响应体，释放连接。
		_ = resp.Body.Close()
		if readErr != nil {
			// 读取响应体失败先脱敏再记录，然后继续重试。
			lastErr = sanitizeErr(readErr, apiKey)
			continue
		}
		// 处理 2xx 成功状态码并直接返回原始响应体。
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return data, nil
		}
		// 对非 2xx 响应体做脱敏、截断和单行化处理。
		msg := sanitizeSnippet(string(data), apiKey)
		// 记录包含 HTTP 状态码与脱敏摘要的错误。
		lastErr = fmt.Errorf("upstream status %d: %s", resp.StatusCode, msg)
		// 非 5xx 且非 429 的客户端错误不重试，立即返回。
		if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			return nil, lastErr
		}
	}
	// 所有重试均失败，返回最后一次错误。
	return nil, lastErr
}

// extractUpstreamError 从 HTTP 200 JSON 响应体中提取常见业务错误字段（error 或 MiniMax base_resp）。
func extractUpstreamError(raw []byte) string {
	var payload struct {
		// Error 兼容 OpenAI/Ollama/中转站常见的 error 字段。
		Error json.RawMessage `json:"error"`
		// BaseResp 兼容 MiniMax 等返回 HTTP 200 + base_resp.status_code 的接口。
		BaseResp *struct {
			// StatusCode 为 0 表示成功，非 0 表示业务错误码。
			StatusCode int `json:"status_code"`
			// StatusMsg 为可读错误描述。
			StatusMsg string `json:"status_msg"`
		} `json:"base_resp"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	if errMsg := parseStreamError(payload.Error); errMsg != "" {
		return errMsg
	}
	if payload.BaseResp != nil && payload.BaseResp.StatusCode != 0 {
		msg := strings.TrimSpace(payload.BaseResp.StatusMsg)
		if msg != "" {
			return fmt.Sprintf("status_code=%d: %s", payload.BaseResp.StatusCode, msg)
		}
		return fmt.Sprintf("status_code=%d", payload.BaseResp.StatusCode)
	}
	return ""
}

// emptyEmbeddingError 构造向量接口返回 200 但无有效向量时的可读脱敏错误。
func emptyEmbeddingError(want int, data []byte, apiKey string) error {
	if errMsg := extractUpstreamError(data); errMsg != "" {
		return fmt.Errorf("embedding upstream error: %s", sanitizeSnippet(errMsg, apiKey))
	}
	return fmt.Errorf("embedding count mismatch: got 0, want %d (response: %s)", want, sanitizeSnippet(string(data), apiKey))
}

// sanitizeSnippet 对上游错误文本进行去空白、密钥脱敏、长度截断与单行化。
func sanitizeSnippet(raw, apiKey string) string {
	// 去除首尾空白字符。
	s := strings.TrimSpace(raw)
	// 若传入 API Key，将文本中出现的明文密钥替换为占位符。
	if apiKey != "" {
		s = strings.ReplaceAll(s, apiKey, "[REDACTED]")
	}
	// 超出摘要字节上限时执行截断。
	if len(s) > maxErrorBodyBytes {
		s = s[:maxErrorBodyBytes]
	}
	// 将换行符替换为空格，便于安全写入日志。
	s = strings.ReplaceAll(s, "\n", " ")
	// 将回车符替换为空格。
	s = strings.ReplaceAll(s, "\r", " ")
	// 返回处理后的错误摘要。
	return s
}

// sanitizeErr 对错误消息中的明文 API Key 进行脱敏替换。
func sanitizeErr(err error, apiKey string) error {
	// 空错误直接透传。
	if err == nil {
		return nil
	}
	// 未提供密钥时无需替换，保留原错误链。
	if apiKey == "" {
		return err
	}
	// 替换错误字符串中的明文密钥后生成新错误。
	return errors.New(strings.ReplaceAll(err.Error(), apiKey, "[REDACTED]"))
}

// Embed 批量生成文本向量（按 24 条分批，自动兼容 OpenAI /v1/embeddings 与 Ollama /api/embed）。
func (c *Client) Embed(ctx context.Context, ep Endpoint, texts []string) ([][]float32, error) {
	// 空输入直接返回空切片，避免无意义请求。
	if len(texts) == 0 {
		return [][]float32{}, nil
	}
	// 按输入条数预分配结果切片容量。
	results := make([][]float32, 0, len(texts))
	// 按 defaultEmbedBatchSize 步长切片分批请求。
	for start := 0; start < len(texts); start += defaultEmbedBatchSize {
		// 计算当前批次右边界。
		end := start + defaultEmbedBatchSize
		// 末批不超过总长度。
		if end > len(texts) {
			end = len(texts)
		}
		// 调用单批向量化方法。
		batch, err := c.embedBatch(ctx, ep, texts[start:end])
		if err != nil {
			// 任一批次失败即终止并返回错误。
			return nil, err
		}
		// 校验返回向量数量与本批输入条数一致。
		if len(batch) != end-start {
			return nil, fmt.Errorf("embedding count mismatch: got %d, want %d", len(batch), end-start)
		}
		// 追加本批结果到总切片。
		results = append(results, batch...)
	}
	// 返回按输入顺序对齐的全部向量。
	return results, nil
}

// embedBatch 发送单批文本向量化请求，兼容 Ollama 原生 /api/embed 与 OpenAI 兼容协议。
func (c *Client) embedBatch(ctx context.Context, ep Endpoint, texts []string) ([][]float32, error) {
	// 规整上游服务基础地址。
	base := NormalizeBaseURL(ep.BaseURL)
	// Ollama 原生协议分支。
	if isOllamaNative(ep) {
		// 定义 Ollama 原生向量响应结构。
		var resp struct {
			// Embeddings 为按输入顺序返回的二维向量数组。
			Embeddings [][]float32 `json:"embeddings"`
		}
		// 调用 /api/embed 接口生成向量并保留原始响应体以诊断空结果。
		data, err := c.postJSONRawWithRetry(ctx, base+"/api/embed", ep.APIKey, map[string]any{
			"model": ep.ModelIdentifier,
			"input": texts,
		})
		if err != nil {
			// 请求失败直接返回错误。
			return nil, err
		}
		if err := json.Unmarshal(data, &resp); err != nil {
			return nil, fmt.Errorf("decode model response: %w", err)
		}
		if len(resp.Embeddings) == 0 {
			return nil, emptyEmbeddingError(len(texts), data, ep.APIKey)
		}
		// 返回原生响应中的向量数组。
		return resp.Embeddings, nil
	}

	// 默认拼接 OpenAI 兼容的 /embeddings 路径。
	url := base + "/embeddings"
	// OpenAI 供应商且基础地址未含 /v1 后缀时自动补齐 /v1。
	if !strings.HasSuffix(base, "/v1") && strings.EqualFold(ep.Provider, "openai") {
		url = base + "/v1/embeddings"
	}
	// 定义 OpenAI 兼容向量响应结构。
	var resp struct {
		// Data 为带原始序号的向量条目列表。
		Data []struct {
			// Index 为对应输入文本的下标。
			Index int `json:"index"`
			// Embedding 为生成的浮点向量。
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	// 调用向量化接口并保留原始响应体以诊断 HTTP 200 错误或空结果。
	data, err := c.postJSONRawWithRetry(ctx, url, ep.APIKey, map[string]any{
		"model": ep.ModelIdentifier,
		"input": texts,
	})
	if err != nil {
		// 请求失败直接返回错误。
		return nil, err
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode model response: %w", err)
	}
	if len(resp.Data) == 0 {
		return nil, emptyEmbeddingError(len(texts), data, ep.APIKey)
	}
	// 预分配与返回条目等长的结果切片。
	out := make([][]float32, len(resp.Data))
	// 按响应中的 index 还原向量顺序。
	for i, item := range resp.Data {
		// 默认采用响应自带下标。
		idx := item.Index
		// 下标越界时回退为遍历位置 i，防止 panic。
		if idx < 0 || idx >= len(out) {
			idx = i
		}
		// 写入对应槽位。
		out[idx] = item.Embedding
	}
	// 返回重排后的向量切片。
	return out, nil
}

// TestEmbedding 发起单条向量请求探测连通性与向量维度。
func (c *Client) TestEmbedding(ctx context.Context, ep Endpoint) (int64, int, error) {
	// 记录探测开始时间。
	start := time.Now()
	// 发送固定探针文本请求单条向量。
	vecs, err := c.Embed(ctx, ep, []string{"synapwiki connectivity probe"})
	if err != nil {
		// 探测失败返回错误。
		return 0, 0, err
	}
	// 校验至少返回一条非空向量。
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return 0, 0, fmt.Errorf("empty embedding returned")
	}
	// 返回耗时毫秒数与向量维度。
	return time.Since(start).Milliseconds(), len(vecs[0]), nil
}

// TestChat 发起最小 Token 聊天请求探测连通性。
func (c *Client) TestChat(ctx context.Context, ep Endpoint) (int64, error) {
	// 记录探测开始时间。
	start := time.Now()
	// 规整上游服务基础地址。
	base := NormalizeBaseURL(ep.BaseURL)
	// Ollama 原生协议探测分支。
	if isOllamaNative(ep) {
		// 仅用于接收响应以校验 JSON 可解码。
		var resp map[string]any
		// 调用原生 /api/chat 关闭流式并发送最小 ping 消息。
		err := c.postJSONWithRetry(ctx, base+"/api/chat", ep.APIKey, map[string]any{
			"model":    ep.ModelIdentifier,
			"stream":   false,
			"messages": []map[string]string{{"role": "user", "content": "ping"}},
		}, &resp)
		// 返回耗时毫秒数与调用错误。
		return time.Since(start).Milliseconds(), err
	}
	// 默认拼接 OpenAI 兼容 /chat/completions 路径。
	url := base + "/chat/completions"
	// OpenAI 供应商且基础地址未含 /v1 后缀时自动补齐 /v1。
	if !strings.HasSuffix(base, "/v1") && strings.EqualFold(ep.Provider, "openai") {
		url = base + "/v1/chat/completions"
	}
	// 接收响应对象以验证返回格式合法。
	var resp map[string]any
	// 发送限制 max_tokens=4 的非流式 ping 请求。
	err := c.postJSONWithRetry(ctx, url, ep.APIKey, map[string]any{
		"model":      ep.ModelIdentifier,
		"max_tokens": 4,
		"stream":     false,
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
	}, &resp)
	// 返回耗时毫秒数与调用错误。
	return time.Since(start).Milliseconds(), err
}

// TestRerank 探测兼容 /rerank 协议的重排模型。
func (c *Client) TestRerank(ctx context.Context, ep Endpoint) (int64, error) {
	// 记录探测开始时间。
	start := time.Now()
	// 使用单条文档和 top_n=1 探测重排接口可用性。
	_, err := c.Rerank(ctx, ep, "ping", []string{"ping document"}, 1)
	// 返回耗时毫秒数与探测错误。
	return time.Since(start).Milliseconds(), err
}

// Rerank 调用兼容 /rerank 协议的模型对候选片段精排。
func (c *Client) Rerank(ctx context.Context, ep Endpoint, query string, docs []string, topN int) ([]RerankItem, error) {
	// 无候选文档时直接返回空结果。
	if len(docs) == 0 {
		return []RerankItem{}, nil
	}
	// 将非正数或越界的 topN 修正为文档总数。
	if topN <= 0 || topN > len(docs) {
		topN = len(docs)
	}
	// 规整上游服务基础地址。
	base := NormalizeBaseURL(ep.BaseURL)
	// 定义重排响应结构，兼容 relevance_score 与 score 两种字段命名。
	var resp struct {
		// Results 为模型返回的排序得分列表。
		Results []struct {
			// Index 为候选文档在请求列表中的下标。
			Index int `json:"index"`
			// RelevanceScore 为部分服务返回的相关性得分字段。
			RelevanceScore float64 `json:"relevance_score"`
			// Score 为兼容另一类服务返回的得分字段。
			Score float64 `json:"score"`
		} `json:"results"`
	}
	// 发送重排 POST 请求。
	if err := c.postJSONWithRetry(ctx, base+"/rerank", ep.APIKey, map[string]any{
		"model":     ep.ModelIdentifier,
		"query":     query,
		"documents": docs,
		"top_n":     topN,
	}, &resp); err != nil {
		// 请求失败直接返回错误。
		return nil, err
	}
	// 按响应条数预分配结果切片。
	out := make([]RerankItem, 0, len(resp.Results))
	// 归一化得分字段并组装返回列表。
	for _, r := range resp.Results {
		// 优先读取 relevance_score。
		score := r.RelevanceScore
		// 若 relevance_score 为 0 且 score 非 0，则回退使用 score。
		if score == 0 && r.Score != 0 {
			score = r.Score
		}
		// 追加归一化后的重排项。
		out = append(out, RerankItem{Index: r.Index, Score: score})
	}
	// 返回精排得分列表。
	return out, nil
}

// ChatStream 流式调用 OpenAI /chat/completions 或 Ollama /api/chat，绑定 ctx 支持即时取消。
func (c *Client) ChatStream(ctx context.Context, ep Endpoint, messages []Message, maxTokens int, onDelta func(string) error) (ChatUsage, error) {
	// 规整上游服务基础地址。
	base := NormalizeBaseURL(ep.BaseURL)
	var (
		// url 为最终请求的流式接口地址。
		url string
		// payload 为发往上游的 JSON 请求体。
		payload map[string]any
		// native 标识是否走 Ollama 原生 NDJSON 流式协议。
		native = isOllamaNative(ep)
	)
	// 解析最终生效的最大输出 Token 与推理强度参数。
	effectiveMaxTokens, reasoningEffort := resolveChatStreamParams(ep, maxTokens)
	if native {
		// Ollama 原生流式聊天端点。
		url = base + "/api/chat"
		// 组装 Ollama 原生请求体。
		payload = map[string]any{
			"model":    ep.ModelIdentifier,
			"stream":   true,
			"messages": messages,
		}
	} else {
		// 默认拼接 OpenAI 兼容流式聊天端点。
		url = base + "/chat/completions"
		// OpenAI 供应商且基础地址未含 /v1 后缀时自动补齐 /v1。
		if !strings.HasSuffix(base, "/v1") && strings.EqualFold(ep.Provider, "openai") {
			url = base + "/v1/chat/completions"
		}
		// 组装 OpenAI 兼容请求体，并请求在流末尾附带 Token 用量统计。
		payload = map[string]any{
			"model":          ep.ModelIdentifier,
			"stream":         true,
			"stream_options": map[string]any{"include_usage": true},
			"messages":       messages,
		}
		// 仅在有效上限为正数时写入 max_tokens。
		if effectiveMaxTokens > 0 {
			payload["max_tokens"] = effectiveMaxTokens
		}
		// 仅在推理强度非空时写入 reasoning_effort。
		if reasoningEffort != "" {
			payload["reasoning_effort"] = reasoningEffort
		}
	}

	// 将请求体序列化为 JSON。
	raw, err := json.Marshal(payload)
	if err != nil {
		// 序列化失败直接返回。
		return ChatUsage{}, err
	}
	// 创建绑定上下文的 POST 请求，支持调用方随时取消流。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		// 请求构造失败直接返回。
		return ChatUsage{}, err
	}
	// 设置 JSON 请求体内容类型头。
	req.Header.Set("Content-Type", "application/json")
	// 存在非空 API Key 时附加 Bearer 鉴权头。
	if strings.TrimSpace(ep.APIKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ep.APIKey))
	}

	// 流式响应使用无总超时的 Transport 客户端，由 request ctx 控制生命周期与断连取消。
	streamClient := &http.Client{Transport: c.httpClient.Transport}
	// 发起流式 HTTP 请求。
	resp, err := streamClient.Do(req)
	if err != nil {
		// 返回经密钥脱敏后的传输层错误。
		return ChatUsage{}, sanitizeErr(err, ep.APIKey)
	}
	// 函数退出时确保关闭响应流连接。
	defer resp.Body.Close()
	// 处理非 2xx 响应状态码。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// 读取最多 4096 字节错误响应体供诊断。
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		// 返回带状态码和脱敏摘要的错误。
		return ChatUsage{}, fmt.Errorf("upstream status %d: %s", resp.StatusCode, sanitizeSnippet(string(data), ep.APIKey))
	}

	var (
		// usage 累计或覆盖上游返回的 Token 用量。
		usage ChatUsage
		// contentBytes 累计已回调的正文字节数，用于检测空输出。
		contentBytes int
		// sawReasoning 标记流中是否出现过思考/推理字段。
		sawReasoning bool
		// finishReason 记录上游流结束原因（如 stop、length）。
		finishReason string
		// rawError 暂存非 data: 前缀的 JSON 错误体消息。
		rawError string
	)
	// 创建逐行扫描器解析 NDJSON 或 SSE 流。
	scanner := bufio.NewScanner(resp.Body)
	// 初始缓冲 64 KiB，单行最大允许 2 MiB。
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	// Ollama 原生 NDJSON 流式解析分支。
	if native {
		// 逐行读取 JSON 对象。
		for scanner.Scan() {
			// 每次迭代检查上下文是否已取消。
			if err := ctx.Err(); err != nil {
				return usage, err
			}
			// 去除行首尾空白字符。
			line := bytes.TrimSpace(scanner.Bytes())
			// 跳过空行。
			if len(line) == 0 {
				continue
			}
			// 定义 Ollama 单帧响应结构。
			var chunk struct {
				// Message 包含本帧增量正文或思考文本。
				Message struct {
					// Content 为本帧增量正文。
					Content string `json:"content"`
					// Thinking 为本帧增量思考内容。
					Thinking string `json:"thinking"`
				} `json:"message"`
				// Error 为上游内嵌错误信息（可能是字符串或对象）。
				Error json.RawMessage `json:"error"`
				// DoneReason 为生成终止原因。
				DoneReason string `json:"done_reason"`
				// PromptEvalCount 为输入提示词 Token 数。
				PromptEvalCount int `json:"prompt_eval_count"`
				// EvalCount 为输出生成 Token 数。
				EvalCount int `json:"eval_count"`
				// Done 标识流是否已完成。
				Done bool `json:"done"`
			}
			// 忽略无法反序列化的异常行。
			if err := json.Unmarshal(line, &chunk); err != nil {
				continue
			}
			// 解析并上报上游内嵌错误。
			if errMsg := parseStreamError(chunk.Error); errMsg != "" {
				return usage, fmt.Errorf("upstream stream error: %s", sanitizeSnippet(errMsg, ep.APIKey))
			}
			// 检测到非空思考内容时打标。
			if chunk.Message.Thinking != "" {
				sawReasoning = true
			}
			// 存在正文增量且注册了回调时推送内容并累计字节数。
			if chunk.Message.Content != "" && onDelta != nil {
				contentBytes += len(chunk.Message.Content)
				if err := onDelta(chunk.Message.Content); err != nil {
					// 回调返回错误时中止流读取并向上传播。
					return usage, err
				}
			}
			// 更新非空结束原因。
			if chunk.DoneReason != "" {
				finishReason = chunk.DoneReason
			}
			// 收到完成帧后提取 Token 用量并结束循环。
			if chunk.Done {
				usage.PromptTokens = chunk.PromptEvalCount
				usage.CompletionTokens = chunk.EvalCount
				break
			}
		}
		// 检查扫描器底层读取错误并做密钥脱敏。
		if err := sanitizeErr(scanner.Err(), ep.APIKey); err != nil {
			return usage, err
		}
		// 校验最终流结果是否发生空输出或思考截断。
		return usage, validateStreamResult(contentBytes, sawReasoning, finishReason, effectiveMaxTokens, usage)
	}

	// OpenAI 兼容 SSE 流式解析分支。
	for scanner.Scan() {
		// 每次迭代检查上下文是否已取消。
		if err := ctx.Err(); err != nil {
			return usage, err
		}
		// 去除行首尾空白字符。
		line := strings.TrimSpace(scanner.Text())
		// 非 data: 事件行可能是上游直接吐出的 JSON 错误体。
		if !strings.HasPrefix(line, "data:") {
			// 尚未记录错误且行以 "{" 开头时尝试提取 error 字段。
			if rawError == "" && strings.HasPrefix(line, "{") {
				var errPayload struct {
					// Error 为 JSON 错误字段原始内容。
					Error json.RawMessage `json:"error"`
				}
				// 反序列化成功时解析错误消息暂存。
				if err := json.Unmarshal([]byte(line), &errPayload); err == nil {
					rawError = parseStreamError(errPayload.Error)
				}
			}
			// 跳过非 data: 行。
			continue
		}
		// 去掉 "data:" 前缀并裁剪空白。
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		// 跳过空数据帧。
		if data == "" {
			continue
		}
		// 收到 SSE 结束哨兵标记时跳出循环。
		if data == "[DONE]" {
			break
		}
		// 定义 OpenAI 兼容流式分片结构。
		var chunk struct {
			// Choices 为候选输出增量列表。
			Choices []struct {
				// Delta 为本帧增量字段集合。
				Delta struct {
					// Content 为本帧增量正文。
					Content string `json:"content"`
					// ReasoningContent 为兼容 DeepSeek 等模型的推理内容字段。
					ReasoningContent string `json:"reasoning_content"`
					// Reasoning 为兼容其他模型的推理内容字段。
					Reasoning string `json:"reasoning"`
				} `json:"delta"`
				// FinishReason 为本候选分支的结束原因。
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			// Error 为流内嵌错误字段。
			Error json.RawMessage `json:"error"`
			// Usage 为可选的 Token 用量统计（通常出现在尾帧）。
			Usage *struct {
				// PromptTokens 为输入提示词 Token 数。
				PromptTokens int `json:"prompt_tokens"`
				// CompletionTokens 为输出生成 Token 数。
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		// 忽略无法解析的异常 JSON 分片。
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		// 检查流内嵌错误并脱敏返回。
		if errMsg := parseStreamError(chunk.Error); errMsg != "" {
			return usage, fmt.Errorf("upstream stream error: %s", sanitizeSnippet(errMsg, ep.APIKey))
		}
		// 收到用量信息时更新 usage。
		if chunk.Usage != nil {
			usage.PromptTokens = chunk.Usage.PromptTokens
			usage.CompletionTokens = chunk.Usage.CompletionTokens
		}
		// 遍历本帧所有候选分支。
		for _, ch := range chunk.Choices {
			// 任一推理字段非空时标记已接收思考内容。
			if ch.Delta.ReasoningContent != "" || ch.Delta.Reasoning != "" {
				sawReasoning = true
			}
			// 记录非空结束原因。
			if ch.FinishReason != "" {
				finishReason = ch.FinishReason
			}
			// 存在正文增量且注册了回调时推送内容并累计字节数。
			if ch.Delta.Content != "" && onDelta != nil {
				contentBytes += len(ch.Delta.Content)
				if err := onDelta(ch.Delta.Content); err != nil {
					// 回调失败时中止流式读取并返回错误。
					return usage, err
				}
			}
		}
	}
	// 检查扫描器底层读取错误并做密钥脱敏。
	if err := sanitizeErr(scanner.Err(), ep.APIKey); err != nil {
		return usage, err
	}
	// 若流未产出任何正文且曾捕获裸 JSON 错误，则上报该错误。
	if rawError != "" && contentBytes == 0 {
		return usage, fmt.Errorf("upstream stream error: %s", sanitizeSnippet(rawError, ep.APIKey))
	}
	// 校验最终流结果是否发生空输出或思考截断。
	return usage, validateStreamResult(contentBytes, sawReasoning, finishReason, effectiveMaxTokens, usage)
}

// isMiniMaxM4 判断模型标识是否为 MiniMax-M4 系列（忽略大小写与首尾空白）。
func isMiniMaxM4(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "minimax-m4")
}

// resolveChatStreamParams 计算流式请求最终生效的 max_tokens 与 reasoning_effort 参数。
func resolveChatStreamParams(ep Endpoint, fallbackMaxTokens int) (int, string) {
	// 默认采用调用方传入的回退上限。
	effectiveMax := fallbackMaxTokens
	// 端点显式配置了正数 MaxTokens 时优先生效。
	if ep.MaxTokens > 0 {
		effectiveMax = ep.MaxTokens
	}
	// 去除推理强度参数首尾空白。
	effort := strings.TrimSpace(ep.ReasoningEffort)
	// 对 MiniMax-M4 系列应用保底输出额度与默认低推理强度，防止思考耗尽正文。
	if isMiniMaxM4(ep.ModelIdentifier) {
		// 端点未显式限制且当前上限偏低时抬升到 16384。
		if ep.MaxTokens <= 0 && effectiveMax < 16384 {
			effectiveMax = 16384
		}
		// 未指定推理强度时默认使用 low。
		if effort == "" {
			effort = "low"
		}
	}
	// 返回解析后的两个参数。
	return effectiveMax, effort
}

// parseStreamError 将流式响应中的 JSON error 字段提取为可读文本。
func parseStreamError(raw json.RawMessage) string {
	// 去除首尾空白。
	trimmed := bytes.TrimSpace(raw)
	// 空值或字面量 null 视为无错误。
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	// 优先尝试按纯字符串解析。
	var msg string
	if err := json.Unmarshal(trimmed, &msg); err == nil {
		return strings.TrimSpace(msg)
	}
	// 再尝试按常见对象结构 {message, type} 解析。
	var obj struct {
		// Message 为错误详情描述。
		Message string `json:"message"`
		// Type 为错误类型标识。
		Type string `json:"type"`
	}
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		// 优先返回非空 message。
		if m := strings.TrimSpace(obj.Message); m != "" {
			return m
		}
		// 其次返回非空 type。
		if t := strings.TrimSpace(obj.Type); t != "" {
			return t
		}
	}
	// 无法识别结构时直接返回原始 JSON 文本。
	return string(trimmed)
}

// validateStreamResult 在流结束后校验是否因思考截断或异常空正文导致无效输出。
func validateStreamResult(contentBytes int, sawReasoning bool, finishReason string, maxTokens int, usage ChatUsage) error {
	// 已产出正文内容即视为流正常完成。
	if contentBytes > 0 {
		return nil
	}
	// 判断是否因达到最大输出 Token 上限而提前截断。
	if finishReason == "length" || (maxTokens > 0 && usage.CompletionTokens >= maxTokens) {
		// 若同时收到思考内容，归类为推理耗尽额度错误。
		if sawReasoning {
			return fmt.Errorf("%w (max_tokens=%d, completion_tokens=%d)", ErrReasoningCutoff, maxTokens, usage.CompletionTokens)
		}
		// 无思考内容却因长度截断，归类为空正文错误。
		return fmt.Errorf("%w: finish_reason=length without content (max_tokens=%d, completion_tokens=%d)", ErrEmptyContent, maxTokens, usage.CompletionTokens)
	}
	// 仅收到思考内容而无最终正文，归类为空正文错误。
	if sawReasoning {
		return fmt.Errorf("%w: reasoning content received without final content", ErrEmptyContent)
	}
	// 其余情况不额外报错，交由调用方处理。
	return nil
}
