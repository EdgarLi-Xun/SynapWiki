// Package importer 提供多格式文档解析以及文件、URL、Git、Confluence 和 Obsidian Vault 导入能力。
package importer

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Handler 暴露文件、URL 与 Git 手动拉取导入接口。
type Handler struct {
	// svc 文档导入核心业务服务。
	svc *Service
	// audit 审计日志服务，用于记录各类导入操作结果。
	audit *audit.Service
}

// NewHandler 创建导入处理器。
func NewHandler(svc *Service) *Handler {
	// 返回仅绑定导入服务的处理器实例，审计服务由 SetAudit 按需注入。
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 保存审计服务引用，供各导入接口记录操作日志。
	h.audit = svc
}

// actorFrom 从请求上下文中提取当前登录用户并构造空间操作者信息。
func actorFrom(r *http.Request) space.Actor {
	// 读取鉴权中间件注入的用户信息（未命中时使用零值）。
	user, _ := middleware.UserFrom(r.Context())
	// 将用户 ID 与全局角色映射为 space.Actor。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// ImportFiles 处理单个或多个上传文件的解析与批量导入请求。
func (h *Handler) ImportFiles(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的目标空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间标识无效时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 解析 multipart 上传表单，内存缓冲上限为 32 MiB。
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "无法解析上传文件")
		return
	}
	// 优先读取多文件字段 files。
	files := r.MultipartForm.File["files"]
	// 未提供 files 字段时回退兼容单文件字段 file。
	if len(files) == 0 {
		files = r.MultipartForm.File["file"]
	}
	// 两个字段均无文件时返回 400。
	if len(files) == 0 {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "请至少选择一个文件")
		return
	}
	// 汇总所有上传文件解析出的 Markdown 文档列表。
	parsed := []ParsedDoc{}
	// 逐个读取并解析上传文件。
	for _, fh := range files {
		// 打开单个上传文件流。
		f, err := fh.Open()
		// 打开失败时跳过当前文件继续处理其余文件。
		if err != nil {
			continue
		}
		// 多读 1 字节用于判断是否超过单文件上限 maxSingleBytes。
		data, err := io.ReadAll(io.LimitReader(f, maxSingleBytes+1))
		// 读取完毕立即关闭文件句柄。
		_ = f.Close()
		// 读取出错或文件超限时跳过当前文件。
		if err != nil || len(data) > maxSingleBytes {
			continue
		}
		// 按文件扩展名解析为一组 ParsedDoc。
		docs, err := ParseFile(fh.Filename, data)
		// 任意文件解析失败时立即返回 400 并透传错误信息。
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "PARSE_FAILED", err.Error())
			return
		}
		// 追加解析出的文档到待导入集合。
		parsed = append(parsed, docs...)
	}
	// 将解析完成的文档批量写入目标空间，来源标记为 import。
	created, err := h.svc.ImportParsed(r.Context(), actorFrom(r), spaceID, parsed, "import")
	// 导入服务出错时统一映射 HTTP 状态码与错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录文件批量导入成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "import.files",
		ResourceType: "space",
		ResourceID:   spaceID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "批量导入文件文档",
		Details:      map[string]any{"count": len(created)},
	})
	// 返回 201 状态码及导入数量和文档列表。
	httpx.Data(w, http.StatusCreated, map[string]any{"count": len(created), "documents": created})
}

// ImportURL 处理通过公网 URL 抓取网页并导入为文档的请求。
func (h *Handler) ImportURL(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的目标空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间标识无效时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 定义 URL 导入请求体结构。
	var in struct {
		// URL 待抓取的外部网页地址（仅允许公网 http/https）。
		URL string `json:"url"`
	}
	// 反序列化 JSON 请求体。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务抓取目标网页并创建文档。
	created, err := h.svc.ImportURL(r.Context(), actorFrom(r), spaceID, in.URL)
	// 导入失败时按错误类型返回对应 HTTP 状态码。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录 URL 导入成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "import.url",
		ResourceType: "document",
		ResourceID:   created.ID.String(),
		ResourceName: created.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "从 URL 导入文档 " + created.Title,
		Details:      map[string]any{"space_id": spaceID.String()},
	})
	// 返回 201 状态码与新建文档详情。
	httpx.Data(w, http.StatusCreated, created)
}

// ImportGit 处理从外部 Git 仓库手动拉取文档并导入的请求。
func (h *Handler) ImportGit(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的目标空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间标识无效时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 声明 Git 导入参数结构体。
	var in GitImportInput
	// 解析 JSON 请求体到 GitImportInput。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务拉取指定仓库分支并导入文档。
	created, err := h.svc.ImportGit(r.Context(), actorFrom(r), spaceID, in)
	// 导入失败时统一写入错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录 Git 仓库导入成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "import.git",
		ResourceType: "space",
		ResourceID:   spaceID.String(),
		ResourceName: in.RepoURL,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "从 Git 仓库拉取导入文档",
		Details:      map[string]any{"count": len(created), "branch": in.Branch},
	})
	// 返回 201 状态码及导入数量与文档列表。
	httpx.Data(w, http.StatusCreated, map[string]any{"count": len(created), "documents": created})
}

// writeErr 将导入服务层错误映射为统一的 HTTP 错误响应并记录未知错误日志。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	// 根据错误语义选择对应的 HTTP 状态码与业务错误码。
	switch {
	case errors.Is(err, ErrBlockedURL):
		// SSRF 防护拦截的非公网或非 http/https 地址返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "BLOCKED_URL", "出于安全限制，仅允许访问公网 http/https 地址")
	case errors.Is(err, doc.ErrNotFound):
		// 目标空间不存在或不可见返回 404。
		httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
	case errors.Is(err, doc.ErrForbidden):
		// 当前操作者缺少空间写权限返回 403。
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权向该空间导入")
	default:
		// 其余未分类错误写入结构化错误日志，并对客户端返回脱敏提示。
		slog.Error("import error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "IMPORT_FAILED", "导入失败，请检查文件或地址")
	}
}
