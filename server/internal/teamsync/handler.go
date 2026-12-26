// 文件 handler.go 实现个人资源到团队空间同步的 HTTP 请求处理器与错误响应映射。
package teamsync

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Handler 暴露统一的「个人 -> 团队空间」同步 HTTP 接口。
type Handler struct {
	// svc 为同步业务服务实例。
	svc *Service
}

// NewHandler 创建同步处理器。
func NewHandler(svc *Service) *Handler {
	// 注入同步服务并返回 HTTP 处理器实例。
	return &Handler{svc: svc}
}

// actorFrom 从请求上下文中提取当前登录用户并构造空间访问操作者信息。
func actorFrom(r *http.Request) space.Actor {
	// 读取中间件注入的用户信息（未命中时使用零值）。
	user, _ := middleware.UserFrom(r.Context())
	// 将用户 ID 与全局角色封装为 space.Actor。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// ListLinks 查询某条个人资源已同步到的团队目标及实时状态。
func (h *Handler) ListLinks(w http.ResponseWriter, r *http.Request) {
	// 从查询参数中读取源资源类型。
	sourceKind := r.URL.Query().Get("source_kind")
	// 从查询参数中解析源资源 UUID。
	sourceID, err := uuid.Parse(r.URL.Query().Get("source_id"))
	// UUID 格式无效时返回 400 错误响应。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "源资源标识无效")
		return
	}
	// 调用服务层查询该资源关联的所有同步映射与状态。
	items, err := h.svc.ListLinks(r.Context(), actorFrom(r), sourceKind, sourceID)
	// 查询出错时统一转换为对应 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 状态码及同步映射列表。
	httpx.Data(w, http.StatusOK, items)
}

// Sync 创建或更新单条个人资源到团队空间的同步映射。
func (h *Handler) Sync(w http.ResponseWriter, r *http.Request) {
	// 声明单条同步请求体参数结构体。
	var in SyncInput
	// 反序列化 JSON 请求体。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// JSON 解析失败时返回 400 错误响应。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层执行单条资源同步。
	res, err := h.svc.Sync(r.Context(), actorFrom(r), in)
	// 同步出错时映射为对应 HTTP 状态码与错误信息。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 按请求语言翻译附件复制告警后再返回同步结果。
	res.Warnings = httpx.TranslateUserMessages(r, res.Warnings)
	// 返回 200 状态码及同步结果。
	httpx.Data(w, http.StatusOK, res)
}

// SyncInboxBatch 将多条个人闪念合并并同步到团队空间文档（保留原闪念）。
func (h *Handler) SyncInboxBatch(w http.ResponseWriter, r *http.Request) {
	// 声明闪念批量同步请求体参数结构体。
	var in InboxBatchInput
	// 反序列化 JSON 请求体。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// JSON 解析失败时返回 400 错误响应。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层执行多条闪念合并同步。
	res, err := h.svc.SyncInboxBatch(r.Context(), actorFrom(r), in)
	// 同步出错时映射为对应 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 按请求语言翻译附件复制告警后再返回同步结果。
	res.Warnings = httpx.TranslateUserMessages(r, res.Warnings)
	// 返回 201 创建成功状态码及同步结果。
	httpx.Data(w, http.StatusCreated, res)
}

// UpdateLink 切换某条同步映射的自动同步开关。
func (h *Handler) UpdateLink(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析同步映射 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 标识格式无效时返回 400 错误响应。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "同步映射标识无效")
		return
	}
	// 声明仅包含自动同步开关字段的请求体结构。
	var in struct {
		// AutoSync 控制是否开启自动同步。
		AutoSync bool `json:"auto_sync"`
	}
	// 反序列化 JSON 请求体。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// JSON 解析失败时返回 400 错误响应。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层更新指定同步映射的自动同步设置。
	item, err := h.svc.UpdateAutoSync(r.Context(), actorFrom(r), id, in.AutoSync)
	// 更新出错时映射为对应 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 状态码及更新后的映射对象。
	httpx.Data(w, http.StatusOK, item)
}

// DeleteLink 解除同步映射（保留目标团队空间副本）。
func (h *Handler) DeleteLink(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析同步映射 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 标识格式无效时返回 400 错误响应。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "同步映射标识无效")
		return
	}
	// 调用服务层删除同步映射记录。
	if err := h.svc.DeleteLink(r.Context(), actorFrom(r), id); err != nil {
		// 删除出错时映射为对应 HTTP 错误响应。
		writeErr(w, r, err)
		return
	}
	// 返回 200 状态码与 ok 成功标记。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// writeErr 将同步领域错误映射为统一的 HTTP 状态码与错误响应体。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	// 声明敏感信息扫描错误指针，用于提取扫描详情。
	var scanErr *doc.SecretScanError
	// 若命中敏感凭证扫描阻断错误，返回 409 并附带扫描详情。
	if errors.As(err, &scanErr) {
		httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "检测到疑似敏感凭证或私密连接串，已暂缓同步/发布", scanErr.Result)
		return
	}
	// 根据哨兵错误类型输出对应的状态码与业务错误码。
	switch {
	case errors.Is(err, ErrSyncConflict):
		// 目标内容自上次同步后已被独立修改，返回 409 冲突提示。
		httpx.Error(w, r, http.StatusConflict, "SYNC_CONFLICT", "团队目标自上次同步后已被独立修改，请确认是否覆盖")
	case errors.Is(err, ErrTargetNotTeam):
		// 目标空间非团队共享空间，返回 400 参数错误。
		httpx.Error(w, r, http.StatusBadRequest, "TARGET_NOT_TEAM", "目标必须是团队共享空间")
	case errors.Is(err, ErrForbidden):
		// 操作者无权读取源资源或写入目标空间，返回 403 拒绝访问。
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权同步该资源或写入目标团队空间")
	case errors.Is(err, ErrNotFound):
		// 源资源、映射或目标空间不存在，返回 404 未找到。
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "源资源、同步映射或目标团队空间不存在")
	case errors.Is(err, ErrInvalid):
		// 请求参数校验失败，返回 400 无效请求。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "同步参数无效")
	default:
		// 未分类内部错误记录结构化日志并返回 500，避免暴露底层细节。
		slog.Error("team sync error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "同步失败")
	}
}
