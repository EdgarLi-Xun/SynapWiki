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
	svc   *Service
	audit *audit.Service
}

// NewHandler 创建导出处理器。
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

func (h *Handler) ExportDocument(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	q := r.URL.Query()
	format := q.Get("format")
	if format == "" {
		format = "md"
	}
	bundle := q.Get("bundle_assets") == "true"
	includeFM := q.Get("include_frontmatter") != "false"
	bypassScan := q.Get("bypass_secret_scan") == "true"

	if format == "pdf" || format == "docx" {
		d, err := h.svc.docs.Get(r.Context(), actorFrom(r), id)
		if err != nil {
			if errors.Is(err, doc.ErrNotFound) {
				httpx.Error(w, r, http.StatusNotFound, "DOC_NOT_FOUND", "文档不存在或无权访问")
				return
			}
			httpx.Error(w, r, http.StatusBadRequest, "EXPORT_FAILED", "导出失败")
			return
		}
		var rawSettings []byte
		_ = h.svc.rt.Pool().QueryRow(r.Context(), `SELECT settings FROM spaces WHERE id = $1`, d.SpaceID).Scan(&rawSettings)
		if security.ParseSpacePolicy(rawSettings).SecretScanEnabled {
			res := security.Scan(d.Title + "\n" + d.ContentMd)
			if res.HasBlockingFindings() {
				if bypassScan {
					slog.Warn("export secret scan bypassed", "user_id", actorFrom(r).ID, "doc_id", id, "format", format, "finding_count", len(res.Findings))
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
					_, _ = h.svc.rt.Pool().Exec(r.Context(), `UPDATE documents SET secret_scan_state = 'bypassed' WHERE id = $1`, id)
				} else {
					_, _ = h.svc.rt.Pool().Exec(r.Context(), `UPDATE documents SET secret_scan_state = 'warning' WHERE id = $1`, id)
					httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "导出文档命中疑似敏感凭证，已暂缓外发导出", res)
					return
				}
			}
		}
	}

	file, err := h.svc.ExportDocument(r.Context(), actorFrom(r), id, format, bundle, includeFM)
	if err != nil {
		if errors.Is(err, ErrPDFEngineMissing) {
			httpx.Error(w, r, http.StatusNotImplemented, "PDF_ENGINE_MISSING", "当前服务端未安装 Typst PDF 引擎，请使用浏览器打印（Ctrl+P）或安装 typst / 挂载 Gotenberg")
			return
		}
		if errors.Is(err, doc.ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "DOC_NOT_FOUND", "文档不存在或无权访问")
			return
		}
		slog.Error("export doc error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "EXPORT_FAILED", "导出失败")
		return
	}
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, file.Filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(file.Data)
}

func (h *Handler) ExportSpace(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	file, err := h.svc.ExportSpaceZIP(r.Context(), actorFrom(r), id)
	if err != nil {
		if errors.Is(err, doc.ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
			return
		}
		slog.Error("export space error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "EXPORT_FAILED", "空间导出失败")
		return
	}
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, file.Filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(file.Data)
}
