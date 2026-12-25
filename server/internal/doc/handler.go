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

// Handler 暴露文档 HTTP 接口。
type Handler struct {
	svc      *Service
	audit    *audit.Service
	autoSync func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID)
}

// NewHandler 创建文档处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	h.audit = svc
}

// SetAutoSync 注入文档更新后自动推送到已绑定团队目标的回调。
func (h *Handler) SetAutoSync(fn func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID)) {
	h.autoSync = fn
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
	actor := actorFrom(r)
	doc, err := h.svc.Update(r.Context(), actor, id, input)
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	if h.autoSync != nil {
		h.autoSync(r.Context(), actor, "document", doc.ID)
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
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "document.delete",
		ResourceType: "document",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除文档",
	})
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Publish 发布文档。
func (h *Handler) Publish(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	var in struct {
		BypassSecretScan bool `json:"bypass_secret_scan"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	doc, err := h.svc.PublishWithOptions(r.Context(), actorFrom(r), id, in.BypassSecretScan)
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "document.publish",
		ResourceType: "document",
		ResourceID:   doc.ID.String(),
		ResourceName: doc.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "发布文档 " + doc.Title,
		Details:      map[string]any{"bypass_secret_scan": in.BypassSecretScan},
	})
	httpx.Data(w, http.StatusOK, doc)
}

// Scan 按需执行文档 Secret Scanning。
func (h *Handler) Scan(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	res, err := h.svc.Scan(r.Context(), actorFrom(r), id)
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, res)
}

// Verify 一键「验证仍有效」并可选更新复审周期天数。
func (h *Handler) Verify(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	var in struct {
		ReviewCycleDays *int32 `json:"review_cycle_days"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	doc, err := h.svc.VerifyFreshness(r.Context(), actorFrom(r), id, in.ReviewCycleDays)
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "document.verify",
		ResourceType: "document",
		ResourceID:   doc.ID.String(),
		ResourceName: doc.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "验证文档仍有效 " + doc.Title,
	})
	httpx.Data(w, http.StatusOK, doc)
}

// Deprecate 标记文档为已废弃。
func (h *Handler) Deprecate(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	doc, err := h.svc.Deprecate(r.Context(), actorFrom(r), id)
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "document.deprecate",
		ResourceType: "document",
		ResourceID:   doc.ID.String(),
		ResourceName: doc.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "标记文档为已废弃 " + doc.Title,
	})
	httpx.Data(w, http.StatusOK, doc)
}

// ListStale 返回待复核或已废弃文档清单。
func (h *Handler) ListStale(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.ListStale(r.Context(), actorFrom(r))
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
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
	var scanErr *SecretScanError
	if errors.As(err, &scanErr) {
		httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "检测到疑似敏感凭证或私密连接串，已暂缓操作", scanErr.Result)
		return
	}
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, space.ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "DOC_NOT_FOUND", "文档不存在或无权访问")
	case errors.Is(err, ErrForbidden), errors.Is(err, space.ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权执行该操作")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_DOCUMENT", "文档信息不完整")
	case errors.Is(err, ErrConflict):
		slog.Warn("doc conflict error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusConflict, "DOC_CONFLICT", "文档标识冲突，请重试")
	default:
		slog.Error("doc request error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请求参数无效或操作失败")
	}
}
