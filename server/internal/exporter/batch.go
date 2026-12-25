package exporter

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/rag/chunker"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

const maxBatchExportDocs = 100

var ErrEmptyBatch = errors.New("no valid documents selected")

func uniqueZipName(used map[string]int, base, ext string) string {
	clean := strings.TrimSpace(base)
	if clean == "" {
		clean = "document"
	}
	clean = strings.ReplaceAll(clean, "/", "_")
	clean = strings.ReplaceAll(clean, `\`, "_")
	name := clean + "." + ext
	n := used[name]
	if n == 0 {
		used[name] = 1
		return name
	}
	for {
		n++
		cand := fmt.Sprintf("%s-%d.%s", clean, n, ext)
		if used[cand] == 0 {
			used[name] = n
			used[cand] = 1
			return cand
		}
	}
}

func renderHTMLDoc(title, body string) []byte {
	var out bytes.Buffer
	parser := goldmark.New(goldmark.WithExtensions(extension.Table))
	_ = parser.Convert([]byte(body), &out)
	page := fmt.Sprintf(`<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8"><title>%s</title><style>body{max-width:860px;margin:32px auto;padding:0 20px;font-family:system-ui,sans-serif;line-height:1.7;color:#111827}pre{background:#f3f4f6;padding:12px;border-radius:8px;overflow:auto}table{border-collapse:collapse;width:100%%}th,td{border:1px solid #d1d5db;padding:6px 10px}</style></head><body><h1>%s</h1>%s</body></html>`,
		html.EscapeString(title), html.EscapeString(title), out.String(),
	)
	return []byte(page)
}

// ExportBatchZIP 将指定空间内的多篇文档打包为单份 ZIP（支持 md / docx / html）。
func (s *Service) ExportBatchZIP(ctx context.Context, actor space.Actor, spaceID uuid.UUID, docIDs []uuid.UUID, format string, includeFrontmatter, bypassScan bool) (ExportedFile, *security.ScanResult, error) {
	if len(docIDs) == 0 || len(docIDs) > maxBatchExportDocs {
		return ExportedFile{}, nil, ErrEmptyBatch
	}
	sp, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return ExportedFile{}, nil, doc.ErrNotFound
	}
	fmtLower := strings.ToLower(strings.TrimSpace(format))
	if fmtLower == "" {
		fmtLower = "md"
	}
	if fmtLower != "md" && fmtLower != "docx" && fmtLower != "html" {
		return ExportedFile{}, nil, fmt.Errorf("unsupported batch format: %s", format)
	}

	var rawSettings []byte
	_ = s.rt.Pool().QueryRow(ctx, `SELECT settings FROM spaces WHERE id = $1`, spaceID).Scan(&rawSettings)
	scanEnabled := security.ParseSpacePolicy(rawSettings).SecretScanEnabled

	docs := make([]doc.Document, 0, len(docIDs))
	seen := map[uuid.UUID]bool{}
	combined := security.ScanResult{State: "clean"}
	for _, id := range docIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		d, err := s.docs.Get(ctx, actor, id)
		if err != nil || d.SpaceID != spaceID || d.IsFolder {
			continue
		}
		if scanEnabled {
			res := security.Scan(d.Title + "\n" + d.ContentMd)
			if res.HasBlockingFindings() {
				combined.State = "warning"
				for _, f := range res.Findings {
					f.Label = d.Title + " · " + f.Label
					combined.Findings = append(combined.Findings, f)
				}
			}
		}
		docs = append(docs, d)
	}
	if len(docs) == 0 {
		return ExportedFile{}, nil, ErrEmptyBatch
	}
	if combined.HasBlockingFindings() {
		if bypassScan {
			slog.Warn("batch export secret scan bypassed", "user_id", actor.ID, "space_id", spaceID, "finding_count", len(combined.Findings))
			aid := actor.ID
			s.audit.Record(ctx, audit.Entry{
				ActorID:      &aid,
				ActorRole:    actor.GlobalRole,
				Category:     "security",
				Action:       "security.secret_scan_bypass",
				ResourceType: "space",
				ResourceID:   spaceID.String(),
				Outcome:      audit.OutcomeSuccess,
				Summary:      fmt.Sprintf("批量导出敏感信息扫描被审计放行（命中 %d 项）", len(combined.Findings)),
				Details:      map[string]any{"finding_count": len(combined.Findings), "source": "batch_export", "format": fmtLower},
			})
		} else {
			return ExportedFile{}, &combined, nil
		}
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	used := map[string]int{}
	copiedAssets := map[string]bool{}
	for _, d := range docs {
		md := StripFrontmatterIfNeeded(d.ContentMd, includeFrontmatter)
		switch fmtLower {
		case "md":
			imgs, rewrites := s.collectAssets(ctx, spaceID, md)
			for oldRef, rel := range rewrites {
				md = strings.ReplaceAll(md, oldRef, rel)
				if !copiedAssets[rel] {
					if img, ok := imgs[oldRef]; ok {
						aw, _ := zw.Create(rel)
						_, _ = aw.Write(img.Data)
						copiedAssets[rel] = true
					}
				}
			}
			mw, _ := zw.Create(uniqueZipName(used, d.Slug, "md"))
			_, _ = mw.Write([]byte(md))
		case "docx":
			imgs, _ := s.collectAssets(ctx, spaceID, md)
			_, _, body := chunker.ParseFrontmatter(md)
			data, err := RenderDOCX(d.Title, body, imgs)
			if err != nil {
				_ = zw.Close()
				return ExportedFile{}, nil, err
			}
			dw, _ := zw.Create(uniqueZipName(used, d.Slug, "docx"))
			_, _ = dw.Write(data)
		case "html":
			_, _, body := chunker.ParseFrontmatter(md)
			hw, _ := zw.Create(uniqueZipName(used, d.Slug, "html"))
			_, _ = hw.Write(renderHTMLDoc(d.Title, body))
		}
	}
	if err := zw.Close(); err != nil {
		return ExportedFile{}, nil, err
	}
	slug := sp.Slug
	if slug == "" {
		slug = "batch"
	}
	return ExportedFile{
		Filename:    fmt.Sprintf("%s-batch-%s.zip", slug, fmtLower),
		ContentType: "application/zip",
		Data:        buf.Bytes(),
	}, nil, nil
}

// ExportBatch 处理 POST /api/v1/spaces/{id}/export/batch。
func (h *Handler) ExportBatch(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	var in struct {
		DocumentIDs        []uuid.UUID `json:"document_ids"`
		Format             string      `json:"format"`
		IncludeFrontmatter *bool       `json:"include_frontmatter"`
		BypassSecretScan   bool        `json:"bypass_secret_scan"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	includeFM := true
	if in.IncludeFrontmatter != nil {
		includeFM = *in.IncludeFrontmatter
	}
	file, scanRes, err := h.svc.ExportBatchZIP(r.Context(), actorFrom(r), spaceID, in.DocumentIDs, in.Format, includeFM, in.BypassSecretScan)
	if err != nil {
		switch {
		case errors.Is(err, ErrEmptyBatch):
			httpx.Error(w, r, http.StatusBadRequest, "EMPTY_BATCH", "请至少选择一篇有效文档（最多 100 篇）")
		case errors.Is(err, doc.ErrNotFound):
			httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
		default:
			slog.Error("batch export error", "request_id", httpx.RequestIDFrom(r), "err", err)
			httpx.Error(w, r, http.StatusBadRequest, "EXPORT_FAILED", "批量导出失败")
		}
		return
	}
	if scanRes != nil {
		httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "批量导出文档命中疑似敏感凭证，已暂缓导出", scanRes)
		return
	}
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, file.Filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(file.Data)
}
