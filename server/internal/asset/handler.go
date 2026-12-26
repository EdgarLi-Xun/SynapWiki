// Package asset 提供空间附件（图片）的上传、鉴权读取与存储占用统计 HTTP 接口。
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

// Handler 处理附件上传、鉴权读取与空间存储配额统计。
type Handler struct {
	// rt 提供数据库连接池与查询入口。
	rt     *runtime.Runtime
	// spaces 负责解析空间访问权限与成员信息。
	spaces *space.Service
	// store 负责附件二进制文件的写入、打开与删除。
	store  storage.Store
}

// NewHandler 创建附件处理器实例。
func NewHandler(rt *runtime.Runtime, spaces *space.Service, store storage.Store) *Handler {
	// 组装运行时、空间服务与文件存储依赖并返回处理器。
	return &Handler{rt: rt, spaces: spaces, store: store}
}

// Upload 上传图片附件并返回可供前端引用的相对访问地址。
func (h *Handler) Upload(w http.ResponseWriter, r *http.Request) {
	// 解析 multipart 表单，内存缓冲上限设为 12 MiB。
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		// 表单格式非法或超出解析限制时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "无法解析上传内容")
		return
	}
	// 从表单字段解析目标空间 UUID。
	spaceID, err := uuid.Parse(r.FormValue("space_id"))
	if err != nil {
		// 空间标识格式不正确时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 从请求上下文提取当前已认证用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 构造空间权限判定所需的执行者信息。
	actor := space.Actor{ID: user.ID, GlobalRole: user.Role}
	// 校验当前用户是否可访问目标空间并取得空间详情与成员角色。
	sp, member, err := h.spaces.ResolveAccess(r.Context(), actor, spaceID)
	if err != nil {
		// 空间不存在或无访问权限时统一返回 404 避免泄露存在性。
		httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
		return
	}
	// 校验执行者对该空间是否具备写入权限。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		// 无写入权限时拒绝上传并返回 403。
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权上传附件")
		return
	}
	// 获取表单中字段名为 file 的上传文件句柄与元信息。
	file, header, err := r.FormFile("file")
	if err != nil {
		// 缺少上传文件字段时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "缺少文件")
		return
	}
	// 函数退出前关闭上传文件流，避免资源泄漏。
	defer file.Close()

	// 可选的关联文档 ID，未传或为空时 Valid 保持为 false（数据库存 NULL）。
	var documentID pgtype.UUID
	// 读取并去除首尾空白后的 document_id 表单值。
	if raw := strings.TrimSpace(r.FormValue("document_id")); raw != "" {
		// 将文档标识字符串解析为 UUID。
		id, parseErr := uuid.Parse(raw)
		if parseErr != nil {
			// 文档标识格式非法时返回 400。
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
			return
		}
		// 查询目标文档记录以校验存在性与空间归属。
		targetDoc, docErr := h.rt.Queries().GetDocumentByID(r.Context(), id)
		// 文档不存在或不属于当前上传空间时拒绝绑定。
		if docErr != nil || targetDoc.SpaceID != spaceID {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_DOCUMENT", "文档不存在或不属于当前空间")
			return
		}
		// 标记关联文档 UUID 有效。
		documentID = pgtype.UUID{Bytes: id, Valid: true}
	}

	// 将上传文件保存到底层存储，并获取存储键、字节大小与探测出的 MIME 类型。
	key, size, detectedType, err := h.store.Save(r.Context(), file, header.Filename, header.Header.Get("Content-Type"))
	if err != nil {
		// 文件类型不支持或超过大小上限时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "仅支持 PNG/JPEG/GIF/WebP 图片且不超过 10MB")
		return
	}
	// 清洗原始文件名，防止路径穿越和过长文件名入库。
	safeName := sanitizeFilename(header.Filename)
	// 在数据库中创建附件元数据记录。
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
		// 数据库写入失败时回滚删除已落盘的文件对象，避免孤立文件。
		_ = h.store.Delete(key)
		// 返回 500 内部错误提示。
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法保存附件记录")
		return
	}
	// 返回 201 状态及附件 ID 与前端访问 URL。
	httpx.Data(w, http.StatusCreated, map[string]any{
		"id":  created.ID,
		"url": "/api/v1/assets/" + created.ID.String(),
	})
}

// sanitizeFilename 清洗上传文件名，剥离路径前缀并将长度限制在 200 个 Unicode 字符以内。
func sanitizeFilename(raw string) string {
	// 去除首尾空白、统一反斜杠为斜杠后取路径末段作为基础文件名。
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	// 若清洗后为空或仅表示当前/根目录，则回退为默认文件名 image。
	if base == "" || base == "." || base == "/" {
		return "image"
	}
	// 按 Unicode 码点切分，避免截断多字节中文字符。
	runes := []rune(base)
	// 超过 200 个字符时截断为前 200 个字符。
	if len(runes) > 200 {
		return string(runes[:200])
	}
	// 返回安全文件名。
	return base
}

// Get 鉴权读取附件内容并直接输出二进制流。公开文档图片的匿名读取留到公开站阶段。
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取并解析附件 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 附件标识格式无效时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "附件标识无效")
		return
	}
	// 按 ID 查询附件元数据记录。
	item, err := h.rt.Queries().GetAttachmentByID(r.Context(), id)
	if err != nil {
		// 附件不存在时返回 404。
		httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		return
	}
	// 从请求上下文提取当前用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 构造空间访问鉴权主体。
	actor := space.Actor{ID: user.ID, GlobalRole: user.Role}
	// 校验当前用户是否有权访问附件所属空间。
	if _, _, err := h.spaces.ResolveAccess(r.Context(), actor, item.SpaceID); err != nil {
		// 无权限时统一返回 404，防止探测附件存在性。
		httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		return
	}
	// 按存储键从底层存储打开附件文件流及存储端探测的 MIME 类型。
	file, contentType, err := h.store.Open(item.StorageKey)
	if err != nil {
		// 物理文件缺失或读取失败时返回 404。
		httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		return
	}
	// 响应结束后关闭文件流，释放句柄。
	defer file.Close()
	// 优先使用数据库中记录的 MIME 类型，确保响应头与上传探测结果一致。
	if item.ContentType != "" {
		contentType = item.ContentType
	}
	// 设置响应内容类型头。
	w.Header().Set("Content-Type", contentType)
	// 禁止浏览器 MIME 嗅探，降低附件内容被误执行的安全风险。
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// 将附件内容流式拷贝到 HTTP 响应体，忽略写入中断错误。
	_, _ = io.Copy(w, file)
}

// StorageUsage 返回指定空间的附件存储占用与配额（默认 500 MiB，可由环境变量 SPACE_STORAGE_QUOTA_MB 覆盖）。
func (h *Handler) StorageUsage(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取并解析空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 空间标识格式非法时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 从请求上下文提取当前已认证用户。
	user, _ := middleware.UserFrom(r.Context())
	// 构造空间访问鉴权主体。
	actor := space.Actor{ID: user.ID, GlobalRole: user.Role}
	// 校验当前用户是否可访问目标空间。
	if _, _, err := h.spaces.ResolveAccess(r.Context(), actor, spaceID); err != nil {
		// 空间不存在或无访问权限时返回 404。
		httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
		return
	}
	// 保存空间已用存储总字节数。
	var usedBytes int64
	// 保存空间附件文件总数。
	var fileCount int64
	// 聚合统计该空间下所有附件的总大小（空集归零）和记录数量。
	if err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT COALESCE(SUM(size_bytes), 0), COUNT(*) FROM attachments WHERE space_id = $1
	`, spaceID).Scan(&usedBytes, &fileCount); err != nil {
		// 数据库查询失败时返回 500。
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取存储统计失败")
		return
	}
	// 默认空间附件配额为 500 MiB。
	quotaMB := int64(500)
	// 若配置了环境变量 SPACE_STORAGE_QUOTA_MB 则尝试覆盖默认配额。
	if raw := strings.TrimSpace(os.Getenv("SPACE_STORAGE_QUOTA_MB")); raw != "" {
		// 仅在环境变量可解析为正整数时生效。
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			quotaMB = n
		}
	}
	// 返回已用字节数、文件总数与按 MiB 换算后的配额字节数。
	httpx.Data(w, http.StatusOK, map[string]any{
		"used_bytes":  usedBytes,
		"file_count":  fileCount,
		"quota_bytes": quotaMB << 20,
	})
}
