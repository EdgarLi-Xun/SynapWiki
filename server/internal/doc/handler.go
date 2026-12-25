package doc

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Handler 暴露文档 HTTP 接口。
type Handler struct {
	svc *Service
}

// NewHandler 创建文档处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// Tree 返回空间目录树。
func (h *Handler) Tree(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	nodes, err := h.svc.Tree(r.Context(), actorFrom(r), spaceID, r.URL.Query().Get("doc_type"))
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, nodes)
}

// Create 新建文档或文件夹。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	var input CreateInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	doc, err := h.svc.Create(r.Context(), actorFrom(r), spaceID, input)
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, doc)
}

// Get 返回文档详情。
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	doc, err := h.svc.Get(r.Context(), actorFrom(r), id)
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, doc)
}

// Update 保存草稿或移动节点。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	var input UpdateInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	doc, err := h.svc.Update(r.Context(), actorFrom(r), id, input)
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, doc)
}

// Delete 软删除文档。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	if err := h.svc.Delete(r.Context(), actorFrom(r), id); err != nil {
		writeDocError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Publish 发布文档。
func (h *Handler) Publish(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	doc, err := h.svc.Publish(r.Context(), actorFrom(r), id)
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, doc)
}

// Reindex 手动重试文档向量化。
func (h *Handler) Reindex(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	doc, err := h.svc.Reindex(r.Context(), actorFrom(r), id)
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, doc)
}

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

func writeDocError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, space.ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "DOC_NOT_FOUND", "文档不存在或无权访问")
	case errors.Is(err, ErrForbidden), errors.Is(err, space.ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权执行该操作")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_DOCUMENT", "文档信息不完整")
	default:
		slog.Error("doc request error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请求参数无效或操作失败")
	}
}
