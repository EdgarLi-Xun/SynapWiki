// Package doc 实现文档目录树维护、增删改查、回收站、发布、敏感信息扫描、新鲜度复审、多语言翻译及在线协作状态等能力。
// 本文件定义文档相关的 HTTP 处理器方法、依赖注入入口及统一错误响应映射逻辑。
package doc

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Handler 暴露文档相关的 HTTP 接口并协调文档业务服务、审计服务与自动同步回调。
type Handler struct {
	// svc 文档核心业务服务，负责权限校验、持久化与领域逻辑。
	svc      *Service
	// audit 审计日志服务，用于记录删除、恢复、彻底删除、发布、复审及废弃等关键操作。
	audit    *audit.Service
	// autoSync 文档更新后自动推送到已绑定团队目标的回调函数；为 nil 时不触发同步。
	autoSync func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID)
}

// NewHandler 创建并返回一个仅挂载核心业务服务的文档处理器实例。
func NewHandler(svc *Service) *Handler {
	// 初始化处理器并保存文档服务引用。
	return &Handler{svc: svc}
}

// SetAudit 为处理器注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 将外部提供的审计服务保存到处理器字段中。
	h.audit = svc
}

// SetAutoSync 注入文档更新后自动推送到已绑定团队目标的回调。
func (h *Handler) SetAutoSync(fn func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID)) {
	// 保存自动同步回调函数，供文档更新接口调用。
	h.autoSync = fn
}

// Tree 返回指定空间的文档目录树，支持按 doc_type 查询参数过滤。
func (h *Handler) Tree(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用业务层获取目录树节点，透传请求上下文、当前操作者及可选文档类型过滤参数。
	nodes, err := h.svc.Tree(r.Context(), actorFrom(r), spaceID, r.URL.Query().Get("doc_type"))
	// 查询失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 返回 200 OK 及目录树节点列表。
	httpx.Data(w, http.StatusOK, nodes)
}

// Create 在指定空间下新建文档或文件夹。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析目标空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 定义创建文档的请求体载荷。
	var input CreateInput
	// 将 JSON 请求体反序列化为 CreateInput 结构体。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// JSON 解析失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务层创建文档或文件夹。
	doc, err := h.svc.Create(r.Context(), actorFrom(r), spaceID, input)
	// 创建失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 返回 201 Created 及新建的文档详情。
	httpx.Data(w, http.StatusCreated, doc)
}

// Get 返回单篇文档的详细信息。
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用业务层校验权限并读取文档详情。
	doc, err := h.svc.Get(r.Context(), actorFrom(r), id)
	// 读取失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 返回 200 OK 及文档详情。
	httpx.Data(w, http.StatusOK, doc)
}

// Update 保存文档草稿内容或移动目录树节点，并在需要时触发自动同步。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 定义更新文档的请求体载荷。
	var input UpdateInput
	// 将 JSON 请求体反序列化为 UpdateInput 结构体。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// JSON 解析失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 从请求上下文中提取当前操作者身份信息。
	actor := actorFrom(r)
	// 调用业务层执行文档更新或节点移动操作。
	doc, err := h.svc.Update(r.Context(), actor, id, input)
	// 更新失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 若已注入自动同步回调，则在更新成功后触发团队目标同步。
	if h.autoSync != nil {
		h.autoSync(r.Context(), actor, "document", doc.ID)
	}
	// 返回 200 OK 及更新后的文档详情。
	httpx.Data(w, http.StatusOK, doc)
}

// Delete 软删除指定文档并记录成功审计日志。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用业务层执行文档软删除操作。
	if err := h.svc.Delete(r.Context(), actorFrom(r), id); err != nil {
		// 删除失败时映射为统一的文档 HTTP 错误响应。
		writeDocError(w, r, err)
		return
	}
	// 记录文档删除成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",          // 审计分类：文档模块。
		Action:       "document.delete",   // 审计动作：删除文档。
		ResourceType: "document",          // 资源类型：文档。
		ResourceID:   id.String(),         // 被删除文档的 UUID 字符串。
		Outcome:      audit.OutcomeSuccess, // 操作结果：成功。
		Summary:      "删除文档",              // 审计摘要描述。
	})
	// 返回 200 OK 及操作确认标记。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// ListTrash 返回指定空间回收站中的已删除文档列表。
func (h *Handler) ListTrash(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用业务层获取该空间的回收站条目列表。
	items, err := h.svc.ListTrash(r.Context(), actorFrom(r), spaceID)
	// 查询失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 返回 200 OK 及回收站列表。
	httpx.Data(w, http.StatusOK, items)
}

// Restore 从回收站恢复已删除的文档或文件夹，并记录审计日志。
func (h *Handler) Restore(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用业务层恢复目标文档或文件夹。
	restored, err := h.svc.Restore(r.Context(), actorFrom(r), id)
	// 恢复失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 记录文档恢复成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",                 // 审计分类：文档模块。
		Action:       "document.restore",         // 审计动作：恢复文档。
		ResourceType: "document",                 // 资源类型：文档。
		ResourceID:   restored.ID.String(),       // 已恢复文档的 UUID 字符串。
		ResourceName: restored.Title,             // 已恢复文档的标题。
		Outcome:      audit.OutcomeSuccess,       // 操作结果：成功。
		Summary:      "从回收站恢复文档 " + restored.Title, // 审计摘要描述。
	})
	// 返回 200 OK 及恢复后的文档信息。
	httpx.Data(w, http.StatusOK, restored)
}

// Purge 彻底删除回收站中的文档（操作不可逆），并记录删除数量到审计日志。
func (h *Handler) Purge(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用业务层彻底清除文档及其子节点，返回实际删除的记录数。
	deletedCount, err := h.svc.Purge(r.Context(), actorFrom(r), id)
	// 彻底删除失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 记录彻底删除成功的审计日志及受影响数量。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",                                // 审计分类：文档模块。
		Action:       "document.purge",                          // 审计动作：彻底删除文档。
		ResourceType: "document",                                // 资源类型：文档。
		ResourceID:   id.String(),                               // 目标文档的 UUID 字符串。
		Outcome:      audit.OutcomeSuccess,                      // 操作结果：成功。
		Summary:      "彻底删除回收站文档",                               // 审计摘要描述。
		Details:      map[string]any{"deleted_count": deletedCount}, // 扩展明细：本次实际删除的文档数。
	})
	// 返回 200 OK、成功标记及实际删除数量。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true, "deleted_count": deletedCount})
}

// Publish 发布文档，支持通过请求体选项跳过敏感信息扫描，并记录审计日志。
func (h *Handler) Publish(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 定义发布接口的可选请求参数。
	var in struct {
		// BypassSecretScan 是否跳过敏感凭证扫描强制发布（true:跳过 false:执行扫描）。
		BypassSecretScan bool `json:"bypass_secret_scan"`
	}
	// 请求体非空时尝试解析可选 JSON 参数，允许空请求体且忽略解析错误以沿用默认值。
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	// 调用业务层按指定选项执行文档发布。
	doc, err := h.svc.PublishWithOptions(r.Context(), actorFrom(r), id, in.BypassSecretScan)
	// 发布失败（如敏感扫描拦截或权限不足）时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 记录文档发布成功的审计日志及是否跳过敏感扫描的标记。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",                                           // 审计分类：文档模块。
		Action:       "document.publish",                                   // 审计动作：发布文档。
		ResourceType: "document",                                           // 资源类型：文档。
		ResourceID:   doc.ID.String(),                                      // 已发布文档的 UUID 字符串。
		ResourceName: doc.Title,                                            // 已发布文档的标题。
		Outcome:      audit.OutcomeSuccess,                                 // 操作结果：成功。
		Summary:      "发布文档 " + doc.Title,                                  // 审计摘要描述。
		Details:      map[string]any{"bypass_secret_scan": in.BypassSecretScan}, // 扩展明细：本次发布是否绕过敏感扫描。
	})
	// 返回 200 OK 及发布后的文档详情。
	httpx.Data(w, http.StatusOK, doc)
}

// Scan 按需对指定文档执行 Secret Scanning（敏感信息扫描）。
func (h *Handler) Scan(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用业务层扫描文档内容中的疑似凭证或私密连接串。
	res, err := h.svc.Scan(r.Context(), actorFrom(r), id)
	// 扫描流程失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 返回 200 OK 及扫描结果详情。
	httpx.Data(w, http.StatusOK, res)
}

// Verify 一键「验证仍有效」并可选更新文档的复审周期天数。
func (h *Handler) Verify(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 定义复审验证的可选请求参数。
	var in struct {
		// ReviewCycleDays 可选的新复审周期天数；为 nil 时保持原有周期不变。
		ReviewCycleDays *int32 `json:"review_cycle_days"`
	}
	// 请求体非空时尝试解析可选 JSON 参数，允许空请求体且忽略解析错误以沿用默认值。
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	// 调用业务层刷新文档新鲜度验证状态及可选复审周期。
	doc, err := h.svc.VerifyFreshness(r.Context(), actorFrom(r), id, in.ReviewCycleDays)
	// 验证失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 记录文档验证仍有效的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",              // 审计分类：文档模块。
		Action:       "document.verify",       // 审计动作：验证文档仍有效。
		ResourceType: "document",              // 资源类型：文档。
		ResourceID:   doc.ID.String(),         // 文档 UUID 字符串。
		ResourceName: doc.Title,               // 文档标题。
		Outcome:      audit.OutcomeSuccess,    // 操作结果：成功。
		Summary:      "验证文档仍有效 " + doc.Title, // 审计摘要描述。
	})
	// 返回 200 OK 及更新后的文档详情。
	httpx.Data(w, http.StatusOK, doc)
}

// Deprecate 将指定文档标记为已废弃，并记录审计日志。
func (h *Handler) Deprecate(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用业务层将文档标记为废弃状态。
	doc, err := h.svc.Deprecate(r.Context(), actorFrom(r), id)
	// 操作失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 记录文档废弃成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",               // 审计分类：文档模块。
		Action:       "document.deprecate",     // 审计动作：废弃文档。
		ResourceType: "document",               // 资源类型：文档。
		ResourceID:   doc.ID.String(),          // 文档 UUID 字符串。
		ResourceName: doc.Title,                // 文档标题。
		Outcome:      audit.OutcomeSuccess,     // 操作结果：成功。
		Summary:      "标记文档为已废弃 " + doc.Title, // 审计摘要描述。
	})
	// 返回 200 OK 及废弃后的文档详情。
	httpx.Data(w, http.StatusOK, doc)
}

// ListStale 返回当前操作者可见的待复核或已废弃文档清单。
func (h *Handler) ListStale(w http.ResponseWriter, r *http.Request) {
	// 调用业务层查询过期/待复核或已废弃的文档列表。
	items, err := h.svc.ListStale(r.Context(), actorFrom(r))
	// 查询失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 返回 200 OK 及文档清单。
	httpx.Data(w, http.StatusOK, items)
}

// Reindex 手动触发或重试指定文档的向量化索引任务。
func (h *Handler) Reindex(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用业务层重新调度文档向量化。
	doc, err := h.svc.Reindex(r.Context(), actorFrom(r), id)
	// 重建索引失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 返回 200 OK 及文档最新状态。
	httpx.Data(w, http.StatusOK, doc)
}

// actorFrom 从请求上下文的登录态信息中构造空间权限校验所需的 Actor。
func actorFrom(r *http.Request) space.Actor {
	// 读取认证中间件写入上下文的用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 组装仅包含用户 ID 与全局角色的 Actor 值对象。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// writeDocError 将文档领域错误统一转换为对应的 HTTP 状态码与错误响应体。
func writeDocError(w http.ResponseWriter, r *http.Request, err error) {
	// 优先检查是否为敏感信息扫描拦截错误，以便附带扫描详情返回。
	var scanErr *SecretScanError
	if errors.As(err, &scanErr) {
		// 命中敏感信息时返回 409 Conflict 并携带扫描结果明细。
		httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "检测到疑似敏感凭证或私密连接串，已暂缓操作", scanErr.Result)
		return
	}
	// 按领域错误类型匹配对应的 HTTP 状态码、错误码与中文提示。
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, space.ErrNotFound):
		// 文档或所属空间不存在，或无可见权限。
		httpx.Error(w, r, http.StatusNotFound, "DOC_NOT_FOUND", "文档不存在或无权访问")
	case errors.Is(err, ErrForbidden), errors.Is(err, space.ErrForbidden):
		// 当前操作者缺少执行权限。
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权执行该操作")
	case errors.Is(err, ErrInvalid):
		// 文档字段校验未通过或信息不完整。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_DOCUMENT", "文档信息不完整")
	case errors.Is(err, ErrVersionConflict):
		// 乐观锁版本冲突，提示用户先刷新再保存。
		httpx.Error(w, r, http.StatusConflict, "DOC_VERSION_CONFLICT", "文档已被其他人修改，请先刷新最新版本后再保存")
	case errors.Is(err, ErrConflict):
		// slug 或其他唯一标识冲突，记录告警日志并返回 409。
		slog.Warn("doc conflict error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusConflict, "DOC_CONFLICT", "文档标识冲突，请重试")
	default:
		// 其余未显式分类的错误记录错误日志并统一返回 400。
		slog.Error("doc request error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请求参数无效或操作失败")
	}
}
