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
	svc *Service
}

// NewHandler 创建同步处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// ListLinks 查询某条个人资源已同步到的团队目标及实时状态。
func (h *Handler) ListLinks(w http.ResponseWriter, r *http.Request) {
	sourceKind := r.URL.Query().Get("source_kind")
	sourceID, err := uuid.Parse(r.URL.Query().Get("source_id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "源资源标识无效")
		return
	}
	items, err := h.svc.ListLinks(r.Context(), actorFrom(r), sourceKind, sourceID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// Sync 创建或更新单条个人资源到团队空间的同步映射。
func (h *Handler) Sync(w http.ResponseWriter, r *http.Request) {
	var in SyncInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	res, err := h.svc.Sync(r.Context(), actorFrom(r), in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, res)
}

// SyncInboxBatch 将多条个人闪念合并并同步到团队空间文档（保留原闪念）。
func (h *Handler) SyncInboxBatch(w http.ResponseWriter, r *http.Request) {
	var in InboxBatchInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	res, err := h.svc.SyncInboxBatch(r.Context(), actorFrom(r), in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, res)
}

// UpdateLink 切换某条同步映射的自动同步开关。
func (h *Handler) UpdateLink(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "同步映射标识无效")
		return
	}
	var in struct {
		AutoSync bool `json:"auto_sync"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	item, err := h.svc.UpdateAutoSync(r.Context(), actorFrom(r), id, in.AutoSync)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, item)
}

// DeleteLink 解除同步映射（保留目标团队空间副本）。
func (h *Handler) DeleteLink(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "同步映射标识无效")
		return
	}
	if err := h.svc.DeleteLink(r.Context(), actorFrom(r), id); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var scanErr *doc.SecretScanError
	if errors.As(err, &scanErr) {
		httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "检测到疑似敏感凭证或私密连接串，已暂缓同步/发布", scanErr.Result)
		return
	}
	switch {
	case errors.Is(err, ErrSyncConflict):
		httpx.Error(w, r, http.StatusConflict, "SYNC_CONFLICT", "团队目标自上次同步后已被独立修改，请确认是否覆盖")
	case errors.Is(err, ErrTargetNotTeam):
		httpx.Error(w, r, http.StatusBadRequest, "TARGET_NOT_TEAM", "目标必须是团队共享空间")
	case errors.Is(err, ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权同步该资源或写入目标团队空间")
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "源资源、同步映射或目标团队空间不存在")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "同步参数无效")
	default:
		slog.Error("team sync error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "同步失败")
	}
}
