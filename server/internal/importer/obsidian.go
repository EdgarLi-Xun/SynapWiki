package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/rag/chunker"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

const (
	maxVaultEntries = 5000
	maxVaultBytes   = int64(100) << 20
)

var (
	reObsidianImg = regexp.MustCompile(`!\[\[([^\]|]+)(?:\|[^\]]+)?\]\]`)
	reMDImg       = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)
)

// LinkSyncFunc 用于导入结束后批量同步 [[WikiLink]] 双向链接。
type LinkSyncFunc func(ctx context.Context, actor space.Actor, docID uuid.UUID) (int, error)

// SetVaultDeps 注入 Obsidian Vault 导入所需的附件存储与双链同步函数。
func (s *Service) SetVaultDeps(store storage.Store, linkSync LinkSyncFunc) {
	s.store = store
	s.linkSync = linkSync
}

// RewriteObsidianImages 将 ![[img.png]] 与相对路径 ![](attachments/img.png) 重写为 /api/v1/assets/{id}。
func RewriteObsidianImages(md string, byPath, byBase map[string]string) string {
	resolve := func(raw string) string {
		cleaned := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
		cleaned = strings.TrimPrefix(cleaned, "./")
		lower := strings.ToLower(cleaned)
		if u, ok := byPath[lower]; ok {
			return u
		}
		if u, ok := byBase[strings.ToLower(path.Base(cleaned))]; ok {
			return u
		}
		return ""
	}
	out := reObsidianImg.ReplaceAllStringFunc(md, func(m string) string {
		sub := reObsidianImg.FindStringSubmatch(m)
		if len(sub) < 2 {
			return m
		}
		if u := resolve(sub[1]); u != "" {
			return fmt.Sprintf("![%s](%s)", path.Base(sub[1]), u)
		}
		return m
	})
	out = reMDImg.ReplaceAllStringFunc(out, func(m string) string {
		sub := reMDImg.FindStringSubmatch(m)
		if len(sub) < 3 {
			return m
		}
		target := strings.TrimSpace(sub[2])
		if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "/api/") {
			return m
		}
		if u := resolve(target); u != "" {
			return fmt.Sprintf("![%s](%s)", sub[1], u)
		}
		return m
	})
	return out
}

func isImageExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

// ImportObsidianVault 导入 Obsidian Vault ZIP（保留目录层级、Frontmatter、相对图片与 [[WikiLink]]）。
func (s *Service) ImportObsidianVault(ctx context.Context, actor space.Actor, spaceID uuid.UUID, zipBytes []byte) ([]doc.Document, error) {
	if err := s.requireWriteSpace(ctx, actor, spaceID); err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, fmt.Errorf("invalid zip archive")
	}
	if len(zr.File) > maxVaultEntries {
		return nil, fmt.Errorf("vault zip exceeds entry limit")
	}

	var total int64
	imgByPath := map[string]string{}
	imgByBase := map[string]string{}
	type mdEntry struct {
		relPath string
		data    []byte
	}
	mds := []mdEntry{}

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean := path.Clean(strings.ReplaceAll(f.Name, `\`, "/"))
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") || strings.Contains(clean, "/../") || strings.HasPrefix(clean, ".obsidian/") || strings.Contains(clean, "/.obsidian/") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		remaining := maxVaultBytes - total
		if remaining <= 0 {
			_ = rc.Close()
			return nil, fmt.Errorf("vault zip exceeds size limit")
		}
		raw, err := io.ReadAll(io.LimitReader(rc, remaining+1))
		_ = rc.Close()
		if err != nil {
			continue
		}
		total += int64(len(raw))
		if total > maxVaultBytes {
			return nil, fmt.Errorf("vault zip exceeds size limit")
		}

		ext := strings.ToLower(filepath.Ext(clean))
		if isImageExt(ext) && s.store != nil {
			key, size, detected, sErr := s.store.Save(ctx, bytes.NewReader(raw), path.Base(clean), "")
			if sErr == nil {
				att, dErr := s.rt.Queries().CreateAttachment(ctx, dbgen.CreateAttachmentParams{
					SpaceID:     spaceID,
					Filename:    path.Base(clean),
					ContentType: detected,
					SizeBytes:   size,
					StorageKey:  key,
					CreatedBy:   actor.ID,
				})
				if dErr == nil {
					url := "/api/v1/assets/" + att.ID.String()
					imgByPath[strings.ToLower(clean)] = url
					imgByBase[strings.ToLower(path.Base(clean))] = url
				} else {
					_ = s.store.Delete(key)
				}
			}
			continue
		}
		if ext == ".md" || ext == ".markdown" {
			mds = append(mds, mdEntry{relPath: clean, data: raw})
		}
	}

	folderCache := map[string]uuid.UUID{}
	ensureFolder := func(dir string) *uuid.UUID {
		if dir == "" || dir == "." {
			return nil
		}
		parts := strings.Split(dir, "/")
		curPath := ""
		var parentID *uuid.UUID
		for _, seg := range parts {
			if seg == "" || seg == "." {
				continue
			}
			if curPath == "" {
				curPath = seg
			} else {
				curPath += "/" + seg
			}
			if id, ok := folderCache[curPath]; ok {
				pid := id
				parentID = &pid
				continue
			}
			created, err := s.docs.Create(ctx, actor, spaceID, doc.CreateInput{
				ParentID: parentID,
				IsFolder: true,
				Title:    seg,
				DocType:  "tech_doc",
			})
			if err != nil {
				return parentID
			}
			folderCache[curPath] = created.ID
			pid := created.ID
			parentID = &pid
		}
		return parentID
	}

	createdDocs := make([]doc.Document, 0, len(mds))
	for _, entry := range mds {
		parentID := ensureFolder(path.Dir(entry.relPath))
		rawMD := RewriteObsidianImages(string(entry.data), imgByPath, imgByBase)
		_, _, _ = chunker.ParseFrontmatter(rawMD)
		title := strings.TrimSuffix(path.Base(entry.relPath), path.Ext(entry.relPath))
		d, err := s.docs.Create(ctx, actor, spaceID, doc.CreateInput{
			ParentID:  parentID,
			Title:     title,
			DocType:   "tech_doc",
			ContentMd: rawMD,
		})
		if err != nil {
			continue
		}
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = 'import' WHERE id = $1`, d.ID)
		if pub, pErr := s.docs.Publish(ctx, actor, d.ID); pErr == nil {
			d = pub
		}
		createdDocs = append(createdDocs, d)
	}

	if s.linkSync != nil {
		for _, d := range createdDocs {
			_, _ = s.linkSync(ctx, actor, d.ID)
		}
	}
	return createdDocs, nil
}

// ImportObsidian 处理 POST /api/v1/spaces/{id}/import/obsidian。
func (h *Handler) ImportObsidian(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	if err := r.ParseMultipartForm(100 << 20); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "无法解析 Vault ZIP")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "MISSING_FILE", "请上传 Obsidian Vault .zip")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxVaultBytes+1))
	if err != nil || int64(len(raw)) > maxVaultBytes {
		httpx.Error(w, r, http.StatusBadRequest, "FILE_TOO_LARGE", "Vault 压缩包超出 100MB 上限")
		return
	}
	docs, err := h.svc.ImportObsidianVault(r.Context(), actorFrom(r), spaceID, raw)
	if err != nil {
		slog.Error("obsidian import error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "IMPORT_FAILED", "Obsidian Vault 导入失败")
		return
	}
	httpx.Data(w, http.StatusCreated, map[string]any{"count": len(docs), "documents": docs})
}
