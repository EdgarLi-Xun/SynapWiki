package importer

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Service 执行本地文件、URL 抓取、Obsidian Vault 与 Git 仓库浅克隆导入。
type Service struct {
	rt       *runtime.Runtime
	spaces   *space.Service
	docs     *doc.Service
	store    storage.Store
	linkSync LinkSyncFunc
}

// NewService 创建导入服务。
func NewService(rt *runtime.Runtime, spaces *space.Service, docs *doc.Service) *Service {
	return &Service{rt: rt, spaces: spaces, docs: docs}
}

func (s *Service) requireWriteSpace(ctx context.Context, actor space.Actor, spaceID uuid.UUID) error {
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return doc.ErrNotFound
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return doc.ErrForbidden
	}
	return nil
}

// ImportParsed 把解析出的文档批量落库并发布触发索引。
func (s *Service) ImportParsed(ctx context.Context, actor space.Actor, spaceID uuid.UUID, items []ParsedDoc, sourceType string) ([]doc.Document, error) {
	if err := s.requireWriteSpace(ctx, actor, spaceID); err != nil {
		return nil, err
	}
	created := make([]doc.Document, 0, len(items))
	for _, item := range items {
		d, err := s.docs.Create(ctx, actor, spaceID, doc.CreateInput{
			Title:     item.Title,
			DocType:   "tech_doc",
			ContentMd: item.ContentMd,
		})
		if err != nil {
			continue
		}
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = $2 WHERE id = $1`, d.ID, sourceType)
		if pub, pErr := s.docs.Publish(ctx, actor, d.ID); pErr == nil {
			d = pub
		}
		created = append(created, d)
	}
	return created, nil
}

// ImportURL 通过 SSRF 防护客户端抓取单页 URL 并导入。
func (s *Service) ImportURL(ctx context.Context, actor space.Actor, spaceID uuid.UUID, rawURL string) (doc.Document, error) {
	if err := s.requireWriteSpace(ctx, actor, spaceID); err != nil {
		return doc.Document{}, err
	}
	parsedURL, err := ValidatePublicURL(ctx, rawURL)
	if err != nil {
		return doc.Document{}, err
	}
	client := NewSafeHTTPClient(15 * time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return doc.Document{}, err
	}
	req.Header.Set("User-Agent", "SynapWiki-Importer/0.1")
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, ErrBlockedURL) {
			return doc.Document{}, ErrBlockedURL
		}
		return doc.Document{}, fmt.Errorf("fetch url failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return doc.Document{}, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSingleBytes))
	if err != nil {
		return doc.Document{}, err
	}
	fallback := parsedURL.Hostname()
	title, md := HTMLToMarkdown(string(body), fallback)
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/markdown") {
		md = string(body)
		title = extractTitleFromMD(md, fallback)
	}
	docs, err := s.ImportParsed(ctx, actor, spaceID, []ParsedDoc{{Title: title, ContentMd: md}}, "url")
	if err != nil || len(docs) == 0 {
		return doc.Document{}, fmt.Errorf("save imported url doc failed")
	}
	return docs[0], nil
}

// GitImportInput Git 仓库手动拉取参数。
type GitImportInput struct {
	RepoURL     string `json:"repo_url"`
	Branch      string `json:"branch"`
	DocsSubpath string `json:"docs_subpath"`
	AuthToken   string `json:"auth_token"`
}

// ImportGit 执行无 shell 浅克隆导入仓库内的 Markdown 文件。
func (s *Service) ImportGit(ctx context.Context, actor space.Actor, spaceID uuid.UUID, in GitImportInput) ([]doc.Document, error) {
	if err := s.requireWriteSpace(ctx, actor, spaceID); err != nil {
		return nil, err
	}
	u, err := url.Parse(strings.TrimSpace(in.RepoURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%w: only http/https git repo urls allowed", ErrBlockedURL)
	}
	if _, err := ValidatePublicURL(ctx, u.String()); err != nil {
		return nil, err
	}
	if _, err := exec.LookPath("git"); err != nil {
		return nil, fmt.Errorf("git binary not installed")
	}
	branch := strings.TrimSpace(in.Branch)
	if strings.HasPrefix(branch, "-") {
		return nil, fmt.Errorf("invalid branch name")
	}
	tmpDir, err := os.MkdirTemp("", "sw-git-import-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	args := []string{"clone", "--depth", "1"}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	if tok := strings.TrimSpace(in.AuthToken); tok != "" {
		// 使用 http.extraHeader 避免 Token 出现在 URL 或进程参数报错中。
		encoded := base64.StdEncoding.EncodeToString([]byte("oauth2:" + tok))
		args = append(args, "-c", "http.extraHeader=Authorization: Basic "+encoded)
	}
	args = append(args, "--", u.String(), tmpDir)

	cloneCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cloneCtx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if _, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("git clone failed")
	}

	sub := filepath.Clean(strings.TrimPrefix(strings.TrimSpace(in.DocsSubpath), "/"))
	if sub == "." || sub == "" {
		sub = ""
	}
	if strings.HasPrefix(sub, "..") || strings.Contains(sub, `..`) {
		return nil, fmt.Errorf("invalid docs_subpath")
	}
	scanRoot := filepath.Join(tmpDir, sub)
	rel, err := filepath.Rel(tmpDir, scanRoot)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, fmt.Errorf("invalid docs_subpath")
	}

	parsed := []ParsedDoc{}
	_ = filepath.WalkDir(scanRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			if d != nil && d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if len(parsed) >= 100 {
			return filepath.SkipAll
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".md" && ext != ".markdown" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) > maxSingleBytes {
			return nil
		}
		base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		parsed = append(parsed, ParsedDoc{
			Title:     extractTitleFromMD(string(raw), base),
			ContentMd: string(raw),
		})
		return nil
	})
	if len(parsed) == 0 {
		return nil, fmt.Errorf("repository subpath contains no markdown files")
	}
	return s.ImportParsed(ctx, actor, spaceID, parsed, "git")
}
