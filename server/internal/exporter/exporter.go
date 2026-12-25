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

var (
	ErrPDFEngineMissing = errors.New("typst pdf engine not installed")
	reAssetRef          = regexp.MustCompile(`/api/v1/assets/([0-9a-fA-F-]{36})`)
)

// Service 提供单篇（MD/DOCX/PDF/HTML）与空间级 ZIP 导出。
type Service struct {
	rt     *runtime.Runtime
	spaces *space.Service
	docs   *doc.Service
	store  storage.Store
	audit  *audit.Service
}

// NewService 创建导出服务。
func NewService(rt *runtime.Runtime, spaces *space.Service, docs *doc.Service, store storage.Store) *Service {
	return &Service{rt: rt, spaces: spaces, docs: docs, store: store}
}

// SetAudit 注入审计日志服务。
func (s *Service) SetAudit(svc *audit.Service) {
	s.audit = svc
}

// ExportedFile 是下载响应元数据与内容。
type ExportedFile struct {
	Filename    string
	ContentType string
	Data        []byte
}

func StripFrontmatterIfNeeded(md string, include bool) string {
	if include {
		return md
	}
	_, _, body := chunker.ParseFrontmatter(md)
	return body
}

// MarkdownToTypst 将 Markdown 轻量转换为 Typst 排版源码。
func MarkdownToTypst(title, md string) string {
	_, _, body := chunker.ParseFrontmatter(md)
	var b strings.Builder
	b.WriteString("#set page(margin: 2cm, numbering: \"1 / 1\")\n")
	b.WriteString("#set text(size: 10.5pt)\n")
	b.WriteString("#show raw.where(block: true): set block(fill: luma(244), inset: 8pt, radius: 4pt, width: 100%)\n\n")
	if t := strings.TrimSpace(title); t != "" {
		b.WriteString("= " + escapeTypst(t) + "\n\n")
	}
	inCode := false
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inCode = !inCode
			b.WriteString(line + "\n")
			continue
		}
		if inCode {
			b.WriteString(line + "\n")
			continue
		}
		if strings.HasPrefix(line, "#") {
			hashes := 0
			for hashes < len(line) && line[hashes] == '#' {
				hashes++
			}
			if hashes >= 1 && hashes <= 6 && hashes < len(line) && line[hashes] == ' ' {
				b.WriteString(strings.Repeat("=", hashes) + " " + escapeTypst(strings.TrimSpace(line[hashes+1:])) + "\n")
				continue
			}
		}
		b.WriteString(escapeTypst(line) + "\n")
	}
	return b.String()
}

func escapeTypst(s string) string {
	r := strings.NewReplacer("#", `\#`, "$", `\$`, "@", `\@`, "<", `\<`, ">", `\>`)
	return r.Replace(s)
}

func (s *Service) collectAssets(ctx context.Context, spaceID uuid.UUID, markdown string) (map[string]EmbeddedImage, map[string]string) {
	imgs := map[string]EmbeddedImage{}
	rewrites := map[string]string{}
	matches := reAssetRef.FindAllStringSubmatch(markdown, -1)
	for _, m := range matches {
		ref := m[0]
		if _, exists := imgs[ref]; exists {
			continue
		}
		assetID, err := uuid.Parse(m[1])
		if err != nil {
			continue
		}
		var storageKey, ext string
		var assetSpaceID uuid.UUID
		err = s.rt.Pool().QueryRow(ctx, `SELECT space_id, storage_key FROM attachments WHERE id = $1`, assetID).Scan(&assetSpaceID, &storageKey)
		if err != nil || assetSpaceID != spaceID {
			continue
		}
		rc, _, err := s.store.Open(storageKey)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(rc, 10<<20))
		_ = rc.Close()
		if err != nil {
			continue
		}
		ext = filepath.Ext(storageKey)
		imgs[ref] = EmbeddedImage{Ext: ext, Data: data}
		rewrites[ref] = "assets/" + storageKey
	}
	return imgs, rewrites
}

// ExportDocument 导出单篇文档。
func (s *Service) ExportDocument(ctx context.Context, actor space.Actor, docID uuid.UUID, format string, bundleAssets, includeFrontmatter bool) (ExportedFile, error) {
	d, err := s.docs.Get(ctx, actor, docID)
	if err != nil {
		return ExportedFile{}, err
	}
	safeSlug := d.Slug
	if safeSlug == "" {
		safeSlug = "document"
	}
	md := StripFrontmatterIfNeeded(d.ContentMd, includeFrontmatter)

	switch strings.ToLower(format) {
	case "", "md", "markdown":
		if !bundleAssets {
			return ExportedFile{
				Filename:    safeSlug + ".md",
				ContentType: "text/markdown; charset=utf-8",
				Data:        []byte(md),
			}, nil
		}
		imgs, rewrites := s.collectAssets(ctx, d.SpaceID, md)
		for oldRef, newRel := range rewrites {
			md = strings.ReplaceAll(md, oldRef, newRel)
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		mw, _ := zw.Create(safeSlug + ".md")
		_, _ = mw.Write([]byte(md))
		for oldRef, rel := range rewrites {
			if img, ok := imgs[oldRef]; ok {
				aw, _ := zw.Create(rel)
				_, _ = aw.Write(img.Data)
			}
		}
		if err := zw.Close(); err != nil {
			return ExportedFile{}, err
		}
		return ExportedFile{
			Filename:    safeSlug + ".zip",
			ContentType: "application/zip",
			Data:        buf.Bytes(),
		}, nil

	case "docx":
		imgs, _ := s.collectAssets(ctx, d.SpaceID, md)
		_, _, body := chunker.ParseFrontmatter(md)
		data, err := RenderDOCX(d.Title, body, imgs)
		if err != nil {
			return ExportedFile{}, err
		}
		return ExportedFile{
			Filename:    safeSlug + ".docx",
			ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			Data:        data,
		}, nil

	case "html":
		_, _, body := chunker.ParseFrontmatter(md)
		var out bytes.Buffer
		parser := goldmark.New(goldmark.WithExtensions(extension.Table))
		_ = parser.Convert([]byte(body), &out)
		page := fmt.Sprintf(`<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8"><title>%s</title><style>body{max-width:860px;margin:32px auto;padding:0 20px;font-family:system-ui,sans-serif;line-height:1.7;color:#111827}pre{background:#f3f4f6;padding:12px;border-radius:8px;overflow:auto}table{border-collapse:collapse;width:100%%}th,td{border:1px solid #d1d5db;padding:6px 10px}</style></head><body><h1>%s</h1>%s</body></html>`,
			html.EscapeString(d.Title), html.EscapeString(d.Title), out.String(),
		)
		return ExportedFile{
			Filename:    safeSlug + ".html",
			ContentType: "text/html; charset=utf-8",
			Data:        []byte(page),
		}, nil

	case "pdf":
		typstBin, err := exec.LookPath("typst")
		if err != nil {
			return ExportedFile{}, ErrPDFEngineMissing
		}
		tmpDir, err := os.MkdirTemp("", "sw-pdf-*")
		if err != nil {
			return ExportedFile{}, err
		}
		defer os.RemoveAll(tmpDir)
		srcPath := filepath.Join(tmpDir, "doc.typ")
		pdfPath := filepath.Join(tmpDir, "doc.pdf")
		if err := os.WriteFile(srcPath, []byte(MarkdownToTypst(d.Title, md)), 0o600); err != nil {
			return ExportedFile{}, err
		}
		if out, err := exec.CommandContext(ctx, typstBin, "compile", srcPath, pdfPath).CombinedOutput(); err != nil {
			return ExportedFile{}, fmt.Errorf("typst compile failed: %s", string(out))
		}
		pdfData, err := os.ReadFile(pdfPath)
		if err != nil {
			return ExportedFile{}, err
		}
		return ExportedFile{
			Filename:    safeSlug + ".pdf",
			ContentType: "application/pdf",
			Data:        pdfData,
		}, nil

	default:
		return ExportedFile{}, fmt.Errorf("unsupported export format: %s", format)
	}
}

// ExportSpaceZIP 导出空间内全部可读 Markdown 文档与附件 ZIP。
func (s *Service) ExportSpaceZIP(ctx context.Context, actor space.Actor, spaceID uuid.UUID) (ExportedFile, error) {
	sp, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return ExportedFile{}, doc.ErrNotFound
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT slug, content_md FROM documents
		WHERE space_id = $1 AND deleted_at IS NULL AND is_folder = false
		ORDER BY tree_path, sort_order
	`, spaceID)
	if err != nil {
		return ExportedFile{}, err
	}
	defer rows.Close()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	addedAssets := map[string]bool{}
	for rows.Next() {
		var slug, content string
		if err := rows.Scan(&slug, &content); err != nil {
			return ExportedFile{}, err
		}
		imgs, rewrites := s.collectAssets(ctx, spaceID, content)
		for oldRef, rel := range rewrites {
			content = strings.ReplaceAll(content, oldRef, rel)
			if !addedAssets[rel] {
				if img, ok := imgs[oldRef]; ok {
					aw, _ := zw.Create(rel)
					_, _ = aw.Write(img.Data)
					addedAssets[rel] = true
				}
			}
		}
		w, _ := zw.Create(slug + ".md")
		_, _ = w.Write([]byte(content))
	}
	if err := zw.Close(); err != nil {
		return ExportedFile{}, err
	}
	return ExportedFile{
		Filename:    sp.Slug + "-markdown.zip",
		ContentType: "application/zip",
		Data:        buf.Bytes(),
	}, nil
}
