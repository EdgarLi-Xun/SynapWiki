// Package exporter 提供文档单篇导出（MD / DOCX / PDF / HTML）、批量导出与空间级 ZIP 导出能力。
package exporter

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/rag/chunker"
	"github.com/synapwiki/synapwiki/server/internal/space"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

// 包级错误与附件引用匹配正则。
var (
	// ErrPDFEngineMissing 表示当前服务端环境未安装 Typst PDF 编译引擎。
	ErrPDFEngineMissing = errors.New("typst pdf engine not installed")
	// reAssetRef 匹配正文内引用的平台附件接口路径并捕获附件 UUID。
	reAssetRef = regexp.MustCompile(`/api/v1/assets/([0-9a-fA-F-]{36})`)
)

// Service 提供单篇（MD/DOCX/PDF/HTML）与空间级 ZIP 导出。
type Service struct {
	// rt 为运行时依赖集合，提供数据库连接池等基础资源。
	rt *runtime.Runtime
	// spaces 为空间领域服务，用于访问权限校验与元数据读取。
	spaces *space.Service
	// docs 为文档领域服务，用于单篇文档权限校验与内容加载。
	docs *doc.Service
	// store 为对象/文件存储接口，用于读取附件二进制内容。
	store storage.Store
	// audit 为可选的审计日志服务，用于记录敏感扫描放行等操作。
	audit *audit.Service
}

// NewService 创建导出服务。
func NewService(rt *runtime.Runtime, spaces *space.Service, docs *doc.Service, store storage.Store) *Service {
	// 组装并返回导出服务实例。
	return &Service{rt: rt, spaces: spaces, docs: docs, store: store}
}

// SetAudit 注入审计日志服务。
func (s *Service) SetAudit(svc *audit.Service) {
	// 保存审计服务引用，允许在敏感信息放行等路径中记审计。
	s.audit = svc
}

// ExportedFile 是下载响应元数据与内容。
type ExportedFile struct {
	// Filename 为响应 Content-Disposition 使用的建议下载文件名。
	Filename string
	// ContentType 为响应 Content-Type 使用的 MIME 类型字符串。
	ContentType string
	// Data 为导出文件的完整二进制内容字节切片。
	Data []byte
}

// StripFrontmatterIfNeeded 根据 include 开关决定保留原文还是剥离 YAML Frontmatter。
func StripFrontmatterIfNeeded(md string, include bool) string {
	// 若要求保留 Frontmatter，则直接返回原始 Markdown。
	if include {
		return md
	}
	// 解析并丢弃 Frontmatter 元数据，仅返回正文部分。
	_, _, body := chunker.ParseFrontmatter(md)
	return body
}

// MarkdownToTypst 将 Markdown 轻量转换为 Typst 排版源码。
func MarkdownToTypst(title, md string) string {
	// 剥离 Frontmatter 元数据，仅转换正文内容。
	_, _, body := chunker.ParseFrontmatter(md)
	// 初始化 Typst 源码构建器。
	var b strings.Builder
	// 写入页面边距与页码格式设置。
	b.WriteString("#set page(margin: 2cm, numbering: \"1 / 1\")\n")
	// 写入正文字号设置。
	b.WriteString("#set text(size: 10.5pt)\n")
	// 写入块级代码块背景、内边距、圆角与宽度样式。
	b.WriteString("#show raw.where(block: true): set block(fill: luma(244), inset: 8pt, radius: 4pt, width: 100%)\n\n")
	// 若标题非空，则将其转义并输出为 Typst 一级标题。
	if t := strings.TrimSpace(title); t != "" {
		b.WriteString("= " + escapeTypst(t) + "\n\n")
	}
	// 标记当前是否处于围栏代码块内部，代码块内容不做转义与标题替换。
	inCode := false
	// 将 CRLF 统一规范化为 LF 后逐行转换。
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		// 遇到围栏标记时翻转代码块状态并原样输出该行。
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inCode = !inCode
			b.WriteString(line + "\n")
			continue
		}
		// 处于代码块内部时原样保留行文本。
		if inCode {
			b.WriteString(line + "\n")
			continue
		}
		// 检测 ATX 格式 Markdown 标题（1~6 个 # 后跟空格）。
		if strings.HasPrefix(line, "#") {
			// 统计行首连续 # 的个数。
			hashes := 0
			for hashes < len(line) && line[hashes] == '#' {
				hashes++
			}
			// 符合 1~6 级 ATX 标题语法时转换为等量 = 的 Typst 标题并转义文本。
			if hashes >= 1 && hashes <= 6 && hashes < len(line) && line[hashes] == ' ' {
				b.WriteString(strings.Repeat("=", hashes) + " " + escapeTypst(strings.TrimSpace(line[hashes+1:])) + "\n")
				continue
			}
		}
		// 普通正文行执行 Typst 特殊字符转义后输出。
		b.WriteString(escapeTypst(line) + "\n")
	}
	// 返回生成的完整 Typst 排版源码。
	return b.String()
}

// escapeTypst 对 Typst 语法中的特殊控制字符添加反斜杠转义。
func escapeTypst(s string) string {
	// 构造 Typst 保留字符转义替换器。
	r := strings.NewReplacer("#", `\#`, "$", `\$`, "@", `\@`, "<", `\<`, ">", `\>`)
	// 执行替换并返回转义后字符串。
	return r.Replace(s)
}

// isImageAssetExt 判断存储扩展名是否为可嵌入 DOCX 的图片类型。
func isImageAssetExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	default:
		return false
	}
}

// imageAssetsOnly 过滤出可嵌入 Word 的图片附件，避免把 PDF/DOCX 二进制写入 <w:drawing>。
func imageAssetsOnly(imgs map[string]EmbeddedImage) map[string]EmbeddedImage {
	out := map[string]EmbeddedImage{}
	for ref, img := range imgs {
		if isImageAssetExt(img.Ext) {
			out[ref] = img
		}
	}
	return out
}

// collectAssets 扫描 Markdown 中的平台附件引用，加载同空间附件字节并生成相对路径重写映射。
func (s *Service) collectAssets(ctx context.Context, spaceID uuid.UUID, markdown string) (map[string]EmbeddedImage, map[string]string) {
	// 存放附件引用路径到图片资源数据的映射。
	imgs := map[string]EmbeddedImage{}
	// 存放原接口引用路径到 ZIP 相对路径（assets/<storageKey>）的重写映射。
	rewrites := map[string]string{}
	// 用正则提取正文中全部附件引用匹配及其 UUID 捕获组。
	matches := reAssetRef.FindAllStringSubmatch(markdown, -1)
	// 逐个处理匹配到的附件引用。
	for _, m := range matches {
		// 完整引用字符串，如 /api/v1/assets/<uuid>。
		ref := m[0]
		// 已收集过的重复引用直接跳过。
		if _, exists := imgs[ref]; exists {
			continue
		}
		// 解析捕获组中的附件 UUID，失败则忽略。
		assetID, err := uuid.Parse(m[1])
		if err != nil {
			continue
		}
		// 查询附件所属空间 ID 与对象存储键。
		var storageKey, ext string
		var assetSpaceID uuid.UUID
		err = s.rt.Pool().QueryRow(ctx, `SELECT space_id, storage_key FROM attachments WHERE id = $1`, assetID).Scan(&assetSpaceID, &storageKey)
		// 查询失败或附件不属于当前空间时跳过，防止跨空间越权读取。
		if err != nil || assetSpaceID != spaceID {
			continue
		}
		// 打开底层存储中的附件读取流。
		rc, _, err := s.store.Open(storageKey)
		if err != nil {
			continue
		}
		// 读取附件内容并限制最大读取量为当前上传上限，防止大文件耗尽内存。
		data, err := io.ReadAll(io.LimitReader(rc, storage.MaxUploadBytes()))
		// 立即关闭读取流释放句柄（忽略关闭错误）。
		_ = rc.Close()
		// 读取失败时跳过该附件。
		if err != nil {
			continue
		}
		// 从存储键提取扩展名用于 DOCX 媒体命名。
		ext = filepath.Ext(storageKey)
		// 记录附件数据与相对路径重写映射。
		imgs[ref] = EmbeddedImage{Ext: ext, Data: data}
		rewrites[ref] = "assets/" + storageKey
	}
	// 返回附件映射与路径重写映射。
	return imgs, rewrites
}

// ExportDocument 导出单篇文档。
func (s *Service) ExportDocument(ctx context.Context, actor space.Actor, docID uuid.UUID, format string, bundleAssets, includeFrontmatter bool) (ExportedFile, error) {
	// 按调用者权限加载目标文档。
	d, err := s.docs.Get(ctx, actor, docID)
	if err != nil {
		return ExportedFile{}, err
	}
	// 获取文档 slug 作为导出文件主名，为空时回退为 "document"。
	safeSlug := d.Slug
	if safeSlug == "" {
		safeSlug = "document"
	}
	// 根据开关决定是否剥离 Markdown Frontmatter。
	md := StripFrontmatterIfNeeded(d.ContentMd, includeFrontmatter)

	// 按目标导出格式（忽略大小写）分发处理。
	switch strings.ToLower(format) {
	case "", "md", "markdown":
		// 不打包附件时直接返回原始 Markdown 文本文件。
		if !bundleAssets {
			return ExportedFile{
				Filename:    safeSlug + ".md",
				ContentType: "text/markdown; charset=utf-8",
				Data:        []byte(md),
			}, nil
		}
		// 收集同空间附件资源并计算相对路径重写映射。
		imgs, rewrites := s.collectAssets(ctx, d.SpaceID, md)
		// 将正文中的所有附件接口链接替换为包内相对路径。
		for oldRef, newRel := range rewrites {
			md = strings.ReplaceAll(md, oldRef, newRel)
		}
		// 创建内存缓冲区与 ZIP 写入器打包文档与附件。
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		// 写入改写后的 Markdown 文档条目（沿用原逻辑忽略创建与写入错误）。
		mw, _ := zw.Create(safeSlug + ".md")
		_, _ = mw.Write([]byte(md))
		// 将引用的附件文件写入 ZIP 的 assets/ 目录下。
		for oldRef, rel := range rewrites {
			if img, ok := imgs[oldRef]; ok {
				aw, _ := zw.Create(rel)
				_, _ = aw.Write(img.Data)
			}
		}
		// 关闭 ZIP 写入器完成归档。
		if err := zw.Close(); err != nil {
			return ExportedFile{}, err
		}
		// 返回包含文档与附件的 ZIP 下载对象。
		return ExportedFile{
			Filename:    safeSlug + ".zip",
			ContentType: "application/zip",
			Data:        buf.Bytes(),
		}, nil

	case "docx":
		// 收集同空间图片资源供 DOCX 内嵌。
		imgs, _ := s.collectAssets(ctx, d.SpaceID, md)
		// 解析并剥离 Frontmatter，取正文内容传给 DOCX 渲染器。
		_, _, body := chunker.ParseFrontmatter(md)
		// 调用原生 OOXML 渲染器生成 .docx 字节数据，仅嵌入图片附件。
		data, err := RenderDOCX(d.Title, body, imageAssetsOnly(imgs))
		if err != nil {
			return ExportedFile{}, err
		}
		// 返回 DOCX 下载对象与标准 MIME 类型。
		return ExportedFile{
			Filename:    safeSlug + ".docx",
			ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			Data:        data,
		}, nil

	case "html":
		// 解析并剥离 Frontmatter，仅渲染正文部分。
		_, _, body := chunker.ParseFrontmatter(md)
		// 准备接收 Goldmark HTML 片段的缓冲区。
		var out bytes.Buffer
		// 构造启用表格扩展的 Goldmark Markdown 解析器。
		parser := goldmark.New(goldmark.WithExtensions(extension.Table))
		// 将正文 Markdown 转换为 HTML 片段（忽略转换错误）。
		_ = parser.Convert([]byte(body), &out)
		// 包装为带内联样式的 HTML5 文档并对标题做 HTML 转义。
		page := fmt.Sprintf(`<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8"><title>%s</title><style>body{max-width:860px;margin:32px auto;padding:0 20px;font-family:system-ui,sans-serif;line-height:1.7;color:#111827}pre{background:#f3f4f6;padding:12px;border-radius:8px;overflow:auto}table{border-collapse:collapse;width:100%%}th,td{border:1px solid #d1d5db;padding:6px 10px}</style></head><body><h1>%s</h1>%s</body></html>`,
			html.EscapeString(d.Title), html.EscapeString(d.Title), out.String(),
		)
		// 返回独立 HTML 下载对象。
		return ExportedFile{
			Filename:    safeSlug + ".html",
			ContentType: "text/html; charset=utf-8",
			Data:        []byte(page),
		}, nil

	case "pdf":
		// 在系统 PATH 中查找 typst 可执行文件，缺失时返回专用哨兵错误。
		typstBin, err := exec.LookPath("typst")
		if err != nil {
			return ExportedFile{}, ErrPDFEngineMissing
		}
		// 创建用于存放 Typst 源文件与编译输出的临时目录。
		tmpDir, err := os.MkdirTemp("", "sw-pdf-*")
		if err != nil {
			return ExportedFile{}, err
		}
		// 函数返回前清理临时目录避免磁盘残留。
		defer os.RemoveAll(tmpDir)
		// 拼接临时 Typst 源文件路径与目标 PDF 输出路径。
		srcPath := filepath.Join(tmpDir, "doc.typ")
		pdfPath := filepath.Join(tmpDir, "doc.pdf")
		// 将转换后的 Typst 源码以仅属主可读写权限（0600）写入临时文件。
		if err := os.WriteFile(srcPath, []byte(MarkdownToTypst(d.Title, md)), 0o600); err != nil {
			return ExportedFile{}, err
		}
		// 调用 typst compile 命令编译 PDF，携带请求上下文以支持超时/取消。
		if out, err := exec.CommandContext(ctx, typstBin, "compile", srcPath, pdfPath).CombinedOutput(); err != nil {
			return ExportedFile{}, fmt.Errorf("typst compile failed: %s", string(out))
		}
		// 读取编译生成的 PDF 文件字节。
		pdfData, err := os.ReadFile(pdfPath)
		if err != nil {
			return ExportedFile{}, err
		}
		// 返回 PDF 下载对象。
		return ExportedFile{
			Filename:    safeSlug + ".pdf",
			ContentType: "application/pdf",
			Data:        pdfData,
		}, nil

	default:
		// 未知导出格式直接返回错误。
		return ExportedFile{}, fmt.Errorf("unsupported export format: %s", format)
	}
}

// ExportSpaceZIP 导出空间内全部可读 Markdown 文档与附件 ZIP。
func (s *Service) ExportSpaceZIP(ctx context.Context, actor space.Actor, spaceID uuid.UUID) (ExportedFile, error) {
	// 校验调用者对目标空间的访问权限并读取空间元数据。
	sp, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	// 无权限或不存在时统一映射为 doc.ErrNotFound。
	if err != nil {
		return ExportedFile{}, doc.ErrNotFound
	}
	// 按树路径与排序号查询空间内所有未删除且非文件夹的文档。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT slug, content_md FROM documents
		WHERE space_id = $1 AND deleted_at IS NULL AND is_folder = false
		ORDER BY tree_path, sort_order
	`, spaceID)
	// 查询失败时向上返回数据库错误。
	if err != nil {
		return ExportedFile{}, err
	}
	// 退出函数前确保关闭结果集连接。
	defer rows.Close()

	// 初始化内存缓冲区与 ZIP 写入器。
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// 记录已写入 ZIP 的附件相对路径，避免重复打包共享附件。
	addedAssets := map[string]bool{}
	// 逐行读取文档记录并写入 ZIP 归档。
	for rows.Next() {
		var slug, content string
		// 扫描当前文档的 slug 与 Markdown 正文。
		if err := rows.Scan(&slug, &content); err != nil {
			return ExportedFile{}, err
		}
		// 收集当前文档引用的空间附件及相对路径重写映射。
		imgs, rewrites := s.collectAssets(ctx, spaceID, content)
		// 替换正文中的附件接口引用并首次写入附件数据。
		for oldRef, rel := range rewrites {
			content = strings.ReplaceAll(content, oldRef, rel)
			// 避免同一附件被多篇文档引用时重复写入 ZIP。
			if !addedAssets[rel] {
				if img, ok := imgs[oldRef]; ok {
					// 在 ZIP 中创建并写入附件条目（沿用原逻辑忽略错误）。
					aw, _ := zw.Create(rel)
					_, _ = aw.Write(img.Data)
					addedAssets[rel] = true
				}
			}
		}
		// 在 ZIP 中创建 <slug>.md 条目并写入改写后的正文（沿用原逻辑忽略错误）。
		w, _ := zw.Create(slug + ".md")
		_, _ = w.Write([]byte(content))
	}
	// 关闭 ZIP 写入器以完成归档索引写入。
	if err := zw.Close(); err != nil {
		return ExportedFile{}, err
	}
	// 返回空间级 Markdown 归档 ZIP 下载对象。
	return ExportedFile{
		Filename:    sp.Slug + "-markdown.zip",
		ContentType: "application/zip",
		Data:        buf.Bytes(),
	}, nil
}
