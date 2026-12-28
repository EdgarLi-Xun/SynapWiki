// Package asset 提供空间附件的上传、鉴权读取、元信息查询、删除与存储占用统计 HTTP 接口。
package asset

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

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

// Handler 处理附件上传、鉴权读取与空间存储配额统计。
type Handler struct {
	// rt 提供数据库连接池与查询入口。
	rt *runtime.Runtime
	// spaces 负责解析空间访问权限与成员信息。
	spaces *space.Service
	// store 负责附件二进制文件的写入、打开与删除。
	store storage.Store
}

// NewHandler 创建附件处理器实例。
func NewHandler(rt *runtime.Runtime, spaces *space.Service, store storage.Store) *Handler {
	// 组装运行时、空间服务与文件存储依赖并返回处理器。
	return &Handler{rt: rt, spaces: spaces, store: store}
}

// Upload 上传附件并返回可供前端引用的相对访问地址与元信息。
func (h *Handler) Upload(w http.ResponseWriter, r *http.Request) {
	// 限制整个请求体大小，预留 1 MiB multipart 封装开销，防止超大请求耗尽内存。
	maxBytes := storage.MaxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+(1<<20))
	// 内存中最多缓冲 8 MiB，超出部分落到临时文件，避免大文件整包进内存。
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		if isMaxBytesError(err) {
			httpx.Error(w, r, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", uploadRejectMessage())
			return
		}
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "无法解析上传内容")
		return
	}
	// 从表单字段解析目标空间 UUID。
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
		if strings.Contains(err.Error(), "file too large") {
			httpx.Error(w, r, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", uploadRejectMessage())
			return
		}
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", uploadRejectMessage())
		return
	}
	safeName := SanitizeFilename(header.Filename)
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
		"id":           created.ID,
		"url":          "/api/v1/assets/" + created.ID.String(),
		"filename":     created.Filename,
		"content_type": created.ContentType,
		"size_bytes":   created.SizeBytes,
	})
}

// uploadRejectMessage 返回面向调用方的上传失败说明，包含当前大小上限。
func uploadRejectMessage() string {
	mb := storage.MaxUploadBytes() >> 20
	return fmt.Sprintf("仅支持图片、PDF、Office 文档与常见文本附件，且不超过 %dMB", mb)
}

// isMaxBytesError 判断错误是否由请求体超过 MaxBytesReader 上限引起。
func isMaxBytesError(err error) bool {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return true
	}
	return err != nil && strings.Contains(err.Error(), "http: request body too large")
}

// SanitizeFilename 清洗上传文件名，剥离路径前缀并将长度限制在 200 个 Unicode 字符以内。
func SanitizeFilename(raw string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	if base == "" || base == "." || base == "/" {
		return "file"
	}
	runes := []rune(base)
	if len(runes) > 200 {
		return string(runes[:200])
	}
	return base
}

// Get 鉴权读取附件内容，优先使用 ServeContent 支持 Range 分片。
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	item, ok := h.loadReadableAttachment(w, r)
	if !ok {
		return
	}
	if err := ServeStoredFile(w, r, h.store, item.StorageKey, item.Filename, item.ContentType, "private"); err != nil {
		httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
	}
}

// Meta 返回单个附件的公开元信息，不含存储键等内部字段。
func (h *Handler) Meta(w http.ResponseWriter, r *http.Request) {
	item, ok := h.loadReadableAttachment(w, r)
	if !ok {
		return
	}
	httpx.Data(w, http.StatusOK, attachmentMeta(item, "/api/v1/assets/"+item.ID.String()))
}

// ListByDocument 返回指定文档关联的全部附件，按创建时间倒序。
func (h *Handler) ListByDocument(w http.ResponseWriter, r *http.Request) {
	docID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	doc, err := h.rt.Queries().GetDocumentByID(r.Context(), docID)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "DOC_NOT_FOUND", "文档不存在或无权访问")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	actor := space.Actor{ID: user.ID, GlobalRole: user.Role}
	if _, _, err := h.spaces.ResolveAccess(r.Context(), actor, doc.SpaceID); err != nil {
		httpx.Error(w, r, http.StatusNotFound, "DOC_NOT_FOUND", "文档不存在或无权访问")
		return
	}
	rows, err := h.rt.Queries().ListAttachmentsByDocument(r.Context(), pgtype.UUID{Bytes: docID, Valid: true})
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取附件列表失败")
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, item := range rows {
		out = append(out, attachmentMeta(item, "/api/v1/assets/"+item.ID.String()))
	}
	httpx.Data(w, http.StatusOK, out)
}

// Delete 校验空间写权限后删除附件记录并清理磁盘文件。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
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
	sp, member, err := h.spaces.ResolveAccess(r.Context(), actor, item.SpaceID)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		return
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权删除附件")
		return
	}
	deleted, err := h.rt.Queries().DeleteAttachment(r.Context(), id)
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "删除附件失败")
		return
	}
	_ = h.store.Delete(deleted.StorageKey)
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// loadReadableAttachment 解析附件 ID 并校验当前用户对所属空间的读取权限。
func (h *Handler) loadReadableAttachment(w http.ResponseWriter, r *http.Request) (dbgen.Attachment, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "附件标识无效")
		return dbgen.Attachment{}, false
	}
	item, err := h.rt.Queries().GetAttachmentByID(r.Context(), id)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		return dbgen.Attachment{}, false
	}
	user, _ := middleware.UserFrom(r.Context())
	actor := space.Actor{ID: user.ID, GlobalRole: user.Role}
	if _, _, err := h.spaces.ResolveAccess(r.Context(), actor, item.SpaceID); err != nil {
		httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		return dbgen.Attachment{}, false
	}
	return item, true
}

// attachmentMeta 组装站内附件元信息响应。
func attachmentMeta(item dbgen.Attachment, url string) map[string]any {
	var documentID any
	if item.DocumentID.Valid {
		documentID = uuid.UUID(item.DocumentID.Bytes).String()
	}
	created := ""
	if item.CreatedAt.Valid {
		created = item.CreatedAt.Time.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"id":           item.ID,
		"space_id":     item.SpaceID,
		"document_id":  documentID,
		"filename":     item.Filename,
		"content_type": item.ContentType,
		"size_bytes":   item.SizeBytes,
		"url":          url,
		"created_at":   created,
	}
}

// StorageUsage 返回指定空间的附件存储占用与配额（默认 500 MiB，可由环境变量 SPACE_STORAGE_QUOTA_MB 覆盖）。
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
