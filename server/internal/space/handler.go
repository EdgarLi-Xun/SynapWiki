// handler.go 定义空间与成员管理的 HTTP 接口处理器、审计记录及错误响应映射。

package space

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
)

// Handler 暴露空间 HTTP 接口。
type Handler struct {
	// svc 提供空间与成员管理的核心业务能力。
	svc *Service
	// audit 用于记录空间与成员变更操作的审计日志。
	audit *audit.Service
}

// NewHandler 创建空间处理器。
func NewHandler(svc *Service) *Handler {
	// 初始化仅绑定业务服务的处理器实例（审计服务需后续通过 SetAudit 注入）。
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 保存审计服务引用，供后续写操作记录审计事件使用。
	h.audit = svc
}

// List 返回分组空间列表。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 使用请求上下文与当前操作者查询按个人/团队分组的可见空间列表。
	grouped, err := h.svc.List(r.Context(), actorFrom(r))
	// 查询失败时返回 500 内部错误响应。
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法读取空间列表")
		return
	}
	// 返回 200 状态码及分组后的空间列表。
	httpx.Data(w, http.StatusOK, grouped)
}

// Create 创建团队空间。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 声明创建团队空间的请求载荷结构。
	var input CreateInput
	// 解析 JSON 请求体，失败则返回 400 错误。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务层创建团队空间并自动将创建者设为空间管理员。
	space, err := h.svc.Create(r.Context(), actorFrom(r), input)
	// 创建失败时交由统一错误映射函数输出 HTTP 错误响应。
	if err != nil {
		writeSpaceError(w, r, err)
		return
	}
	// 记录创建团队空间的成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",                                                            // 审计分类为空间
		Action:       "space.create",                                                     // 审计动作为创建空间
		ResourceType: "space",                                                            // 目标资源类型为空间
		ResourceID:   space.ID.String(),                                                  // 目标空间 ID 字符串
		ResourceName: space.Name,                                                         // 目标空间名称
		Outcome:      audit.OutcomeSuccess,                                               // 操作结果为成功
		Summary:      "创建空间 " + space.Name,                                               // 审计摘要描述
		Details:      map[string]any{"slug": space.Slug, "visibility": space.Visibility}, // 记录空间标识与可见性
	})
	// 返回 201 状态码及新建空间详情。
	httpx.Data(w, http.StatusCreated, space)
}

// Update 更新空间设置。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取并校验空间 UUID。
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	// 空间标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 声明更新空间设置的请求载荷结构。
	var input UpdateInput
	// 解析 JSON 请求体，失败则返回 400 错误。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务层校验管理权限并更新空间设置。
	space, err := h.svc.Update(r.Context(), actorFrom(r), spaceID, input)
	// 更新失败时交由统一错误映射函数输出响应。
	if err != nil {
		writeSpaceError(w, r, err)
		return
	}
	// 记录更新空间设置的成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",                                        // 审计分类为空间
		Action:       "space.update",                                 // 审计动作为更新空间
		ResourceType: "space",                                        // 目标资源类型为空间
		ResourceID:   space.ID.String(),                              // 目标空间 ID 字符串
		ResourceName: space.Name,                                     // 更新后的空间名称
		Outcome:      audit.OutcomeSuccess,                           // 操作结果为成功
		Summary:      "更新空间设置 " + space.Name,                         // 审计摘要描述
		Details:      map[string]any{"visibility": space.Visibility}, // 记录当前可见性
	})
	// 返回 200 状态码及更新后的空间信息。
	httpx.Data(w, http.StatusOK, space)
}

// Delete 删除团队空间（禁止删除个人空间）。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取并校验待删除空间的 UUID。
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	// 空间标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用业务层校验权限与空间类型后执行永久删除。
	deleted, err := h.svc.Delete(r.Context(), actorFrom(r), spaceID)
	// 删除失败时映射并写入对应错误响应。
	if err != nil {
		writeSpaceError(w, r, err)
		return
	}
	// 记录删除团队空间的成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",                              // 审计分类为空间
		Action:       "space.delete",                       // 审计动作为删除空间
		ResourceType: "space",                              // 目标资源类型为空间
		ResourceID:   deleted.ID.String(),                  // 被删除空间 ID 字符串
		ResourceName: deleted.Name,                         // 被删除空间名称
		Outcome:      audit.OutcomeSuccess,                 // 操作结果为成功
		Summary:      "删除团队空间 " + deleted.Name,             // 审计摘要描述
		Details:      map[string]any{"slug": deleted.Slug}, // 记录被删除空间的 slug
	})
	// 返回 200 状态码及确认对象。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// ListMembers 返回空间成员列表。
func (h *Handler) ListMembers(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取并校验空间 UUID。
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	// 空间标识非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用业务层校验访问权限并读取成员列表。
	members, err := h.svc.ListMembers(r.Context(), actorFrom(r), spaceID)
	// 查询失败时输出对应错误响应。
	if err != nil {
		writeSpaceError(w, r, err)
		return
	}
	// 返回 200 状态码及成员列表数据。
	httpx.Data(w, http.StatusOK, members)
}

// CandidateUsers 返回可加入团队空间的候选用户列表。
func (h *Handler) CandidateUsers(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取并校验空间 UUID。
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	// 空间标识非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用业务层获取尚未加入该团队空间的候选用户。
	users, err := h.svc.ListCandidateUsers(r.Context(), actorFrom(r), spaceID)
	// 查询失败时映射并写入错误响应。
	if err != nil {
		writeSpaceError(w, r, err)
		return
	}
	// 返回 200 状态码及候选用户列表。
	httpx.Data(w, http.StatusOK, users)
}

// AddMember 添加团队空间成员。
func (h *Handler) AddMember(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取并校验空间 UUID。
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	// 空间标识非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 声明添加成员的请求载荷结构。
	var input MemberInput
	// 解析 JSON 请求体，失败则返回 400 错误。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务层校验权限并向团队空间添加成员。
	if err := h.svc.AddMember(r.Context(), actorFrom(r), spaceID, input); err != nil {
		writeSpaceError(w, r, err)
		return
	}
	// 记录添加空间成员的成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",                                                                     // 审计分类为空间
		Action:       "space.member_add",                                                          // 审计动作为添加成员
		ResourceType: "space",                                                                     // 目标资源类型为空间
		ResourceID:   spaceID.String(),                                                            // 目标空间 ID 字符串
		Outcome:      audit.OutcomeSuccess,                                                        // 操作结果为成功
		Summary:      "添加空间成员",                                                                    // 审计摘要描述
		Details:      map[string]any{"member_user_id": input.UserID.String(), "role": input.Role}, // 记录新增成员 ID 与角色
	})
	// 返回 200 状态码及确认对象。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// UpdateMember 调整团队空间成员角色。
func (h *Handler) UpdateMember(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取并校验空间 UUID。
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	// 空间标识非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 从路由参数提取并校验目标成员的用户 UUID。
	userID, err := uuid.Parse(chi.URLParam(r, "userId"))
	// 用户标识非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用户标识无效")
		return
	}
	// 声明成员角色变更的请求载荷结构。
	var input UpdateMemberInput
	// 解析 JSON 请求体，失败则返回 400 错误。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务层校验权限并更新成员角色。
	if err := h.svc.UpdateMemberRole(r.Context(), actorFrom(r), spaceID, userID, input); err != nil {
		writeSpaceError(w, r, err)
		return
	}
	// 记录调整成员角色的成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",                                                               // 审计分类为空间
		Action:       "space.member_update",                                                 // 审计动作为更新成员角色
		ResourceType: "space",                                                               // 目标资源类型为空间
		ResourceID:   spaceID.String(),                                                      // 目标空间 ID 字符串
		Outcome:      audit.OutcomeSuccess,                                                  // 操作结果为成功
		Summary:      "调整空间成员角色为 " + input.Role,                                             // 审计摘要描述
		Details:      map[string]any{"member_user_id": userID.String(), "role": input.Role}, // 记录目标成员 ID 与新角色
	})
	// 返回 200 状态码及确认对象。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// RemoveMember 移除团队空间成员。
func (h *Handler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取并校验空间 UUID。
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	// 空间标识非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 从路由参数提取并校验待移除成员的用户 UUID。
	userID, err := uuid.Parse(chi.URLParam(r, "userId"))
	// 用户标识非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用户标识无效")
		return
	}
	// 调用业务层校验权限并移除目标成员。
	if err := h.svc.RemoveMember(r.Context(), actorFrom(r), spaceID, userID); err != nil {
		writeSpaceError(w, r, err)
		return
	}
	// 记录移除空间成员的成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",                                           // 审计分类为空间
		Action:       "space.member_remove",                             // 审计动作为移除成员
		ResourceType: "space",                                           // 目标资源类型为空间
		ResourceID:   spaceID.String(),                                  // 目标空间 ID 字符串
		Outcome:      audit.OutcomeSuccess,                              // 操作结果为成功
		Summary:      "移除空间成员",                                          // 审计摘要描述
		Details:      map[string]any{"member_user_id": userID.String()}, // 记录被移除成员的用户 ID
	})
	// 返回 200 状态码及确认对象。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// actorFrom 从 HTTP 请求上下文中提取当前用户的鉴权快照。
func actorFrom(r *http.Request) Actor {
	// 从认证中间件写入的上下文中读取当前用户（忽略存在性标志）。
	user, _ := middleware.UserFrom(r.Context())
	// 组装并返回包含用户 ID 与全局角色的 Actor。
	return Actor{ID: user.ID, GlobalRole: user.Role}
}

// writeSpaceError 将空间业务层哨兵错误映射为对应的 HTTP 状态码与错误响应。
func writeSpaceError(w http.ResponseWriter, r *http.Request, err error) {
	// 按业务错误类型匹配对应的 HTTP 响应码与前端错误码。
	switch {
	// 空间不存在或当前用户无权访问，返回 404 避免泄露资源存在性。
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
	// 缺乏管理权限或尝试越权操作个人空间，返回 403。
	case errors.Is(err, ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权执行该操作")
	// 空间参数缺失或取值非法，返回 400。
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_SPACE", "空间信息不完整")
	// 空间 slug 或成员记录已存在，返回 409 冲突。
	case errors.Is(err, ErrConflict):
		httpx.Error(w, r, http.StatusConflict, "CONFLICT", "空间或成员已存在")
	// 禁止移除或降级空间拥有者，返回 409 冲突。
	case errors.Is(err, ErrOwnerProtected):
		httpx.Error(w, r, http.StatusConflict, "OWNER_PROTECTED", "不能移除或降级空间拥有者")
	// 目标成员关系不存在，返回 404。
	case errors.Is(err, ErrMemberNotFound):
		httpx.Error(w, r, http.StatusNotFound, "MEMBER_NOT_FOUND", "成员不存在")
	// 添加成员时指定的用户不存在，返回 404。
	case errors.Is(err, ErrUserNotFound):
		httpx.Error(w, r, http.StatusNotFound, "USER_NOT_FOUND", "目标用户不存在")
	// 未分类错误记录结构化错误日志并返回通用 400 响应。
	default:
		slog.Error("space request error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请求参数无效或操作失败")
	}
}
