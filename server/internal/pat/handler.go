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
	svc   *Service
	audit *audit.Service
}

// NewHandler 创建 PAT 处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	h.audit = svc
}

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// List 返回当前用户令牌列表。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	items, err := h.svc.List(r.Context(), user.ID)
	if err != nil {
		slog.Error("list tokens error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取访问令牌失败")
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// Create 生成新 PAT 并仅此一次返回明文。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var input CreateInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	res, err := h.svc.Create(r.Context(), actorFrom(r), input)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalid):
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "令牌名称、权限范围或有效期无效")
		case errors.Is(err, ErrForbidden):
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "包含无权访问的空间")
		default:
			slog.Error("create token error", "request_id", httpx.RequestIDFrom(r), "err", err)
			httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "创建访问令牌失败")
		}
		return
	}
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
	httpx.Data(w, http.StatusCreated, res)
}

// Delete 吊销当前用户的指定令牌。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "令牌标识无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	if err := h.svc.Delete(r.Context(), user.ID, id); err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "TOKEN_NOT_FOUND", "令牌不存在")
			return
		}
		slog.Error("delete token error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "吊销令牌失败")
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "security",
		Action:       "pat.delete",
		ResourceType: "pat",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "吊销个人访问令牌",
	})
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}
