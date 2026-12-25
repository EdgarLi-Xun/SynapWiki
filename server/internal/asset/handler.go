package asset

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Handler 处理附件上传与鉴权读取。
type Handler struct {
	rt     *runtime.Runtime
	spaces *space.Service
	store  storage.Store
}

// NewHandler 创建附件处理器。
func NewHandler(rt *runtime.Runtime, spaces *space.Service, store storage.Store) *Handler {
	return &Handler{rt: rt, spaces: spaces, store: store}
}

// Upload 上传图片并返回可引用地址。
func (h *Handler) Upload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "无法解析上传内容")
		return
	}
	spaceID, err := uuid.Parse(r.FormValue("space_id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	actor := space.Actor{ID: user.ID, GlobalRole: user.Role}
	sp, member, err := h.spaces.ResolveAccess(r.Context(), actor, spaceID)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
		return
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权上传附件")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "缺少文件")
		return
	}
	defer file.Close()

	var documentID pgtype.UUID
	if raw := strings.TrimSpace(r.FormValue("document_id")); raw != "" {
		id, parseErr := uuid.Parse(raw)
		if parseErr != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
			return
		}
		targetDoc, docErr := h.rt.Queries().GetDocumentByID(r.Context(), id)
		if docErr != nil || targetDoc.SpaceID != spaceID {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_DOCUMENT", "文档不存在或不属于当前空间")
			return
		}
		documentID = pgtype.UUID{Bytes: id, Valid: true}
	}

	key, size, detectedType, err := h.store.Save(r.Context(), file, header.Filename, header.Header.Get("Content-Type"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "仅支持 PNG/JPEG/GIF/WebP 图片且不超过 10MB")
		return
	}
	safeName := sanitizeFilename(header.Filename)
	created, err := h.rt.Queries().CreateAttachment(r.Context(), dbgen.CreateAttachmentParams{
		SpaceID:     spaceID,
		DocumentID:  documentID,
		Filename:    safeName,
		ContentType: detectedType,
		SizeBytes:   size,
		StorageKey:  key,
		CreatedBy:   user.ID,
	})
	if err != nil {
		_ = h.store.Delete(key)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法保存附件记录")
		return
	}
	httpx.Data(w, http.StatusCreated, map[string]any{
		"id":  created.ID,
		"url": "/api/v1/assets/" + created.ID.String(),
	})
}

func sanitizeFilename(raw string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	if base == "" || base == "." || base == "/" {
		return "image"
	}
	runes := []rune(base)
	if len(runes) > 200 {
		return string(runes[:200])
	}
	return base
}

// Get 鉴权读取附件。公开文档图片的匿名读取留到公开站阶段。
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "附件标识无效")
		return
	}
	item, err := h.rt.Queries().GetAttachmentByID(r.Context(), id)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	actor := space.Actor{ID: user.ID, GlobalRole: user.Role}
	if _, _, err := h.spaces.ResolveAccess(r.Context(), actor, item.SpaceID); err != nil {
		httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		return
	}
	file, contentType, err := h.store.Open(item.StorageKey)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		return
	}
	defer file.Close()
	if item.ContentType != "" {
		contentType = item.ContentType
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, file)
}

// StorageUsage 返回指定空间的附件存储占用与配额（默认 500 MiB，可由 SPACE_STORAGE_QUOTA_MB 覆盖）。
func (h *Handler) StorageUsage(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	actor := space.Actor{ID: user.ID, GlobalRole: user.Role}
	if _, _, err := h.spaces.ResolveAccess(r.Context(), actor, spaceID); err != nil {
		httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
		return
	}
	var usedBytes int64
	var fileCount int64
	if err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT COALESCE(SUM(size_bytes), 0), COUNT(*) FROM attachments WHERE space_id = $1
	`, spaceID).Scan(&usedBytes, &fileCount); err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取存储统计失败")
		return
	}
	quotaMB := int64(500)
	if raw := strings.TrimSpace(os.Getenv("SPACE_STORAGE_QUOTA_MB")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			quotaMB = n
		}
	}
	httpx.Data(w, http.StatusOK, map[string]any{
		"used_bytes":  usedBytes,
		"file_count":  fileCount,
		"quota_bytes": quotaMB << 20,
	})
}
