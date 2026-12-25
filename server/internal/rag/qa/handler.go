package qa

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/security"
)

// Handler 暴露问答会话、SSE 流式 RAG 与划词 AI 辅助接口。
type Handler struct {
	svc *Service
}

// NewHandler 创建问答处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// ListConversations 返回本人会话列表。
func (h *Handler) ListConversations(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	items, err := h.svc.ListConversations(r.Context(), user.ID)
	if err != nil {
		slog.Error("list conversations", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取会话失败")
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// CreateConversation 新建会话。
func (h *Handler) CreateConversation(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	var input struct {
		Title       string                `json:"title"`
		ScopeFilter retriever.ScopeFilter `json:"scope_filter"`
	}
	_ = json.NewDecoder(r.Body).Decode(&input)
	item, err := h.svc.CreateConversation(r.Context(), user.ID, input.Title, input.ScopeFilter)
	if err != nil {
		slog.Error("create conversation", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "创建会话失败")
		return
	}
	httpx.Data(w, http.StatusCreated, item)
}

// DeleteConversation 删除本人会话。
func (h *Handler) DeleteConversation(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "会话标识无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	if err := h.svc.DeleteConversation(r.Context(), user.ID, id); err != nil {
		writeQAErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// ListMessages 返回本人会话消息历史。
func (h *Handler) ListMessages(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "会话标识无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	items, err := h.svc.ListMessages(r.Context(), user.ID, id)
	if err != nil {
		writeQAErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// Feedback 提交点赞/点踩。
func (h *Handler) Feedback(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "消息标识无效")
		return
	}
	var input struct {
		Feedback string `json:"feedback"`
		Note     string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	if err := h.svc.Feedback(r.Context(), user.ID, id, input.Feedback, input.Note); err != nil {
		writeQAErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Ask 执行 SSE 流式 RAG 问答（meta -> citations -> delta -> done）。
func (h *Handler) Ask(w http.ResponseWriter, r *http.Request) {
	convID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "会话标识无效")
		return
	}
	var input AskInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	question := strings.TrimSpace(input.Question)
	if question == "" {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_QUESTION", "提问不能为空")
		return
	}

	user, _ := middleware.UserFrom(r.Context())
	conv, err := h.svc.getOwnedConversation(r.Context(), user.ID, convID)
	if err != nil {
		writeQAErr(w, r, err)
		return
	}

	scope := conv.ScopeFilter
	if input.ScopeFilter != nil {
		scope = *input.ScopeFilter
		if rawScope, mErr := json.Marshal(scope); mErr == nil {
			_, _ = h.svc.rt.Pool().Exec(r.Context(), `UPDATE qa_conversations SET scope_filter = $2 WHERE id = $1`, conv.ID, rawScope)
		}
	}
	if conv.Title == "新对话" {
		shortTitle := []rune(question)
		if len(shortTitle) > 40 {
			shortTitle = shortTitle[:40]
		}
		_, _ = h.svc.rt.Pool().Exec(r.Context(), `UPDATE qa_conversations SET title = $2 WHERE id = $1`, conv.ID, string(shortTitle))
	}

	// 保存用户提问。
	_, _ = h.svc.rt.Pool().Exec(r.Context(), `
		INSERT INTO qa_messages (conversation_id, role, content_md)
		VALUES ($1, 'user', $2)
	`, conv.ID, question)

	// 检索相关分块（底层 SQL 强制权限隔离）。
	res, err := h.svc.retriever.Search(r.Context(), user.ID, retriever.SearchInput{
		Query:        question,
		DocumentID:   scope.DocumentID,
		SpaceIDs:     scope.SpaceIDs,
		PersonalOnly: scope.PersonalOnly,
		DocTypes:     scope.DocTypes,
		Tags:         scope.Tags,
		Mode:         "hybrid",
		Limit:        5,
	})
	if err != nil {
		slog.Error("qa retrieve error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "RETRIEVE_FAILED", "检索知识库失败")
		return
	}

	citations := make([]Citation, 0, len(res.Items))
	for i, item := range res.Items {
		citations = append(citations, Citation{
			Index:        i + 1,
			DocID:        item.DocumentID.String(),
			SpaceSlug:    item.SpaceSlug,
			Title:        item.Title,
			HeadingPath:  item.HeadingPath,
			Snippet:      item.Snippet,
			Score:        item.FinalScore,
			StaleWarning: item.StaleWarning,
		})
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		httpx.Error(w, r, http.StatusInternalServerError, "STREAM_UNSUPPORTED", "不支持流式输出")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	assistantID := uuid.New()
	isNoAnswer := len(citations) == 0 && !input.AllowGeneralFallback
	traceBytes, _ := json.Marshal(res.Trace)
	citBytes, _ := json.Marshal(citations)

	writeSSE(w, flusher, "meta", map[string]any{
		"conversation_id":       conv.ID,
		"message_id":            assistantID,
		"retrieved_count":       len(citations),
		"is_no_answer":          isNoAnswer,
		"used_general_fallback": len(citations) == 0 && input.AllowGeneralFallback,
		"has_stale":             res.HasStale,
		"degraded":              res.Degraded,
		"degrade_reason":        res.DegradeReason,
		"debug_trace":           res.Trace,
	})
	writeSSE(w, flusher, "citations", citations)

	// 无可靠依据且未开启通用知识补充：直接诚实拒答，不调用 Chat LLM。
	if isNoAnswer {
		writeSSE(w, flusher, "delta", map[string]any{"content": noAnswerMessage})
		writeSSE(w, flusher, "done", map[string]any{"prompt_tokens": 0, "completion_tokens": 0, "ttft_ms": 0})
		_, _ = h.svc.rt.Pool().Exec(r.Context(), `
			INSERT INTO qa_messages (id, conversation_id, role, content_md, citations, rag_debug_trace, is_no_answer)
			VALUES ($1, $2, 'assistant', $3, $4, $5, true)
		`, assistantID, conv.ID, noAnswerMessage, citBytes, traceBytes)
		return
	}

	chatModel, hasChat, err := h.svc.models.DefaultChat(r.Context())
	if err != nil || !hasChat {
		writeSSE(w, flusher, "error", map[string]any{"code": "NO_CHAT_MODEL", "message": "请先在系统设置中配置默认 Chat 对话模型"})
		return
	}

	messages := BuildRAGPrompts(question, citations, input.AllowGeneralFallback)
	redactedCount := 0
	if !chatModel.Endpoint.IsLocal && h.shouldRedactCloud(r, res.Items, scope) {
		messages, redactedCount = security.RedactMessages(messages)
		if redactedCount > 0 {
			writeSSE(w, flusher, "meta", map[string]any{
				"conversation_id":       conv.ID,
				"message_id":            assistantID,
				"retrieved_count":       len(citations),
				"is_no_answer":          false,
				"used_general_fallback": len(citations) == 0 && input.AllowGeneralFallback,
				"has_stale":             res.HasStale,
				"degraded":              res.Degraded,
				"degrade_reason":        res.DegradeReason,
				"redacted_count":        redactedCount,
				"debug_trace":           res.Trace,
			})
		}
	}
	start := time.Now()
	ttftMs := -1
	var answerBuf strings.Builder

	usage, streamErr := h.svc.llmCli.ChatStream(r.Context(), chatModel.Endpoint, messages, 4096, func(delta string) error {
		if ttftMs < 0 {
			ttftMs = int(time.Since(start).Milliseconds())
		}
		answerBuf.WriteString(delta)
		writeSSE(w, flusher, "delta", map[string]any{"content": delta})
		return nil
	})
	if streamErr != nil && r.Context().Err() == nil {
		slog.Error("qa stream error",
			"request_id", httpx.RequestIDFrom(r),
			"model", chatModel.Endpoint.ModelIdentifier,
			"prompt_tokens", usage.PromptTokens,
			"completion_tokens", usage.CompletionTokens,
			"err", streamErr,
		)
		code, msg := streamErrorPayload(streamErr, "模型生成中断，请检查模型配置后重试")
		writeSSE(w, flusher, "error", map[string]any{"code": code, "message": msg})
	}
	if ttftMs < 0 {
		ttftMs = int(time.Since(start).Milliseconds())
	}

	writeSSE(w, flusher, "done", map[string]any{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"ttft_ms":           ttftMs,
	})

	_, _ = h.svc.rt.Pool().Exec(r.Context(), `
		INSERT INTO qa_messages (
			id, conversation_id, role, content_md, citations, rag_debug_trace,
			is_no_answer, model_id, prompt_tokens, completion_tokens, ttft_ms
		)
		VALUES ($1,$2,'assistant',$3,$4,$5,false,$6,$7,$8,$9)
	`, assistantID, conv.ID, answerBuf.String(), citBytes, traceBytes, chatModel.ID, usage.PromptTokens, usage.CompletionTokens, ttftMs)
}

// Assist 处理编辑器划词 AI 辅助流式输出（polish | explain_code | summarize）。
func (h *Handler) Assist(w http.ResponseWriter, r *http.Request) {
	var input AssistInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	messages, err := BuildAssistPrompts(input.Action, input.SelectionMd, input.ContextMd)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请选择有效内容与操作类型")
		return
	}
	chatModel, hasChat, err := h.svc.models.DefaultChat(r.Context())
	if err != nil {
		slog.Error("load default chat model error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取默认 Chat 模型失败")
		return
	}
	if !hasChat {
		httpx.Error(w, r, http.StatusServiceUnavailable, "NO_CHAT_MODEL", "请先在系统设置中配置默认 Chat 对话模型")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		httpx.Error(w, r, http.StatusInternalServerError, "STREAM_UNSUPPORTED", "不支持流式输出")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	redactedCount := 0
	if !chatModel.Endpoint.IsLocal {
		messages, redactedCount = security.RedactMessages(messages)
	}
	writeSSE(w, flusher, "meta", map[string]any{"action": input.Action, "redacted_count": redactedCount})
	start := time.Now()
	ttftMs := int64(-1)
	contentBytes := 0
	usage, streamErr := h.svc.llmCli.ChatStream(r.Context(), chatModel.Endpoint, messages, 4096, func(delta string) error {
		if ttftMs < 0 {
			ttftMs = time.Since(start).Milliseconds()
		}
		contentBytes += len(delta)
		writeSSE(w, flusher, "delta", map[string]any{"content": delta})
		return nil
	})
	if ttftMs < 0 {
		ttftMs = time.Since(start).Milliseconds()
	}
	if streamErr != nil && r.Context().Err() == nil {
		slog.Error("ai assist error",
			"request_id", httpx.RequestIDFrom(r),
			"action", input.Action,
			"model", chatModel.Endpoint.ModelIdentifier,
			"prompt_tokens", usage.PromptTokens,
			"completion_tokens", usage.CompletionTokens,
			"content_bytes", contentBytes,
			"err", streamErr,
		)
		code, msg := streamErrorPayload(streamErr, "AI 辅助生成失败")
		writeSSE(w, flusher, "error", map[string]any{"code": code, "message": msg})
	} else {
		slog.Info("ai assist completed",
			"request_id", httpx.RequestIDFrom(r),
			"action", input.Action,
			"model", chatModel.Endpoint.ModelIdentifier,
			"prompt_tokens", usage.PromptTokens,
			"completion_tokens", usage.CompletionTokens,
			"content_bytes", contentBytes,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	}
	writeSSE(w, flusher, "done", map[string]any{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"ttft_ms":           ttftMs,
	})
}

// UsageStats 返回 AI 调用用量、延迟与 14 天趋势。
func (h *Handler) UsageStats(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	stats, err := h.svc.UsageStats(r.Context(), user.ID, user.Role == "admin")
	if err != nil {
		slog.Error("ai usage stats error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取 AI 用量统计失败")
		return
	}
	httpx.Data(w, http.StatusOK, stats)
}

func (h *Handler) shouldRedactCloud(r *http.Request, items []retriever.ChunkHit, scope retriever.ScopeFilter) bool {
	spaceIDs := make([]uuid.UUID, 0, len(items)+len(scope.SpaceIDs))
	seen := map[uuid.UUID]bool{}
	for _, id := range scope.SpaceIDs {
		if !seen[id] {
			seen[id] = true
			spaceIDs = append(spaceIDs, id)
		}
	}
	for _, it := range items {
		if !seen[it.SpaceID] {
			seen[it.SpaceID] = true
			spaceIDs = append(spaceIDs, it.SpaceID)
		}
	}
	if len(spaceIDs) == 0 || h.svc.rt.Pool() == nil {
		return true
	}
	rows, err := h.svc.rt.Pool().Query(r.Context(), `SELECT settings FROM spaces WHERE id = ANY($1::uuid[])`, spaceIDs)
	if err != nil {
		return true
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err == nil && security.ParseSpacePolicy(raw).CloudRedactionEnabled {
			return true
		}
	}
	return false
}

func streamErrorPayload(err error, fallback string) (string, string) {
	switch {
	case errors.Is(err, llm.ErrReasoningCutoff):
		return "LLM_REASONING_EXHAUSTED", "模型思考内容耗尽输出上限，未生成正文；请重试或切换其他对话模型"
	case errors.Is(err, llm.ErrEmptyContent):
		return "LLM_EMPTY_CONTENT", "模型未返回正文内容，请稍后重试或检查模型配置"
	default:
		return "LLM_STREAM_FAILED", fallback
	}
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, event string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(raw))
	flusher.Flush()
}

func writeQAErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "会话或消息不存在")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "参数无效")
	default:
		slog.Error("qa error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
