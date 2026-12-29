// 文件说明：实现 /api/v1/models 模型配置的 HTTP 处理器、审计记录、默认向量模型变更重建触发及错误映射。

package modelcfg

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
)

// Handler 暴露 /api/v1/models 接口。
type Handler struct {
	// svc 模型配置核心业务服务。
	svc *Service
	// audit 审计日志服务，通过 SetAudit 注入。
	audit *audit.Service
	// onEmbeddingChanged 默认 Embedding 模型切换后触发的全库异步重建回调，返回入队数与错误。
	onEmbeddingChanged func(ctx context.Context) (int, error)
}

// NewHandler 创建模型配置处理器。
func NewHandler(svc *Service) *Handler {
	// 封装注入的模型配置服务并返回处理器实例。
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 保存审计服务引用供写操作与探活接口记录日志。
	h.audit = svc
}

// SetOnEmbeddingChanged 注入默认 Embedding 模型变更后的全库异步重建回调。
func (h *Handler) SetOnEmbeddingChanged(fn func(ctx context.Context) (int, error)) {
	// 注册默认向量模型变更时触发的回调钩子。
	h.onEmbeddingChanged = fn
}

// defaultEmbeddingID 读取当前默认 Embedding 模型 ID，不存在或出错时返回 uuid.Nil。
func (h *Handler) defaultEmbeddingID(ctx context.Context) uuid.UUID {
	// 查询当前生效的默认 Embedding 模型。
	m, ok, err := h.svc.DefaultEmbedding(ctx)
	// 查询失败或当前无可用 Embedding 模型时返回零值 UUID。
	if err != nil || !ok {
		return uuid.Nil
	}
	// 返回当前默认 Embedding 模型主键标识。
	return m.ID
}

// maybeReindexOnEmbeddingChange 在默认 Embedding 模型发生变化时触发全库异步重建并返回入队数量。
func (h *Handler) maybeReindexOnEmbeddingChange(ctx context.Context, beforeID uuid.UUID) int {
	// 未注入重建回调时跳过检查并直接返回 0。
	if h.onEmbeddingChanged == nil {
		return 0
	}
	// 查询操作完成后的默认 Embedding 模型 ID。
	afterID := h.defaultEmbeddingID(ctx)
	// 新默认模型不存在或与变更前相同则无需重建。
	if afterID == uuid.Nil || afterID == beforeID {
		return 0
	}
	// 触发全库重建回调并收集异步入队数量。
	n, err := h.onEmbeddingChanged(ctx)
	// 回调失败仅记录告警日志，不影响模型配置本身保存成功。
	if err != nil {
		slog.Warn("embedding switch reindex failed", "before", beforeID, "after", afterID, "err", err)
		return 0
	}
	// 返回本次成功入队的重建任务数。
	return n
}

// Presets 返回内置模型配置模板。
func (h *Handler) Presets(w http.ResponseWriter, r *http.Request) {
	// 按请求语言响应内置预设模板列表。
	httpx.Data(w, http.StatusOK, PresetsForLocale(httpx.ResolveLocale(r)))
}

// List 返回脱敏后的模型列表。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 读取可选 model_type 查询参数并获取脱敏模型列表。
	items, err := h.svc.List(r.Context(), r.URL.Query().Get("model_type"))
	// 查询或参数校验失败时交由统一错误函数响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 按请求语言翻译维度告警后再返回模型列表。
	localizePublicModels(r, items)
	// 返回 HTTP 200 及模型配置列表。
	httpx.Data(w, http.StatusOK, items)
}

// Create 新增模型配置（Admin）。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 声明创建请求参数结构体。
	var input CreateInput
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// 解码失败时返回 400 INVALID_JSON 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 记录创建前的默认 Embedding 模型 ID，用于后续判断是否发生切换。
	prevEmbed := h.defaultEmbeddingID(r.Context())
	// 调用服务层持久化新增模型配置。
	item, err := h.svc.Create(r.Context(), input)
	// 创建失败时输出统一错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 若默认 Embedding 模型发生变化则触发异步重建并获取入队任务数。
	reindexQueued := h.maybeReindexOnEmbeddingChange(r.Context(), prevEmbed)
	// 记录模型新增成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "model.create",
		ResourceType: "ai_model",
		ResourceID:   item.ID.String(),
		ResourceName: item.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "新增模型配置 " + item.Name,
		Details: map[string]any{
			"provider":         item.Provider,
			"model_identifier": item.ModelIdentifier,
			"model_types":      item.ModelTypes,
			"is_local":         item.IsLocal,
			"reindex_queued":   reindexQueued,
		},
	})
	// 若触发了向量重建任务，在响应对象中附加 reindex_queued 字段返回 HTTP 201。
	if reindexQueued > 0 {
		httpx.Data(w, http.StatusCreated, struct {
			PublicModel
			// ReindexQueued 本次切换默认 Embedding 模型触发的异步重建入队数。
			ReindexQueued int `json:"reindex_queued"`
		}{PublicModel: localizePublicModel(r, item), ReindexQueued: reindexQueued})
		return
	}
	// 未触发重建时直接返回 HTTP 201 及脱敏模型对象。
	httpx.Data(w, http.StatusCreated, localizePublicModel(r, item))
}

// Update 更新模型配置（Admin）。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 从路径参数解析待更新模型的 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 标识非法时返回 400 INVALID_ID 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "模型标识无效")
		return
	}
	// 声明更新请求参数结构体。
	var input UpdateInput
	// 从请求体解码 JSON 更新载荷。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// 解码失败时返回 400 INVALID_JSON 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 记录更新前的默认 Embedding 模型 ID，用于检测是否切换默认向量模型。
	prevEmbed := h.defaultEmbeddingID(r.Context())
	// 调用服务层在事务内更新目标模型配置。
	item, err := h.svc.Update(r.Context(), id, input)
	// 更新失败时交由统一错误函数响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 检查并按需触发全库向量重建。
	reindexQueued := h.maybeReindexOnEmbeddingChange(r.Context(), prevEmbed)
	// 记录模型更新成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "model.update",
		ResourceType: "ai_model",
		ResourceID:   item.ID.String(),
		ResourceName: item.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新模型配置 " + item.Name,
		Details: map[string]any{
			"provider":         item.Provider,
			"model_identifier": item.ModelIdentifier,
			"model_types":      item.ModelTypes,
			"default_for":      item.DefaultFor,
			"reindex_queued":   reindexQueued,
		},
	})
	// 若触发了重建任务，附加 reindex_queued 字段返回 HTTP 200。
	if reindexQueued > 0 {
		httpx.Data(w, http.StatusOK, struct {
			PublicModel
			// ReindexQueued 本次切换默认 Embedding 模型触发的异步重建入队数。
			ReindexQueued int `json:"reindex_queued"`
		}{PublicModel: localizePublicModel(r, item), ReindexQueued: reindexQueued})
		return
	}
	// 未触发重建时直接返回 HTTP 200 及更新后的脱敏模型对象。
	httpx.Data(w, http.StatusOK, localizePublicModel(r, item))
}

// ReindexAll 手动触发全库有效文档向量索引强制重建（Admin）。
func (h *Handler) ReindexAll(w http.ResponseWriter, r *http.Request) {
	// 未注入重建回调时返回 503。
	if h.onEmbeddingChanged == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "REINDEX_UNAVAILABLE", "索引重建服务未就绪")
		return
	}
	// 确认当前存在可用的默认 Embedding 模型。
	_, hasEmbed, err := h.svc.DefaultEmbedding(r.Context())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if !hasEmbed {
		httpx.Error(w, r, http.StatusBadRequest, "NO_EMBEDDING_MODEL", "请先配置默认 Embedding 向量模型")
		return
	}
	// 调用全库异步重建回调并获取成功入队的文档数。
	queued, err := h.onEmbeddingChanged(r.Context())
	if err != nil {
		slog.Error("manual reindex all failed", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "REINDEX_FAILED", "入队全库重建索引失败")
		return
	}
	// 记录审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "model.reindex_all",
		ResourceType: "document_index",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "手动触发全库向量索引重建",
		Details: map[string]any{
			"reindex_queued": queued,
		},
	})
	// 返回本次成功入队的文档数量。
	httpx.Data(w, http.StatusOK, map[string]any{"reindex_queued": queued})
}

// Delete 删除模型配置（Admin）。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 从路径参数解析待删除模型的 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 标识非法时返回 400 INVALID_ID 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "模型标识无效")
		return
	}
	// 调用服务层删除指定模型记录。
	if err := h.svc.Delete(r.Context(), id); err != nil {
		// 删除失败时输出统一错误响应。
		writeErr(w, r, err)
		return
	}
	// 记录模型删除成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "model.delete",
		ResourceType: "ai_model",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除模型配置",
	})
	// 返回 HTTP 200 与成功确认对象。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Test 探活模型连通性与延迟（Admin）；可选 model_type 参数指定探测单个协议。
func (h *Handler) Test(w http.ResponseWriter, r *http.Request) {
	// 从路径参数解析待探活模型的 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 标识非法时返回 400 INVALID_ID 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "模型标识无效")
		return
	}
	// 优先从查询参数读取待测协议类型并去除首尾空白。
	targetType := strings.TrimSpace(r.URL.Query().Get("model_type"))
	// 若查询参数为空且存在非空请求体，则尝试从 JSON 体中读取 model_type。
	if targetType == "" && r.Body != nil && r.ContentLength != 0 {
		// 声明临时匿名结构体接收可选协议类型字段。
		var body struct {
			// ModelType 指定单独探活的协议类型。
			ModelType string `json:"model_type"`
		}
		// 解码请求体，允许空体触发 io.EOF 而其余解码错误返回 400。
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
			return
		}
		// 去除空白后作为目标协议类型。
		targetType = strings.TrimSpace(body.ModelType)
	}
	// 调用服务层实际发起连通性探活。
	result, err := h.svc.Test(r.Context(), id, targetType)
	// 服务层错误（如模型不存在或协议非法）交由统一错误函数响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 根据探活结果确定审计状态枚举值。
	outcome := audit.OutcomeSuccess
	if !result.OK {
		outcome = audit.OutcomeFailure
	}
	// 记录模型探活审计日志及延迟、协议明细。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "model.test",
		ResourceType: "ai_model",
		ResourceID:   id.String(),
		Outcome:      outcome,
		Summary:      "测试模型连通性",
		Details:      map[string]any{"ok": result.OK, "latency_ms": result.LatencyMs, "model_type": targetType},
	})
	// 按请求语言翻译探活失败信息和维度告警后再返回。
	httpx.Data(w, http.StatusOK, localizeTestResult(r, result))
}

// localizePublicModels 批量翻译模型列表中的维度告警。
func localizePublicModels(r *http.Request, items []PublicModel) {
	for i := range items {
		items[i] = localizePublicModel(r, items[i])
	}
}

// localizePublicModel 按请求语言翻译单个模型的维度告警。
func localizePublicModel(r *http.Request, item PublicModel) PublicModel {
	item.DimWarning = httpx.TranslateUserMessage(r, item.DimWarning)
	return item
}

// localizeTestResult 按请求语言翻译探活结果中的错误信息和维度告警。
func localizeTestResult(r *http.Request, result TestResult) TestResult {
	result.Message = localizeProbeMessage(r, result.Message)
	result.DimWarning = httpx.TranslateUserMessage(r, result.DimWarning)
	for key, item := range result.Results {
		item.Message = localizeProbeMessage(r, item.Message)
		item.DimWarning = httpx.TranslateUserMessage(r, item.DimWarning)
		result.Results[key] = item
	}
	return result
}

// localizeProbeMessage 翻译探活失败信息；多协议拼接时逐段翻译。
func localizeProbeMessage(r *http.Request, message string) string {
	if message == "" {
		return message
	}
	parts := strings.Split(message, "; ")
	for i, part := range parts {
		if proto, rest, ok := strings.Cut(part, ": "); ok && (proto == "chat" || proto == "embedding" || proto == "rerank" || proto == "vlm") {
			parts[i] = proto + ": " + httpx.TranslateUserMessage(r, rest)
			continue
		}
		parts[i] = httpx.TranslateUserMessage(r, part)
	}
	return strings.Join(parts, "; ")
}

// writeErr 将模型配置领域错误映射为统一的 HTTP 状态码与错误响应体。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	// 按错误类型匹配响应状态码与用户可读错误文案。
	switch {
	// 目标模型或路由记录不存在，返回 404。
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "MODEL_NOT_FOUND", "模型配置不存在")
	// 配置参数不合法，返回 400。
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_MODEL", "模型配置参数无效，请检查类型、地址与模型标识")
	// 其余未预期错误记录带 request_id 的错误日志并返回 500。
	default:
		slog.Error("modelcfg error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "模型配置操作失败")
	}
}
