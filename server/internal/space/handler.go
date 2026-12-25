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
	svc   *Service
	audit *audit.Service
}

// NewHandler 创建空间处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	h.audit = svc
}

// List 返回分组空间列表。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	grouped, err := h.svc.List(r.Context(), actorFrom(r))
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法读取空间列表")
		return
	}
	httpx.Data(w, http.StatusOK, grouped)
}

// Create 创建团队空间。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var input CreateInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	space, err := h.svc.Create(r.Context(), actorFrom(r), input)
	if err != nil {
		writeSpaceError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",
		Action:       "space.create",
		ResourceType: "space",
		ResourceID:   space.ID.String(),
		ResourceName: space.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "创建空间 " + space.Name,
		Details:      map[string]any{"slug": space.Slug, "visibility": space.Visibility},
	})
	httpx.Data(w, http.StatusCreated, space)
}

// Update 更新空间设置。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	var input UpdateInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	space, err := h.svc.Update(r.Context(), actorFrom(r), spaceID, input)
	if err != nil {
		writeSpaceError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",
		Action:       "space.update",
		ResourceType: "space",
		ResourceID:   space.ID.String(),
		ResourceName: space.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新空间设置 " + space.Name,
		Details:      map[string]any{"visibility": space.Visibility},
	})
	httpx.Data(w, http.StatusOK, space)
}

// ListMembers 返回空间成员列表。
func (h *Handler) ListMembers(w http.ResponseWriter, r *http.Request) {
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	members, err := h.svc.ListMembers(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		writeSpaceError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, members)
}

// CandidateUsers 返回可加入团队空间的候选用户列表。
func (h *Handler) CandidateUsers(w http.ResponseWriter, r *http.Request) {
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	users, err := h.svc.ListCandidateUsers(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		writeSpaceError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, users)
}

// AddMember 添加团队空间成员。
func (h *Handler) AddMember(w http.ResponseWriter, r *http.Request) {
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	var input MemberInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	if err := h.svc.AddMember(r.Context(), actorFrom(r), spaceID, input); err != nil {
		writeSpaceError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",
		Action:       "space.member_add",
		ResourceType: "space",
		ResourceID:   spaceID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "添加空间成员",
		Details:      map[string]any{"member_user_id": input.UserID.String(), "role": input.Role},
	})
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// UpdateMember 调整团队空间成员角色。
func (h *Handler) UpdateMember(w http.ResponseWriter, r *http.Request) {
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	userID, err := uuid.Parse(chi.URLParam(r, "userId"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用户标识无效")
		return
	}
	var input UpdateMemberInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	if err := h.svc.UpdateMemberRole(r.Context(), actorFrom(r), spaceID, userID, input); err != nil {
		writeSpaceError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",
		Action:       "space.member_update",
		ResourceType: "space",
		ResourceID:   spaceID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "调整空间成员角色为 " + input.Role,
		Details:      map[string]any{"member_user_id": userID.String(), "role": input.Role},
	})
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// RemoveMember 移除团队空间成员。
func (h *Handler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	spaceID, err := ParseID(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	userID, err := uuid.Parse(chi.URLParam(r, "userId"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用户标识无效")
		return
	}
	if err := h.svc.RemoveMember(r.Context(), actorFrom(r), spaceID, userID); err != nil {
		writeSpaceError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "space",
		Action:       "space.member_remove",
		ResourceType: "space",
		ResourceID:   spaceID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "移除空间成员",
		Details:      map[string]any{"member_user_id": userID.String()},
	})
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func actorFrom(r *http.Request) Actor {
	user, _ := middleware.UserFrom(r.Context())
	return Actor{ID: user.ID, GlobalRole: user.Role}
}

func writeSpaceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
	case errors.Is(err, ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权执行该操作")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_SPACE", "空间信息不完整")
	case errors.Is(err, ErrConflict):
		httpx.Error(w, r, http.StatusConflict, "CONFLICT", "空间或成员已存在")
	case errors.Is(err, ErrOwnerProtected):
		httpx.Error(w, r, http.StatusConflict, "OWNER_PROTECTED", "不能移除或降级空间拥有者")
	case errors.Is(err, ErrMemberNotFound):
		httpx.Error(w, r, http.StatusNotFound, "MEMBER_NOT_FOUND", "成员不存在")
	case errors.Is(err, ErrUserNotFound):
		httpx.Error(w, r, http.StatusNotFound, "USER_NOT_FOUND", "目标用户不存在")
	default:
		slog.Error("space request error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请求参数无效或操作失败")
	}
}
