// handler.go 提供问答会话管理、SSE 流式 RAG 问答、划词 AI 辅助与用量统计的 HTTP 处理器。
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
	// svc 底层问答与检索编排服务实例。
	svc *Service
}

// NewHandler 创建问答处理器。
func NewHandler(svc *Service) *Handler {
	// 注入问答服务并返回 HTTP 处理器实例。
	return &Handler{svc: svc}
}

// ListConversations 返回本人会话列表。
func (h *Handler) ListConversations(w http.ResponseWriter, r *http.Request) {
	// 从请求上下文中提取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 查询当前用户拥有的会话列表。
	items, err := h.svc.ListConversations(r.Context(), user.ID)
	// 数据库查询失败时记录日志并返回 500 错误响应。
	if err != nil {
		slog.Error("list conversations", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取会话失败")
		return
	}
	// 以 200 状态码返回会话列表数据。
	httpx.Data(w, http.StatusOK, items)
}

// CreateConversation 新建会话。
func (h *Handler) CreateConversation(w http.ResponseWriter, r *http.Request) {
	// 从请求上下文中提取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 定义新建会话请求体结构。
	var input struct {
		// Title 会话初始标题；为空时由服务层填充默认标题。
		Title string `json:"title"`
		// ScopeFilter 会话默认检索范围过滤条件。
		ScopeFilter retriever.ScopeFilter `json:"scope_filter"`
	}
	// 宽松解析 JSON 请求体，缺省或异常时保留零值字段继续创建默认会话。
	_ = json.NewDecoder(r.Body).Decode(&input)
	// 调用服务层持久化新会话记录。
	if strings.TrimSpace(input.Title) == "" {
		input.Title = defaultConvTitle(httpx.ResolveLocale(r))
	}
	item, err := h.svc.CreateConversation(r.Context(), user.ID, input.Title, input.ScopeFilter)
	// 创建失败时记录错误日志并返回 500。
	if err != nil {
		slog.Error("create conversation", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "创建会话失败")
		return
	}
	// 以 201 状态码返回新建的会话对象。
	httpx.Data(w, http.StatusCreated, item)
}

// DeleteConversation 删除本人会话。
func (h *Handler) DeleteConversation(w http.ResponseWriter, r *http.Request) {
	// 从路径参数解析待删除的会话 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 会话 ID 非法时返回 400 参数错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "会话标识无效")
		return
	}
	// 从请求上下文获取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 调用服务层执行带归属校验的删除操作。
	if err := h.svc.DeleteConversation(r.Context(), user.ID, id); err != nil {
		// 统一映射领域错误为对应 HTTP 响应。
		writeQAErr(w, r, err)
		return
	}
	// 返回删除成功标记。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// ListMessages 返回本人会话消息历史。
func (h *Handler) ListMessages(w http.ResponseWriter, r *http.Request) {
	// 从路径参数解析目标会话 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// ID 格式无效时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "会话标识无效")
		return
	}
	// 从请求上下文获取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 查询归属于当前用户的会话消息列表。
	items, err := h.svc.ListMessages(r.Context(), user.ID, id)
	// 出错时映射并返回对应状态码。
	if err != nil {
		writeQAErr(w, r, err)
		return
	}
	// 按请求语言翻译历史消息里落库的降级原因。
	localizeMessageTraces(r, items)
	// 以 200 状态码返回消息历史列表。
	httpx.Data(w, http.StatusOK, items)
}

// Feedback 提交点赞/点踩。
func (h *Handler) Feedback(w http.ResponseWriter, r *http.Request) {
	// 从路径参数解析目标消息 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 消息 ID 无效时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "消息标识无效")
		return
	}
	// 定义反馈请求体结构。
	var input struct {
		// Feedback 反馈类型，取值为 "up"（点赞）或 "down"（点踩）。
		Feedback string `json:"feedback"`
		// Note 可选的反馈补充说明文本。
		Note string `json:"note"`
	}
	// 解析 JSON 请求体，失败时返回 400。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 提取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 调用服务层更新本人会话内消息的反馈状态。
	if err := h.svc.Feedback(r.Context(), user.ID, id, input.Feedback, input.Note); err != nil {
		// 统一映射领域错误为 HTTP 响应。
		writeQAErr(w, r, err)
		return
	}
	// 返回操作成功标记。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Ask 执行 SSE 流式 RAG 问答（meta -> citations -> delta -> done）。
func (h *Handler) Ask(w http.ResponseWriter, r *http.Request) {
	// 从路径参数解析目标会话 UUID。
	convID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 会话 ID 非法时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "会话标识无效")
		return
	}
	// 声明并反序列化单轮问答请求体。
	var input AskInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 去除提问文本首尾空白并校验非空。
	question := strings.TrimSpace(input.Question)
	if question == "" {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_QUESTION", "提问不能为空")
		return
	}

	// 提取当前用户并校验会话归属权。
	user, _ := middleware.UserFrom(r.Context())
	conv, err := h.svc.getOwnedConversation(r.Context(), user.ID, convID)
	// 会话不存在、非本人所有或查询出错时映射 HTTP 错误。
	if err != nil {
		writeQAErr(w, r, err)
		return
	}

	// 默认沿用会话持久化的检索范围。
	scope := conv.ScopeFilter
	// 请求显式携带范围过滤时覆盖当前范围并写回数据库。
	if input.ScopeFilter != nil {
		scope = *input.ScopeFilter
		// 序列化新范围并持久化到 qa_conversations（失败时忽略以不阻塞问答）。
		if rawScope, mErr := json.Marshal(scope); mErr == nil {
			_, _ = h.svc.rt.Pool().Exec(r.Context(), `UPDATE qa_conversations SET scope_filter = $2 WHERE id = $1`, conv.ID, rawScope)
		}
	}
	// 若会话仍为默认标题，则按首问前 40 个 Unicode 字符自动更新标题。
	if conv.Title == "新对话" || conv.Title == "New Chat" {
		shortTitle := []rune(question)
		if len(shortTitle) > 40 {
			shortTitle = shortTitle[:40]
		}
		_, _ = h.svc.rt.Pool().Exec(r.Context(), `UPDATE qa_conversations SET title = $2 WHERE id = $1`, conv.ID, string(shortTitle))
	}

	// 保存用户提问到 qa_messages 表（写入失败暂不中断流式问答）。
	_, _ = h.svc.rt.Pool().Exec(r.Context(), `
		INSERT INTO qa_messages (conversation_id, role, content_md)
		VALUES ($1, 'user', $2)
	`, conv.ID, question)

	// 检索相关分块（底层 SQL 强制权限隔离，采用 hybrid 混合模式最多取 5 条）。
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
	// 检索失败时记录错误并返回 500。
	if err != nil {
		slog.Error("qa retrieve error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "RETRIEVE_FAILED", "检索知识库失败")
		return
	}

	// 将检索命中分块转换为从 1 开始编号的引用卡片切片。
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

	// 确认当前 ResponseWriter 支持 Flush 以输出 SSE 事件流。
	flusher, ok := w.(http.Flusher)
	if !ok {
		httpx.Error(w, r, http.StatusInternalServerError, "STREAM_UNSUPPORTED", "不支持流式输出")
		return
	}
	// 设置 SSE 标准响应头并禁用代理缓冲。
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// 预生成助手消息 ID 并判定是否进入无依据拒答分支。
	assistantID := uuid.New()
	isNoAnswer := len(citations) == 0 && !input.AllowGeneralFallback
	// 预先序列化调试轨迹与引用列表以便落库。
	traceBytes, _ := json.Marshal(res.Trace)
	citBytes, _ := json.Marshal(citations)
	trace := res.Trace
	trace.DegradeReason = httpx.TranslateUserMessage(r, trace.DegradeReason)

	// 推送初始 meta 元信息事件。
	writeSSE(w, flusher, "meta", map[string]any{
		"conversation_id":       conv.ID,
		"message_id":            assistantID,
		"retrieved_count":       len(citations),
		"is_no_answer":          isNoAnswer,
		"used_general_fallback": len(citations) == 0 && input.AllowGeneralFallback,
		"has_stale":             res.HasStale,
		"degraded":              res.Degraded,
		"degrade_reason":        httpx.TranslateUserMessage(r, res.DegradeReason),
		"debug_trace":           trace,
	})
	// 推送引用列表事件。
	writeSSE(w, flusher, "citations", citations)

	// 无可靠依据且未开启通用知识补充：直接诚实拒答，不调用 Chat LLM。
	locale := httpx.ResolveLocale(r)
	isEN := locale == httpx.LocaleEN
	if isNoAnswer {
		refusalMsg := noAnswerMessageForLocale(locale)
		// 推送固定拒答提示文本与零用量完成事件。
		writeSSE(w, flusher, "delta", map[string]any{"content": refusalMsg})
		writeSSE(w, flusher, "done", map[string]any{"prompt_tokens": 0, "completion_tokens": 0, "ttft_ms": 0})
		// 将拒答助手消息持久化到 qa_messages 表并标记 is_no_answer = true。
		_, _ = h.svc.rt.Pool().Exec(r.Context(), `
			INSERT INTO qa_messages (id, conversation_id, role, content_md, citations, rag_debug_trace, is_no_answer)
			VALUES ($1, $2, 'assistant', $3, $4, $5, true)
		`, assistantID, conv.ID, refusalMsg, citBytes, traceBytes)
		return
	}

	// 读取系统默认 Chat 模型配置。
	chatModel, hasChat, err := h.svc.models.DefaultChat(r.Context())
	// 查询失败或未配置默认对话模型时通过 SSE error 事件告知前端。
	if err != nil || !hasChat {
		writeSSE(w, flusher, "error", map[string]any{"code": "NO_CHAT_MODEL", "message": httpx.TranslateErrorMessage(r, "请先在系统设置中配置默认 Chat 对话模型")})
		return
	}

	// 组装带引用约束的系统提示与用户消息。
	messages := BuildRAGPromptsForLocale(question, citations, input.AllowGeneralFallback, locale)
	// 记录本次发送至云端前被脱敏的敏感片段数。
	redactedCount := 0
	// 目标为非本地模型且相关空间开启云端脱敏策略时执行敏感信息脱敏。
	if !chatModel.Endpoint.IsLocal && h.shouldRedactCloud(r, res.Items, scope) {
		messages, redactedCount = security.RedactMessages(messages)
		// 若实际发生脱敏替换，补充推送包含 redacted_count 的 meta 事件通知前端。
		if redactedCount > 0 {
			writeSSE(w, flusher, "meta", map[string]any{
				"conversation_id":       conv.ID,
				"message_id":            assistantID,
				"retrieved_count":       len(citations),
				"is_no_answer":          false,
				"used_general_fallback": len(citations) == 0 && input.AllowGeneralFallback,
				"has_stale":             res.HasStale,
				"degraded":              res.Degraded,
				"degrade_reason":        httpx.TranslateUserMessage(r, res.DegradeReason),
				"redacted_count":        redactedCount,
				"debug_trace":           trace,
			})
		}
	}
	// 记录请求开始时间、首字延迟（-1 表示尚未收到首字）及正文累积缓冲。
	start := time.Now()
	ttftMs := -1
	var answerBuf strings.Builder

	// 发起流式对话调用（最大输出 4096 token），逐块向客户端转发 delta。
	usage, streamErr := h.svc.llmCli.ChatStream(r.Context(), chatModel.Endpoint, messages, 4096, func(delta string) error {
		// 首次收到增量文本时记录首字响应耗时（毫秒）。
		if ttftMs < 0 {
			ttftMs = int(time.Since(start).Milliseconds())
		}
		// 累积完整回答文本并推送 SSE delta 事件。
		answerBuf.WriteString(delta)
		writeSSE(w, flusher, "delta", map[string]any{"content": delta})
		return nil
	})
	// 非客户端主动取消导致的流式错误：记录日志并推送 SSE error 事件。
	if streamErr != nil && r.Context().Err() == nil {
		slog.Error("qa stream error",
			"request_id", httpx.RequestIDFrom(r),
			"model", chatModel.Endpoint.ModelIdentifier,
			"prompt_tokens", usage.PromptTokens,
			"completion_tokens", usage.CompletionTokens,
			"err", streamErr,
		)
		// 将底层 LLM 错误映射为前端错误码与提示文案。
		fallbackMsg := "模型生成中断，请检查模型配置后重试"
		if isEN {
			fallbackMsg = "Model generation interrupted. Check your model configuration and try again."
		}
		code, msg := streamErrorPayloadForLocale(streamErr, fallbackMsg, locale)
		writeSSE(w, flusher, "error", map[string]any{"code": code, "message": msg})
	}
	// 若全程未收到首字增量，则以整体耗时回填 ttftMs。
	if ttftMs < 0 {
		ttftMs = int(time.Since(start).Milliseconds())
	}

	// 推送流结束事件并附带 token 用量与首字延迟。
	writeSSE(w, flusher, "done", map[string]any{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"ttft_ms":           ttftMs,
	})

	// 将助手最终回答、引用、调试轨迹与用量指标落库到 qa_messages 表。
	_, _ = h.svc.rt.Pool().Exec(r.Context(), `
		INSERT INTO qa_messages (
			id, conversation_id, role, content_md, citations, rag_debug_trace,
			is_no_answer, model_id, prompt_tokens, completion_tokens, ttft_ms
		)
		VALUES ($1,$2,'assistant',$3,$4,$5,false,$6,$7,$8,$9)
	`, assistantID, conv.ID, answerBuf.String(), citBytes, traceBytes, chatModel.ID, usage.PromptTokens, usage.CompletionTokens, ttftMs)
}

// Assist 处理编辑器划词 AI 辅助流式输出（polish | explain_code | summarize 等操作类型）。
func (h *Handler) Assist(w http.ResponseWriter, r *http.Request) {
	// 声明并反序列化划词辅助请求体。
	var input AssistInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 根据操作类型、选中内容与上下文组装提示词消息。
	locale := httpx.ResolveLocale(r)
	messages, err := BuildAssistPromptsForLocale(input.Action, input.SelectionMd, input.ContextMd, locale)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请选择有效内容与操作类型")
		return
	}
	// 获取系统默认 Chat 对话模型配置。
	chatModel, hasChat, err := h.svc.models.DefaultChat(r.Context())
	// 查询模型配置出错时记录日志并返回 500。
	if err != nil {
		slog.Error("load default chat model error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取默认 Chat 模型失败")
		return
	}
	// 未配置默认 Chat 模型时返回 503 服务不可用。
	if !hasChat {
		httpx.Error(w, r, http.StatusServiceUnavailable, "NO_CHAT_MODEL", "请先在系统设置中配置默认 Chat 对话模型")
		return
	}
	// 确认当前响应写入器支持 Flush 以进行 SSE 推送。
	flusher, ok := w.(http.Flusher)
	if !ok {
		httpx.Error(w, r, http.StatusInternalServerError, "STREAM_UNSUPPORTED", "不支持流式输出")
		return
	}
	// 设置 SSE 标准响应头并关闭代理缓冲。
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// 对非本地云端模型强制执行敏感信息脱敏并统计脱敏计数。
	redactedCount := 0
	if !chatModel.Endpoint.IsLocal {
		messages, redactedCount = security.RedactMessages(messages)
	}
	// 推送 meta 事件告知操作类型与脱敏数量。
	writeSSE(w, flusher, "meta", map[string]any{"action": input.Action, "redacted_count": redactedCount})
	// 初始化计时起点、首字耗时（-1 表示未收到首字）及输出字节计数。
	start := time.Now()
	ttftMs := int64(-1)
	contentBytes := 0
	// 发起流式对话生成（上限 4096 token），逐块推送 delta 事件。
	usage, streamErr := h.svc.llmCli.ChatStream(r.Context(), chatModel.Endpoint, messages, 4096, func(delta string) error {
		// 首次收到增量文本时记录首字延迟（毫秒）。
		if ttftMs < 0 {
			ttftMs = time.Since(start).Milliseconds()
		}
		// 累计已输出内容字节数并转发给前端。
		contentBytes += len(delta)
		writeSSE(w, flusher, "delta", map[string]any{"content": delta})
		return nil
	})
	// 若流式结束仍未收到首字增量，以总耗时填充 ttftMs。
	if ttftMs < 0 {
		ttftMs = time.Since(start).Milliseconds()
	}
	// 非客户端取消导致的错误时记录错误日志并推送 error 事件；否则记录完成日志。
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
		// 将底层流错误映射为对外错误码与消息。
		fallbackMsg := "AI 辅助生成失败"
		if locale == httpx.LocaleEN {
			fallbackMsg = "AI writing assist failed."
		}
		code, msg := streamErrorPayloadForLocale(streamErr, fallbackMsg, locale)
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
	// 推送结束事件并附带 token 用量及首字延迟。
	writeSSE(w, flusher, "done", map[string]any{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"ttft_ms":           ttftMs,
	})
}

// UsageStats 返回 AI 调用用量、延迟与 14 天趋势。
func (h *Handler) UsageStats(w http.ResponseWriter, r *http.Request) {
	// 从上下文提取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 按角色（admin 查看全库，普通成员仅看本人）查询统计数据。
	stats, err := h.svc.UsageStats(r.Context(), user.ID, user.Role == "admin")
	// 统计失败时记录错误日志并返回 500。
	if err != nil {
		slog.Error("ai usage stats error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取 AI 用量统计失败")
		return
	}
	// 返回统计结果 JSON。
	httpx.Data(w, http.StatusOK, stats)
}

// shouldRedactCloud 判断涉及的空间策略是否要求在调用云端模型前执行脱敏（异常或无空间时保守返回 true）。
func (h *Handler) shouldRedactCloud(r *http.Request, items []retriever.ChunkHit, scope retriever.ScopeFilter) bool {
	// 汇总请求范围与命中分块关联的去重空间 ID 列表。
	spaceIDs := make([]uuid.UUID, 0, len(items)+len(scope.SpaceIDs))
	seen := map[uuid.UUID]bool{}
	// 收集过滤范围显式指定的空间 ID。
	for _, id := range scope.SpaceIDs {
		if !seen[id] {
			seen[id] = true
			spaceIDs = append(spaceIDs, id)
		}
	}
	// 收集检索命中分块所属的空间 ID。
	for _, it := range items {
		if !seen[it.SpaceID] {
			seen[it.SpaceID] = true
			spaceIDs = append(spaceIDs, it.SpaceID)
		}
	}
	// 无关联空间或数据库连接池未就绪时采取保守策略启用脱敏。
	if len(spaceIDs) == 0 || h.svc.rt.Pool() == nil {
		return true
	}
	// 批量查询关联空间的 settings JSON 配置。
	rows, err := h.svc.rt.Pool().Query(r.Context(), `SELECT settings FROM spaces WHERE id = ANY($1::uuid[])`, spaceIDs)
	// 查询失败时保守返回 true 以防敏感信息外泄。
	if err != nil {
		return true
	}
	// 函数退出前关闭结果集释放连接。
	defer rows.Close()
	// 任一关联空间开启 CloudRedactionEnabled 即要求执行云端脱敏。
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err == nil && security.ParseSpacePolicy(raw).CloudRedactionEnabled {
			return true
		}
	}
	// 所有关联空间均未开启云端脱敏策略时返回 false。
	return false
}

// streamErrorPayload 将 LLM 流式错误映射为前端可识别的错误码与中文提示。
func streamErrorPayload(err error, fallback string) (string, string) {
	return streamErrorPayloadForLocale(err, fallback, httpx.LocaleZH)
}

// streamErrorPayloadForLocale 按请求语言将 LLM 流式错误映射为错误码与提示。
func streamErrorPayloadForLocale(err error, fallback, locale string) (string, string) {
	isEN := httpx.NormalizeLocale(locale) == httpx.LocaleEN
	// 按已知 sentinel 错误分类，未知错误沿用调用方提供的兜底提示。
	switch {
	case errors.Is(err, llm.ErrReasoningCutoff):
		if isEN {
			return "LLM_REASONING_EXHAUSTED", "Model reasoning hit the output limit before generating text. Retry or switch chat models."
		}
		return "LLM_REASONING_EXHAUSTED", "模型思考内容耗尽输出上限，未生成正文；请重试或切换其他对话模型"
	case errors.Is(err, llm.ErrEmptyContent):
		if isEN {
			return "LLM_EMPTY_CONTENT", "Model returned empty content. Please retry or check model configuration."
		}
		return "LLM_EMPTY_CONTENT", "模型未返回正文内容，请稍后重试或检查模型配置"
	default:
		return "LLM_STREAM_FAILED", fallback
	}
}

// writeSSE 将负载序列化为 JSON 并按 Server-Sent Events 格式写出且立即 Flush。
func writeSSE(w http.ResponseWriter, flusher http.Flusher, event string, payload any) {
	// 序列化事件负载，失败时直接跳过不写出残缺帧。
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	// 按 event / data 双换行帧格式写入响应并立即刷新缓冲区。
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(raw))
	flusher.Flush()
}

// localizeMessageTraces 按请求语言翻译历史消息调试轨迹中的降级原因，并同步提升到顶层 DegradeReason。
func localizeMessageTraces(r *http.Request, items []MessageView) {
	for i := range items {
		if len(items[i].DebugTrace) == 0 {
			continue
		}
		var trace retriever.DebugTrace
		if err := json.Unmarshal(items[i].DebugTrace, &trace); err != nil {
			continue
		}
		translated := httpx.TranslateUserMessage(r, trace.DegradeReason)
		if translated != "" {
			items[i].DegradeReason = translated
		}
		if translated == trace.DegradeReason {
			continue
		}
		trace.DegradeReason = translated
		if raw, err := json.Marshal(trace); err == nil {
			items[i].DebugTrace = raw
		}
	}
}

// writeQAErr 将问答领域错误映射为对应的 HTTP 状态码与标准错误响应。
func writeQAErr(w http.ResponseWriter, r *http.Request, err error) {
	// 区分未找到、参数无效与其他内部错误。
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "会话或消息不存在")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "参数无效")
	default:
		// 未知错误记录日志并返回 500。
		slog.Error("qa error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
