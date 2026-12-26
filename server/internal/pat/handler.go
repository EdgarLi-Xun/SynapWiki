// Package pat 提供个人访问令牌（PAT）的管理接口、范围校验与主体解析能力。
package pat

import (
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

// Handler 暴露 PAT 个人访问令牌管理接口。
type Handler struct {
	svc   *Service       // 提供 PAT 的业务处理与数据库持久化能力。
	audit *audit.Service // 用于记录令牌创建与吊销等安全审计日志（可为空，由 RecordFromRequest 判空）。
}

// NewHandler 创建 PAT 处理器。
func NewHandler(svc *Service) *Handler {
	// 初始化仅绑定业务服务的处理器实例。
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 将审计服务引用保存到处理器字段。
	h.audit = svc
}

// actorFrom 从请求上下文提取当前已认证用户并构造空间访问主体。
func actorFrom(r *http.Request) space.Actor {
	// 读取鉴权中间件注入的用户信息（调用前已由路由中间件保证认证）。
	user, _ := middleware.UserFrom(r.Context())
	// 封装为用户 ID 与全局角色组成的 space.Actor。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// List 返回当前用户令牌列表。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 从上下文取得当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 查询该用户名下的全部 PAT 元信息列表。
	items, err := h.svc.List(r.Context(), user.ID)
	// 查询失败时记录错误日志并返回 500。
	if err != nil {
		slog.Error("list tokens error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取访问令牌失败")
		return
	}
	// 以 200 OK 返回令牌元信息数组。
	httpx.Data(w, http.StatusOK, items)
}

// Create 生成新 PAT 并仅此一次返回明文。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 定义接收创建请求的输入结构体。
	var input CreateInput
	// 反序列化 JSON 请求体。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// JSON 格式无效时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务服务校验参数并创建令牌。
	res, err := h.svc.Create(r.Context(), actorFrom(r), input)
	// 按业务错误类型映射对应的 HTTP 状态码。
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalid):
			// 名称、scope 或有效期不合法时返回 400。
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "令牌名称、权限范围或有效期无效")
		case errors.Is(err, ErrForbidden):
			// 请求中包含无权访问的空间时返回 403。
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "包含无权访问的空间")
		default:
			// 其他未预期错误记录日志并返回 500。
			slog.Error("create token error", "request_id", httpx.RequestIDFrom(r), "err", err)
			httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "创建访问令牌失败")
		}
		return
	}
	// 记录创建 PAT 的安全审计事件（仅记录 scopes 与前缀，不记录明文）。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "security",
		Action:       "pat.create",
		ResourceType: "pat",
		ResourceID:   res.ID.String(),
		ResourceName: res.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "创建个人访问令牌 " + res.Name,
		Details:      map[string]any{"scopes": res.Scopes, "prefix": res.TokenPrefix},
	})
	// 以 201 Created 返回包含一次性明文令牌的结果。
	httpx.Data(w, http.StatusCreated, res)
}

// Delete 吊销当前用户的指定令牌。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数 id 为 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 令牌 ID 不是合法 UUID 时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "令牌标识无效")
		return
	}
	// 读取当前登录用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 调用业务服务删除属于当前用户的指定令牌。
	if err := h.svc.Delete(r.Context(), user.ID, id); err != nil {
		// 令牌不存在或不属于当前用户时返回 404。
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "TOKEN_NOT_FOUND", "令牌不存在")
			return
		}
		// 其他数据库错误记录日志并返回 500。
		slog.Error("delete token error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "吊销令牌失败")
		return
	}
	// 记录吊销 PAT 的安全审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "security",
		Action:       "pat.delete",
		ResourceType: "pat",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "吊销个人访问令牌",
	})
	// 返回操作成功标识。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}
