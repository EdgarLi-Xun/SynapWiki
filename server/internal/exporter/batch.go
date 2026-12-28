// 本文件实现空间内多篇文档的批量导出（支持 md / docx / html 打包为 ZIP）及对应 HTTP 处理器。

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

// maxBatchExportDocs 限制单次批量导出允许包含的最大文档数量。
const maxBatchExportDocs = 100

// ErrEmptyBatch 表示未选中有效文档或选中数量超出单次批量导出上限。
var ErrEmptyBatch = errors.New("no valid documents selected")

// uniqueZipName 基于已占用计数生成 ZIP 内不重名的文件名，并清洗路径分隔符。
func uniqueZipName(used map[string]int, base, ext string) string {
	// 去除首尾空白字符，避免生成非法或难以辨认的文件名。
	clean := strings.TrimSpace(base)
	// 若清洗后的基础名为空，则回退为默认名称 "document"。
	if clean == "" {
		clean = "document"
	}
	// 将正斜杠替换为下划线，防止在 ZIP 中意外生成子目录层级。
	clean = strings.ReplaceAll(clean, "/", "_")
	// 将反斜杠替换为下划线，兼容 Windows 路径分隔符安全处理。
	clean = strings.ReplaceAll(clean, `\`, "_")
	// 拼接基础文件名与扩展名组成候选名称。
	name := clean + "." + ext
	// 读取基础文件名当前已使用的序号计数。
	n := used[name]
	// 若该名称尚未被占用，则标记使用次数为 1 并直接返回。
	if n == 0 {
		used[name] = 1
		return name
	}
	// 若发生重名，则自增序号直到找到尚未占用的唯一文件名。
	for {
		// 递增加后缀序号。
		n++
		// 拼装带数字后缀的候选文件名。
		cand := fmt.Sprintf("%s-%d.%s", clean, n, ext)
		// 若候选名称未被占用，则同步更新基准名计数与候选名占用标记后返回。
		if used[cand] == 0 {
			used[name] = n
			used[cand] = 1
			return cand
		}
	}
}

// renderHTMLDoc 将文档标题与 Markdown 正文渲染为带内联样式的独立 HTML5 页面字节。
func renderHTMLDoc(title, body string) []byte {
	// 准备用于接收 Goldmark 渲染结果的字节缓冲区。
	var out bytes.Buffer
	// 创建启用表格扩展的 Goldmark Markdown 解析器。
	parser := goldmark.New(goldmark.WithExtensions(extension.Table))
	// 将 Markdown 正文转换为 HTML 片段（忽略转换错误，保留已输出内容）。
	_ = parser.Convert([]byte(body), &out)
	// 拼装完整 HTML5 文档，对标题进行 HTML 转义以防 XSS 注入。
	page := fmt.Sprintf(`<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8"><title>%s</title><style>body{max-width:860px;margin:32px auto;padding:0 20px;font-family:system-ui,sans-serif;line-height:1.7;color:#111827}pre{background:#f3f4f6;padding:12px;border-radius:8px;overflow:auto}table{border-collapse:collapse;width:100%%}th,td{border:1px solid #d1d5db;padding:6px 10px}</style></head><body><h1>%s</h1>%s</body></html>`,
		html.EscapeString(title), html.EscapeString(title), out.String(),
	)
	// 将完整 HTML 字符串转换为字节切片返回。
	return []byte(page)
}

// ExportBatchZIP 将指定空间内的多篇文档打包为单份 ZIP（支持 md / docx / html）。
// 当空间启用敏感信息扫描且命中阻断项、同时 bypassScan 为 false 时，返回扫描结果而非 ZIP。
func (s *Service) ExportBatchZIP(ctx context.Context, actor space.Actor, spaceID uuid.UUID, docIDs []uuid.UUID, format string, includeFrontmatter, bypassScan bool) (ExportedFile, *security.ScanResult, error) {
	// 校验待导出文档 ID 列表非空且不超过单批上限。
	if len(docIDs) == 0 || len(docIDs) > maxBatchExportDocs {
		return ExportedFile{}, nil, ErrEmptyBatch
	}
	// 校验调用者对目标空间的访问权限并获取空间元数据。
	sp, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	// 权限不足或空间不存在时统一映射为 doc.ErrNotFound 避免信息泄露。
	if err != nil {
		return ExportedFile{}, nil, doc.ErrNotFound
	}
	// 将导出格式去除空白并转为小写以便统一比较。
	fmtLower := strings.ToLower(strings.TrimSpace(format))
	// 未指定格式时默认按 Markdown 格式导出。
	if fmtLower == "" {
		fmtLower = "md"
	}
	// 仅允许 md、docx、html 三种批量导出格式，其余直接返回参数错误。
	if fmtLower != "md" && fmtLower != "docx" && fmtLower != "html" {
		return ExportedFile{}, nil, fmt.Errorf("unsupported batch format: %s", format)
	}

	// 读取目标空间的原始 JSON 设置字节（查询失败时保持为空，按默认策略处理）。
	var rawSettings []byte
	_ = s.rt.Pool().QueryRow(ctx, `SELECT settings FROM spaces WHERE id = $1`, spaceID).Scan(&rawSettings)
	// 解析空间安全策略并判断是否启用导出敏感信息扫描。
	scanEnabled := security.ParseSpacePolicy(rawSettings).SecretScanEnabled

	// 预分配有效文档切片以减少扩容开销。
	docs := make([]doc.Document, 0, len(docIDs))
	// 记录已遍历的文档 ID，防止重复导出同一文档。
	seen := map[uuid.UUID]bool{}
	// 初始化聚合敏感信息扫描结果，默认状态为 clean。
	combined := security.ScanResult{State: "clean"}
	// 遍历请求传入的文档 ID 列表进行去重、鉴权加载与可选敏感扫描。
	for _, id := range docIDs {
		// 跳过重复出现的文档 ID。
		if seen[id] {
			continue
		}
		// 标记当前文档 ID 已处理。
		seen[id] = true
		// 按调用者权限加载文档详情。
		d, err := s.docs.Get(ctx, actor, id)
		// 忽略不存在、无权访问、不属于当前空间或为文件夹的条目。
		if err != nil || d.SpaceID != spaceID || d.IsFolder {
			continue
		}
		// 若空间启用敏感扫描，则对文档标题与正文执行扫描。
		if scanEnabled {
			// 调用安全扫描器检测标题与正文中的疑似敏感凭证。
			res := security.Scan(d.Title + "\n" + d.ContentMd)
			// 存在阻断级别命中项时，将聚合状态置为 warning 并附加文档标题前缀。
			if res.HasBlockingFindings() {
				// 标记批量扫描存在告警命中。
				combined.State = "warning"
				// 逐条追加命中项并标注所属文档标题，便于前端定位来源。
				for _, f := range res.Findings {
					f.Label = d.Title + " · " + f.Label
					combined.Findings = append(combined.Findings, f)
				}
			}
		}
		// 将通过校验的文档加入待打包列表。
		docs = append(docs, d)
	}
	// 过滤后若没有任何可导出文档，则返回空批次错误。
	if len(docs) == 0 {
		return ExportedFile{}, nil, ErrEmptyBatch
	}
	// 若聚合扫描命中阻断项，根据 bypassScan 决定审计放行还是暂缓导出。
	if combined.HasBlockingFindings() {
		if bypassScan {
			// 审计放行时记录告警日志，包含操作者、空间及命中项数量。
			slog.Warn("batch export secret scan bypassed", "user_id", actor.ID, "space_id", spaceID, "finding_count", len(combined.Findings))
			// 复制操作者 ID 指针用于写入审计日志。
			aid := actor.ID
			// 写入敏感信息扫描放行的安全审计记录。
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
			// 未选择放行时返回扫描结果交由上层响应 409 冲突提示。
			return ExportedFile{}, &combined, nil
		}
	}

	// 初始化内存缓冲区以存放生成的 ZIP 压缩包内容。
	var buf bytes.Buffer
	// 创建基于内存缓冲区的 ZIP 写入器。
	zw := zip.NewWriter(&buf)
	// 记录 ZIP 内各文件名使用次数，确保不会重名覆盖。
	used := map[string]int{}
	// 记录已写入 ZIP 的附件相对路径，避免多篇文档引用同一附件时重复打包。
	copiedAssets := map[string]bool{}
	// 逐篇文档按目标格式渲染并写入 ZIP。
	for _, d := range docs {
		// 根据选项决定是否剥离 Markdown Frontmatter。
		md := StripFrontmatterIfNeeded(d.ContentMd, includeFrontmatter)
		// 按目标导出格式分别处理文档内容与附件。
		switch fmtLower {
		case "md":
			// 收集当前文档引用的空间内附件及相对路径重写映射。
			imgs, rewrites := s.collectAssets(ctx, spaceID, md)
			// 遍历所有附件引用并替换为 ZIP 内相对路径，同时首次写入附件字节。
			for oldRef, rel := range rewrites {
				// 将正文中的接口地址替换为 ZIP 相对资源路径。
				md = strings.ReplaceAll(md, oldRef, rel)
				// 若该附件尚未写入 ZIP，则查找其字节内容并写入。
				if !copiedAssets[rel] {
					if img, ok := imgs[oldRef]; ok {
						// 在 ZIP 中创建附件条目（沿用原逻辑忽略创建与写入错误）。
						aw, _ := zw.Create(rel)
						_, _ = aw.Write(img.Data)
						// 标记该相对路径已拷贝，避免重复写入。
						copiedAssets[rel] = true
					}
				}
			}
			// 为当前 Markdown 文档分配唯一文件名并写入正文内容。
			mw, _ := zw.Create(uniqueZipName(used, d.Slug, "md"))
			_, _ = mw.Write([]byte(md))
		case "docx":
			// 收集当前文档引用的图片资源以供内嵌进 DOCX。
			imgs, _ := s.collectAssets(ctx, spaceID, md)
			// 剥离 Frontmatter 后提取正文供 DOCX 渲染。
			_, _, body := chunker.ParseFrontmatter(md)
			// 将文档标题、正文与内嵌图片渲染为 OOXML (.docx) 字节。
			data, err := RenderDOCX(d.Title, body, imageAssetsOnly(imgs))
			// 渲染失败时关闭 ZIP 写入器并返回错误。
			if err != nil {
				_ = zw.Close()
				return ExportedFile{}, nil, err
			}
			// 为当前 DOCX 文档分配唯一文件名并写入生成内容。
			dw, _ := zw.Create(uniqueZipName(used, d.Slug, "docx"))
			_, _ = dw.Write(data)
		case "html":
			// 剥离 Frontmatter 后提取正文供 HTML 渲染。
			_, _, body := chunker.ParseFrontmatter(md)
			// 为当前 HTML 文档分配唯一文件名并写入完整页面字节。
			hw, _ := zw.Create(uniqueZipName(used, d.Slug, "html"))
			_, _ = hw.Write(renderHTMLDoc(d.Title, body))
		}
	}
	// 关闭 ZIP 写入器以刷新中央目录索引，失败时返回错误。
	if err := zw.Close(); err != nil {
		return ExportedFile{}, nil, err
	}
	// 读取空间 slug 作为压缩包文件名前缀。
	slug := sp.Slug
	// 若空间 slug 为空，则回退为默认前缀 "batch"。
	if slug == "" {
		slug = "batch"
	}
	// 组装并返回 ZIP 下载文件元数据与二进制数据。
	return ExportedFile{
		Filename:    fmt.Sprintf("%s-batch-%s.zip", slug, fmtLower),
		ContentType: "application/zip",
		Data:        buf.Bytes(),
	}, nil, nil
}

// ExportBatch 处理 POST /api/v1/spaces/{id}/export/batch。
func (h *Handler) ExportBatch(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 定义批量导出请求体结构。
	var in struct {
		// DocumentIDs 为待批量导出的文档 UUID 列表（最多 100 篇）。
		DocumentIDs []uuid.UUID `json:"document_ids"`
		// Format 为导出格式，支持 "md"、"docx"、"html"，为空时默认 "md"。
		Format string `json:"format"`
		// IncludeFrontmatter 控制是否保留 Markdown Frontmatter，nil 时默认为 true。
		IncludeFrontmatter *bool `json:"include_frontmatter"`
		// BypassSecretScan 为 true 时表示确认审计放行敏感信息扫描告警。
		BypassSecretScan bool `json:"bypass_secret_scan"`
	}
	// 将 HTTP 请求体 JSON 解码到参数结构中。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 默认保留文档 Frontmatter。
	includeFM := true
	// 若请求显式传入 include_frontmatter，则以请求值为准。
	if in.IncludeFrontmatter != nil {
		includeFM = *in.IncludeFrontmatter
	}
	// 调用服务层执行批量打包与敏感信息扫描。
	file, scanRes, err := h.svc.ExportBatchZIP(r.Context(), actorFrom(r), spaceID, in.DocumentIDs, in.Format, includeFM, in.BypassSecretScan)
	// 根据错误类型返回对应的 HTTP 状态码与业务错误码。
	if err != nil {
		switch {
		case errors.Is(err, ErrEmptyBatch):
			// 未选文档或数量越界返回 400 EMPTY_BATCH。
			httpx.Error(w, r, http.StatusBadRequest, "EMPTY_BATCH", "请至少选择一篇有效文档（最多 100 篇）")
		case errors.Is(err, doc.ErrNotFound):
			// 空间不存在或无权访问返回 404 SPACE_NOT_FOUND。
			httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
		default:
			// 其他导出错误记录请求 ID 与详情后返回 400 EXPORT_FAILED。
			slog.Error("batch export error", "request_id", httpx.RequestIDFrom(r), "err", err)
			httpx.Error(w, r, http.StatusBadRequest, "EXPORT_FAILED", "批量导出失败")
		}
		return
	}
	// 若命中敏感凭证且未放行，返回 409 并附带扫描详情供前端弹窗确认。
	if scanRes != nil {
		httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "批量导出文档命中疑似敏感凭证，已暂缓导出", scanRes)
		return
	}
	// 设置 ZIP 响应 MIME 类型。
	w.Header().Set("Content-Type", file.ContentType)
	// 设置附件下载文件名。
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, file.Filename))
	// 写入 200 OK 状态码。
	w.WriteHeader(http.StatusOK)
	// 将 ZIP 二进制数据写入响应体（忽略写入错误）。
	_, _ = w.Write(file.Data)
}
