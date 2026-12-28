// 本文件实现公开空间与外链分享的附件读取、元信息查询、归属隔离与 SSR 附件区渲染。
package publicsite

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/asset"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/share"
)

// reAssetID 匹配正文中的附件 UUID，用于分享页归属判断与预览脚本注入。
var reAssetID = regexp.MustCompile(`/assets/([0-9a-fA-F-]{36})`)

// publicAttachment 表示公开页附件区所需的最小附件视图。
type publicAttachment struct {
	// ID 为附件主键。
	ID uuid.UUID
	// Filename 为原始文件名。
	Filename string
	// ContentType 为探测后的 MIME 类型。
	ContentType string
	// SizeBytes 为文件大小。
	SizeBytes int64
}

// shareLink 表示一次分享访问所需的链接状态。
type shareLink struct {
	// Token 为分享访问令牌。
	Token string
	// TargetType 为分享目标类型：document / space / roadmap。
	TargetType string
	// TargetID 为分享目标主键。
	TargetID uuid.UUID
	// PasswordHash 为可选访问密码哈希。
	PasswordHash *string
}

// storedAttachment 表示从数据库读出的附件存储记录。
type storedAttachment struct {
	// ID 为附件主键。
	ID uuid.UUID
	// SpaceID 为附件所属空间。
	SpaceID uuid.UUID
	// DocumentID 为可选关联文档；未关联时 Valid=false。
	DocumentID uuid.UUID
	// DocumentValid 表示 DocumentID 是否有效。
	DocumentValid bool
	// Filename 为原始文件名。
	Filename string
	// ContentType 为 MIME 类型。
	ContentType string
	// SizeBytes 为文件大小。
	SizeBytes int64
	// StorageKey 为底层存储键，禁止返回给公开客户端。
	StorageKey string
}

// isPublicStaticAssetPath 判断自定义域名请求是否应直接放行给静态资源处理器。
func isPublicStaticAssetPath(path string) bool {
	return strings.HasPrefix(path, "/assets/") ||
		path == "/public-preview.js" ||
		path == "/public-preview.css" ||
		path == "/favicon.png" ||
		path == "/apple-touch-icon.png" ||
		path == "/favicon.ico"
}

// ShareAssetAllowed 判断分享访客是否允许读取指定附件，防止跨文档枚举。
func ShareAssetAllowed(targetType string, targetID uuid.UUID, item storedAttachment, docSpaceID, docID uuid.UUID, contentMD string) bool {
	switch targetType {
	case "space":
		// 空间分享仅放行同空间附件。
		return item.SpaceID == targetID
	case "document":
		// 文档分享必须同属该文档空间。
		if item.SpaceID != docSpaceID {
			return false
		}
		// 直接挂在该文档下的附件放行。
		if item.DocumentValid && item.DocumentID == docID {
			return true
		}
		// 正文引用了该附件 ID 时也放行，兼容仅插入链接未回写 document_id 的情况。
		return strings.Contains(strings.ToLower(contentMD), strings.ToLower(item.ID.String()))
	default:
		// 路线图等其他分享类型默认拒绝附件读取。
		return false
	}
}

// loadShareLink 加载并校验分享链接是否存在、未撤销且未过期。
func (h *Handler) loadShareLink(r *http.Request, token string) (shareLink, bool) {
	var item shareLink
	item.Token = token
	var expiresAt *time.Time
	var revokedAt *time.Time
	err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT target_type, target_id, password_hash, expires_at, revoked_at
		FROM share_links WHERE token = $1
	`, token).Scan(&item.TargetType, &item.TargetID, &item.PasswordHash, &expiresAt, &revokedAt)
	if err != nil || revokedAt != nil || (expiresAt != nil && expiresAt.Before(time.Now())) {
		return shareLink{}, false
	}
	return item, true
}

// shareSessionOK 在分享设置了密码时校验会话头或 Cookie。
func (h *Handler) shareSessionOK(r *http.Request, link shareLink) bool {
	if link.PasswordHash == nil || *link.PasswordHash == "" {
		return true
	}
	session := r.Header.Get("X-Share-Session")
	if session == "" {
		if c, err := r.Cookie("sw_share_" + tokenPrefix(link.Token)); err == nil {
			session = c.Value
		}
	}
	return share.VerifyShareSession(h.cfg.JWTSecret, link.Token, session)
}

// tokenPrefix 返回分享 Cookie 名称使用的令牌前缀。
func tokenPrefix(token string) string {
	if len(token) < 8 {
		return token
	}
	return token[:8]
}

// loadStoredAttachment 按 ID 读取附件存储记录。
func (h *Handler) loadStoredAttachment(r *http.Request, assetID uuid.UUID) (storedAttachment, bool) {
	var item storedAttachment
	var docID *uuid.UUID
	err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT id, space_id, document_id, filename, content_type, size_bytes, storage_key
		FROM attachments WHERE id = $1
	`, assetID).Scan(&item.ID, &item.SpaceID, &docID, &item.Filename, &item.ContentType, &item.SizeBytes, &item.StorageKey)
	if err != nil {
		return storedAttachment{}, false
	}
	if docID != nil {
		item.DocumentID = *docID
		item.DocumentValid = true
	}
	return item, true
}

// ServePublicAsset 仅允许读取公开空间内已存在的附件，并支持 Range 与下载参数。
func (h *Handler) ServePublicAsset(w http.ResponseWriter, r *http.Request) {
	sp, item, ok := h.resolvePublicAsset(w, r)
	if !ok {
		return
	}
	_ = sp
	if err := asset.ServeStoredFile(w, r, h.store, item.StorageKey, item.Filename, item.ContentType, "public, max-age=300"); err != nil {
		http.NotFound(w, r)
	}
}

// ServePublicAssetMeta 返回公开空间附件的最小元信息。
func (h *Handler) ServePublicAssetMeta(w http.ResponseWriter, r *http.Request) {
	sp, item, ok := h.resolvePublicAsset(w, r)
	if !ok {
		return
	}
	writePublicJSON(w, map[string]any{
		"id":           item.ID,
		"filename":     item.Filename,
		"content_type": item.ContentType,
		"size_bytes":   item.SizeBytes,
		"url":          "/p/" + sp.Slug + "/assets/" + item.ID.String(),
	})
}

// resolvePublicAsset 校验公开空间与附件归属。
func (h *Handler) resolvePublicAsset(w http.ResponseWriter, r *http.Request) (publicSpace, storedAttachment, bool) {
	sp, ok := h.loadPublicSpace(r, chi.URLParam(r, "slug"))
	if !ok {
		http.NotFound(w, r)
		return publicSpace{}, storedAttachment{}, false
	}
	assetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return publicSpace{}, storedAttachment{}, false
	}
	item, found := h.loadStoredAttachment(r, assetID)
	if !found || item.SpaceID != sp.ID {
		http.NotFound(w, r)
		return publicSpace{}, storedAttachment{}, false
	}
	return sp, item, true
}

// ServeShareAsset 在分享鉴权与归属隔离通过后输出附件内容。
func (h *Handler) ServeShareAsset(w http.ResponseWriter, r *http.Request) {
	_, item, ok := h.resolveShareAsset(w, r)
	if !ok {
		return
	}
	if err := asset.ServeStoredFile(w, r, h.store, item.StorageKey, item.Filename, item.ContentType, "private"); err != nil {
		http.NotFound(w, r)
	}
}

// ServeShareAssetMeta 返回分享页附件的最小元信息。
func (h *Handler) ServeShareAssetMeta(w http.ResponseWriter, r *http.Request) {
	link, item, ok := h.resolveShareAsset(w, r)
	if !ok {
		return
	}
	writePublicJSON(w, map[string]any{
		"id":           item.ID,
		"filename":     item.Filename,
		"content_type": item.ContentType,
		"size_bytes":   item.SizeBytes,
		"url":          "/s/" + link.Token + "/assets/" + item.ID.String(),
	})
}

// resolveShareAsset 校验分享有效性、密码会话与附件归属。
func (h *Handler) resolveShareAsset(w http.ResponseWriter, r *http.Request) (shareLink, storedAttachment, bool) {
	token := chi.URLParam(r, "token")
	link, ok := h.loadShareLink(r, token)
	if !ok {
		http.NotFound(w, r)
		return shareLink{}, storedAttachment{}, false
	}
	if !h.shareSessionOK(r, link) {
		http.Error(w, getPublicTexts(resolvePublicLocale(r)).ErrShareAuthReq, http.StatusUnauthorized)
		return shareLink{}, storedAttachment{}, false
	}
	assetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return shareLink{}, storedAttachment{}, false
	}
	item, found := h.loadStoredAttachment(r, assetID)
	if !found {
		http.NotFound(w, r)
		return shareLink{}, storedAttachment{}, false
	}
	var docSpace, docID uuid.UUID
	var contentMD string
	if link.TargetType == "document" {
		if err := h.rt.Pool().QueryRow(r.Context(), `
			SELECT space_id, content_md FROM documents WHERE id = $1 AND deleted_at IS NULL
		`, link.TargetID).Scan(&docSpace, &contentMD); err != nil {
			http.NotFound(w, r)
			return shareLink{}, storedAttachment{}, false
		}
		docID = link.TargetID
	}
	if !ShareAssetAllowed(link.TargetType, link.TargetID, item, docSpace, docID, contentMD) {
		http.NotFound(w, r)
		return shareLink{}, storedAttachment{}, false
	}
	return link, item, true
}

// listDocumentAttachments 查询文档关联的附件列表。
func (h *Handler) listDocumentAttachments(r *http.Request, spaceID, docID uuid.UUID) []publicAttachment {
	rows, err := h.rt.Pool().Query(r.Context(), `
		SELECT id, filename, content_type, size_bytes
		FROM attachments
		WHERE space_id = $1 AND document_id = $2
		ORDER BY created_at DESC
	`, spaceID, docID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []publicAttachment{}
	for rows.Next() {
		var item publicAttachment
		if err := rows.Scan(&item.ID, &item.Filename, &item.ContentType, &item.SizeBytes); err != nil {
			return out
		}
		out = append(out, item)
	}
	return out
}

// attachmentsFingerprint 生成附件列表指纹，用于公开文档 HTML 缓存键。
func attachmentsFingerprint(items []publicAttachment) string {
	if len(items) == 0 {
		return "0"
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, item.ID.String())
	}
	return strings.Join(parts, ",")
}

// hasNonImageAttachment 判断附件列表或正文引用中是否存在需要预览脚本的非图片附件。
func (h *Handler) hasNonImageAttachment(r *http.Request, spaceID uuid.UUID, markdown string, items []publicAttachment) bool {
	known := map[uuid.UUID]string{}
	for _, item := range items {
		known[item.ID] = item.ContentType
		if !storage.IsImageMIME(item.ContentType) {
			return true
		}
	}
	missing := []uuid.UUID{}
	for _, match := range reAssetID.FindAllStringSubmatch(markdown, -1) {
		id, err := uuid.Parse(match[1])
		if err != nil {
			continue
		}
		if ct, ok := known[id]; ok {
			if !storage.IsImageMIME(ct) {
				return true
			}
			continue
		}
		missing = append(missing, id)
	}
	if len(missing) == 0 || h.rt == nil || h.rt.Pool() == nil {
		return false
	}
	rows, err := h.rt.Pool().Query(r.Context(), `
		SELECT id, content_type FROM attachments WHERE space_id = $1 AND id = ANY($2)
	`, spaceID, missing)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var contentType string
		if err := rows.Scan(&id, &contentType); err != nil {
			return false
		}
		if !storage.IsImageMIME(contentType) {
			return true
		}
	}
	return false
}

// renderAttachmentSection 生成无 JS 也可下载的公开附件区 HTML。
func renderAttachmentSection(items []publicAttachment, urlPrefix, downloadLabel, heading string) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<section class="pub-attachments" data-attachments>`)
	b.WriteString("<h2>" + html.EscapeString(heading) + "</h2><ul>")
	for _, item := range items {
		fileURL := urlPrefix + item.ID.String()
		b.WriteString(`<li class="pub-attachment" data-asset-id="` + item.ID.String() + `" data-filename="` + html.EscapeString(item.Filename) + `" data-content-type="` + html.EscapeString(item.ContentType) + `" data-size-bytes="` + fmt.Sprintf("%d", item.SizeBytes) + `" data-url="` + html.EscapeString(fileURL) + `">`)
		b.WriteString(`<a href="` + html.EscapeString(fileURL) + `">` + html.EscapeString(item.Filename) + `</a>`)
		b.WriteString(` <span class="muted">` + html.EscapeString(shortMIMELabel(item.Filename, item.ContentType)) + ` · ` + html.EscapeString(formatSize(item.SizeBytes)) + `</span> `)
		b.WriteString(`<a class="pill-lite" href="` + html.EscapeString(fileURL) + `?download=1">` + html.EscapeString(downloadLabel) + `</a>`)
		b.WriteString("</li>")
	}
	b.WriteString("</ul></section>")
	return b.String()
}

// previewScriptTag 在需要时注入公开预览脚本与固定样式表。
func previewScriptTag(needed bool) string {
	if !needed {
		return ""
	}
	return `<link rel="stylesheet" href="/public-preview.css"><script type="module" src="/public-preview.js"></script>`
}

// shortMIMELabel 将附件 MIME 或扩展名压缩为短标签，便于公开页展示。
func shortMIMELabel(filename, contentType string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), "."))
	switch ext {
	case "pdf", "docx", "xlsx", "pptx", "csv", "doc", "xls", "ppt", "txt", "md", "json", "yaml", "yml", "xml", "log":
		return strings.ToUpper(ext)
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch {
	case strings.Contains(ct, "pdf"):
		return "PDF"
	case strings.Contains(ct, "wordprocessingml"):
		return "DOCX"
	case strings.Contains(ct, "spreadsheetml"):
		return "XLSX"
	case strings.Contains(ct, "presentationml"):
		return "PPTX"
	case strings.HasPrefix(ct, "image/"):
		return "IMAGE"
	case strings.HasPrefix(ct, "text/"):
		return "TEXT"
	default:
		return "FILE"
	}
}

// formatSize 将字节数格式化为可读大小。
func formatSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// writePublicJSON 写出公开 JSON 响应。
func writePublicJSON(w http.ResponseWriter, payload map[string]any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": payload})
}
