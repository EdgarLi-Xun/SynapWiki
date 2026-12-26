// 本文件实现单篇文档与整空间导出的 HTTP 处理器，并在外发导出前执行敏感信息扫描与审计。

package exporter

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Handler 暴露文档与空间导出 HTTP 接口。
type Handler struct {
	// svc 为导出业务服务实例。
	svc *Service
	// audit 为审计日志服务，用于记录敏感信息放行事件。
	audit *audit.Service
}

// NewHandler 创建导出处理器。
func NewHandler(svc *Service) *Handler {
	// 封装导出服务并返回 HTTP 处理器实例。
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 保存审计服务依赖引用。
	h.audit = svc
}

// actorFrom 从请求上下文读取当前登录用户信息并构造空间操作者对象。
func actorFrom(r *http.Request) space.Actor {
	// 从认证中间件注入的上下文中获取当前用户（缺失时返回零值用户）。
	user, _ := middleware.UserFrom(r.Context())
	// 映射为空间领域使用的 Actor 结构。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// ExportDocument 处理单篇文档导出请求，对 PDF/DOCX 外发导出执行可选的敏感凭证扫描与放行审计。
func (h *Handler) ExportDocument(w http.ResponseWriter, r *http.Request) {
	// 解析路由参数中的文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识非法时返回 400 INVALID_ID。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 读取查询参数集合。
	q := r.URL.Query()
	// 获取目标导出格式，缺省为 Markdown（"md"）。
	format := q.Get("format")
	if format == "" {
		format = "md"
	}
	// 判断是否将引用附件打包进 ZIP（仅对 Markdown 导出生效）。
	bundle := q.Get("bundle_assets") == "true"
	// 判断是否保留 Frontmatter，除非显式传 "false"，否则默认保留。
	includeFM := q.Get("include_frontmatter") != "false"
	// 判断调用方是否确认审计放行敏感信息扫描阻断项。
	bypassScan := q.Get("bypass_secret_scan") == "true"

	// 针对 PDF 与 DOCX 外发格式提前执行空间级敏感信息扫描门禁。
	if format == "pdf" || format == "docx" {
		// 按调用者权限读取文档以获取所属空间与待扫描文本。
		d, err := h.svc.docs.Get(r.Context(), actorFrom(r), id)
		// 文档不存在或读取失败时返回对应错误响应。
		if err != nil {
			if errors.Is(err, doc.ErrNotFound) {
				httpx.Error(w, r, http.StatusNotFound, "DOC_NOT_FOUND", "文档不存在或无权访问")
				return
			}
			httpx.Error(w, r, http.StatusBadRequest, "EXPORT_FAILED", "导出失败")
			return
		}
		// 查询文档所属空间的策略配置 JSON（失败时保持为空并按默认策略处理）。
		var rawSettings []byte
		_ = h.svc.rt.Pool().QueryRow(r.Context(), `SELECT settings FROM spaces WHERE id = $1`, d.SpaceID).Scan(&rawSettings)
		// 若空间开启了敏感信息扫描策略，则扫描文档标题与正文。
		if security.ParseSpacePolicy(rawSettings).SecretScanEnabled {
			// 调用安全扫描器检测疑似敏感凭证。
			res := security.Scan(d.Title + "\n" + d.ContentMd)
			// 存在阻断级别命中项时按 bypassScan 决定放行记审计还是拦截返回 409。
			if res.HasBlockingFindings() {
				if bypassScan {
					// 记录敏感信息放行告警日志。
					slog.Warn("export secret scan bypassed", "user_id", actorFrom(r).ID, "doc_id", id, "format", format, "finding_count", len(res.Findings))
					// 从请求上下文提取请求元信息写入审计日志。
					h.audit.RecordFromRequest(r, audit.Entry{
						Category:     "security",
						Action:       "security.secret_scan_bypass",
						ResourceType: "document",
						ResourceID:   id.String(),
						ResourceName: d.Title,
						Outcome:      audit.OutcomeSuccess,
						Summary:      fmt.Sprintf("导出文档敏感信息扫描被审计放行（命中 %d 项）", len(res.Findings)),
						Details:      map[string]any{"finding_count": len(res.Findings), "source": "export", "format": format},
					})
					// 将文档的扫描状态标记为 bypassed（忽略更新错误）。
					_, _ = h.svc.rt.Pool().Exec(r.Context(), `UPDATE documents SET secret_scan_state = 'bypassed' WHERE id = $1`, id)
				} else {
					// 未放行时将文档扫描状态更新为 warning（忽略更新错误）。
					_, _ = h.svc.rt.Pool().Exec(r.Context(), `UPDATE documents SET secret_scan_state = 'warning' WHERE id = $1`, id)
					// 返回 409 Conflict 并携带扫描命中详情供前端确认。
					httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "导出文档命中疑似敏感凭证，已暂缓外发导出", res)
					return
				}
			}
		}
	}

	// 调用服务层生成目标格式导出文件。
	file, err := h.svc.ExportDocument(r.Context(), actorFrom(r), id, format, bundle, includeFM)
	// 根据错误类型返回对应的 HTTP 状态码与错误信息。
	if err != nil {
		// 缺少 Typst PDF 引擎时返回 501 Not Implemented。
		if errors.Is(err, ErrPDFEngineMissing) {
			httpx.Error(w, r, http.StatusNotImplemented, "PDF_ENGINE_MISSING", "当前服务端未安装 Typst PDF 引擎，请使用浏览器打印（Ctrl+P）或安装 typst / 挂载 Gotenberg")
			return
		}
		// 文档不存在或无权访问时返回 404 Not Found。
		if errors.Is(err, doc.ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "DOC_NOT_FOUND", "文档不存在或无权访问")
			return
		}
		// 其他导出错误记录请求 ID 与详情并返回 400。
		slog.Error("export doc error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "EXPORT_FAILED", "导出失败")
		return
	}
	// 设置文件下载响应 MIME 类型。
	w.Header().Set("Content-Type", file.ContentType)
	// 设置附件下载文件名。
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, file.Filename))
	// 写入 200 OK 响应头。
	w.WriteHeader(http.StatusOK)
	// 将导出文件内容写入 HTTP 响应体（忽略写入错误）。
	_, _ = w.Write(file.Data)
}

// ExportSpace 处理整空间 Markdown 与附件 ZIP 导出请求。
func (h *Handler) ExportSpace(w http.ResponseWriter, r *http.Request) {
	// 解析路由参数中的空间 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间标识格式无效时返回 400 INVALID_ID。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用服务层导出空间内全部可读 Markdown 文档与附件压缩包。
	file, err := h.svc.ExportSpaceZIP(r.Context(), actorFrom(r), id)
	// 区分空间不存在/无权限与服务端内部错误。
	if err != nil {
		if errors.Is(err, doc.ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
			return
		}
		// 记录空间导出错误日志并返回 500。
		slog.Error("export space error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "EXPORT_FAILED", "空间导出失败")
		return
	}
	// 设置 ZIP 响应 MIME 类型。
	w.Header().Set("Content-Type", file.ContentType)
	// 设置附件下载文件名。
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, file.Filename))
	// 写入 200 OK 响应头。
	w.WriteHeader(http.StatusOK)
	// 将 ZIP 数据写入响应体（忽略写入错误）。
	_, _ = w.Write(file.Data)
}
