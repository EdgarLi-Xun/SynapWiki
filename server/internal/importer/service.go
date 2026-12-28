// Package importer 提供本地文件、URL 抓取、Obsidian Vault、字幕及 Git 仓库浅克隆等文档导入能力。
package importer

import (
	"bytes"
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
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Service 执行本地文件、URL 抓取、Obsidian Vault 与 Git 仓库浅克隆导入。
type Service struct {
	// rt 运行时依赖，用于获取数据库连接池执行来源标记等 SQL 更新。
	rt *runtime.Runtime
	// spaces 空间服务，用于校验操作者对目标空间的访问与写入权限。
	spaces *space.Service
	// docs 文档服务，用于创建草稿并发布文档以触发检索索引。
	docs *doc.Service
	// store 对象存储接口，供包内附件或导入资源持久化流程使用（可为空）。
	store storage.Store
	// linkSync 双链同步回调函数，用于在导入后同步文档间引用关系（可为空）。
	linkSync LinkSyncFunc
	// allowPrivateGit 是否允许克隆内网或私有 GitLab/Gitea 地址（默认 false）。
	allowPrivateGit bool
}

// SetAllowPrivateGit 控制是否允许导入内网/私有 GitLab/Gitea 地址（默认 false）。
func (s *Service) SetAllowPrivateGit(allow bool) {
	// 更新私有 Git 仓库导入开关。
	s.allowPrivateGit = allow
}

// NewService 创建导入服务。
func NewService(rt *runtime.Runtime, spaces *space.Service, docs *doc.Service) *Service {
	// 组装运行时、空间服务和文档服务并返回导入服务实例。
	return &Service{rt: rt, spaces: spaces, docs: docs}
}

// requireWriteSpace 校验操作者是否存在目标空间且具备写入权限。
func (s *Service) requireWriteSpace(ctx context.Context, actor space.Actor, spaceID uuid.UUID) error {
	// 解析目标空间信息及操作者的成员身份。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	// 空间不存在或无权查看时统一返回文档未找到错误，避免泄露空间存在性。
	if err != nil {
		return doc.ErrNotFound
	}
	// 根据全局角色、空间可见性与成员关系校验是否允许写入。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return doc.ErrForbidden
	}
	// 权限校验通过，返回 nil。
	return nil
}

// ImportParsed 把解析出的文档批量落库并发布触发索引。
func (s *Service) ImportParsed(ctx context.Context, actor space.Actor, spaceID uuid.UUID, items []ParsedDoc, sourceType string) ([]doc.Document, error) {
	return s.importParsed(ctx, actor, spaceID, items, sourceType, true)
}

// ImportParsedDraft 把解析出的文档批量落库但不立即发布，供随后保留原件时只发布一次。
func (s *Service) ImportParsedDraft(ctx context.Context, actor space.Actor, spaceID uuid.UUID, items []ParsedDoc, sourceType string) ([]doc.Document, error) {
	return s.importParsed(ctx, actor, spaceID, items, sourceType, false)
}

// importParsed 按 publish 开关决定是否在落库后立即发布。
func (s *Service) importParsed(ctx context.Context, actor space.Actor, spaceID uuid.UUID, items []ParsedDoc, sourceType string, publish bool) ([]doc.Document, error) {
	// 先确认操作者对目标空间拥有写入权限。
	if err := s.requireWriteSpace(ctx, actor, spaceID); err != nil {
		return nil, err
	}
	// 按输入条目数量预分配成功创建的文档结果切片。
	created := make([]doc.Document, 0, len(items))
	// 逐条创建并尝试发布解析出的文档。
	for _, item := range items {
		// 默认以 tech_doc 类型创建文档草稿。
		d, err := s.docs.Create(ctx, actor, spaceID, doc.CreateInput{
			Title:     item.Title,
			DocType:   "tech_doc",
			ContentMd: item.ContentMd,
		})
		// 单条创建失败时跳过该条目，继续处理其余文档。
		if err != nil {
			continue
		}
		// 回写文档来源类型（忽略非关键 SQL 更新错误）。
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = $2 WHERE id = $1`, d.ID, sourceType)
		// 需要立即发布时触发索引构建；发布成功时使用最新版本覆盖返回值。
		if publish {
			if pub, pErr := s.docs.Publish(ctx, actor, d.ID); pErr == nil {
				d = pub
			}
		}
		// 将成功落库的文档追加到返回切片。
		created = append(created, d)
	}
	// 返回本次批量导入成功的文档列表。
	return created, nil
}

// PublishImported 发布已导入文档，用于保留原件失败后的兜底索引。
func (s *Service) PublishImported(ctx context.Context, actor space.Actor, created doc.Document) (doc.Document, error) {
	return s.docs.Publish(ctx, actor, created.ID)
}

// keepOriginalExt 判断导入文件是否属于可保留原件并在线预览的格式。
func keepOriginalExt(filename string) bool {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".pdf", ".docx", ".xlsx", ".pptx":
		return true
	default:
		return false
	}
}

// AttachOriginal 将导入原文件保存为文档附件，并在正文顶部插入附件引用后重新发布以维持检索索引。
func (s *Service) AttachOriginal(ctx context.Context, actor space.Actor, spaceID uuid.UUID, created doc.Document, filename string, data []byte) (doc.Document, error) {
	if s.store == nil || len(data) == 0 {
		return created, nil
	}
	key, size, detected, err := s.store.Save(ctx, bytes.NewReader(data), filename, "")
	if err != nil {
		return created, err
	}
	safeName := sanitizeImportFilename(filename)
	att, err := s.rt.Queries().CreateAttachment(ctx, dbgen.CreateAttachmentParams{
		SpaceID:     spaceID,
		DocumentID:  pgtype.UUID{Bytes: created.ID, Valid: true},
		Filename:    safeName,
		ContentType: detected,
		SizeBytes:   size,
		StorageKey:  key,
		CreatedBy:   actor.ID,
	})
	if err != nil {
		_ = s.store.Delete(key)
		return created, err
	}
	link := fmt.Sprintf("[%s](/api/v1/assets/%s)", safeName, att.ID.String())
	content := link + "\n\n" + created.ContentMd
	updated, err := s.docs.Update(ctx, actor, created.ID, doc.UpdateInput{ContentMd: &content})
	if err != nil {
		return created, err
	}
	pub, pErr := s.docs.Publish(ctx, actor, updated.ID)
	if pErr != nil {
		return updated, pErr
	}
	return pub, nil
}

// sanitizeImportFilename 清洗导入原文件名，避免路径穿越与过长名称入库。
func sanitizeImportFilename(raw string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	if base == "" || base == "." || base == "/" {
		return "file"
	}
	runes := []rune(base)
	if len(runes) > 200 {
		return string(runes[:200])
	}
	return base
}

// ImportURL 通过 SSRF 防护客户端抓取单页 URL 并导入。
func (s *Service) ImportURL(ctx context.Context, actor space.Actor, spaceID uuid.UUID, rawURL string) (doc.Document, error) {
	// 校验目标空间写入权限。
	if err := s.requireWriteSpace(ctx, actor, spaceID); err != nil {
		return doc.Document{}, err
	}
	// 预校验 URL 协议与解析结果，确保仅指向公网地址。
	parsedURL, err := ValidatePublicURL(ctx, rawURL)
	if err != nil {
		return doc.Document{}, err
	}
	// 创建 15 秒超时且带拨号/重定向 SSRF 防护的安全 HTTP 客户端。
	client := NewSafeHTTPClient(15 * time.Second)
	// 构造带请求上下文的 HTTP GET 请求。
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return doc.Document{}, err
	}
	// 设置导入客户端标识 User-Agent。
	req.Header.Set("User-Agent", "SynapWiki-Importer/0.1")
	// 发起远端网页抓取请求。
	resp, err := client.Do(req)
	if err != nil {
		// 若在拨号或重定向阶段被 SSRF 规则拦截，原样返回 ErrBlockedURL。
		if errors.Is(err, ErrBlockedURL) {
			return doc.Document{}, ErrBlockedURL
		}
		// 其余网络或超时异常统一封装为通用抓取失败错误。
		return doc.Document{}, fmt.Errorf("fetch url failed")
	}
	// 确保函数返回前关闭响应体释放连接。
	defer resp.Body.Close()
	// 仅接受 2xx 成功状态码。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return doc.Document{}, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	// 按单文档大小上限读取响应体，防止超大响应耗尽内存。
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSingleBytes))
	if err != nil {
		return doc.Document{}, err
	}
	// 当内容未包含可用标题时，使用目标主机名作为兜底标题。
	fallback := parsedURL.Hostname()
	// 默认按 HTML 页面解析并转换为 Markdown。
	title, md := HTMLToMarkdown(string(body), fallback)
	// 若响应 Content-Type 表明为 Markdown 原文，则直接使用正文并提取标题。
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/markdown") {
		md = string(body)
		title = extractTitleFromMD(md, fallback)
	}
	// 将抓取结果作为单个 url 来源文档批量落库并发布。
	docs, err := s.ImportParsed(ctx, actor, spaceID, []ParsedDoc{{Title: title, ContentMd: md}}, "url")
	// 若落库失败或未创建任何文档，则返回保存失败错误。
	if err != nil || len(docs) == 0 {
		return doc.Document{}, fmt.Errorf("save imported url doc failed")
	}
	// 返回成功导入的首条文档。
	return docs[0], nil
}

// GitImportInput Git 仓库手动拉取参数。
type GitImportInput struct {
	// RepoURL 待克隆的 Git 仓库地址，仅支持 http/https 协议。
	RepoURL string `json:"repo_url"`
	// Branch 指定拉取的分支名（为空时使用仓库默认分支，禁止以 '-' 开头）。
	Branch string `json:"branch"`
	// DocsSubpath 仅扫描仓库内该相对子路径下的 Markdown 文件（为空时扫描仓库根目录）。
	DocsSubpath string `json:"docs_subpath"`
	// AuthToken 私有仓库访问令牌（为空时按匿名方式克隆）。
	AuthToken string `json:"auth_token"`
}

// ImportGit 执行无 shell 浅克隆导入仓库内的 Markdown 文件。
func (s *Service) ImportGit(ctx context.Context, actor space.Actor, spaceID uuid.UUID, in GitImportInput) ([]doc.Document, error) {
	// 校验操作者对目标空间的写入权限。
	if err := s.requireWriteSpace(ctx, actor, spaceID); err != nil {
		return nil, err
	}
	// 去除首尾空白后解析仓库地址。
	u, err := url.Parse(strings.TrimSpace(in.RepoURL))
	// 强制要求合法 URL、协议为 http/https 且主机名非空。
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%w: only http/https git repo urls allowed", ErrBlockedURL)
	}
	// 默认禁用私有网络 Git 仓库时，执行公网 IP SSRF 校验。
	if !s.allowPrivateGit {
		if _, err := ValidatePublicURL(ctx, u.String()); err != nil {
			return nil, err
		}
	}
	// 确认运行环境中已安装 git 可执行文件。
	if _, err := exec.LookPath("git"); err != nil {
		return nil, fmt.Errorf("git binary not installed")
	}
	// 清洗分支名并拦截以 '-' 开头的值，防止 git 参数注入。
	branch := strings.TrimSpace(in.Branch)
	if strings.HasPrefix(branch, "-") {
		return nil, fmt.Errorf("invalid branch name")
	}
	// 创建临时目录存放浅克隆结果。
	tmpDir, err := os.MkdirTemp("", "sw-git-import-*")
	if err != nil {
		return nil, err
	}
	// 函数退出时清理临时克隆目录。
	defer os.RemoveAll(tmpDir)

	// 组装浅克隆基础参数，仅拉取最新 1 次提交以降低带宽与磁盘开销。
	args := []string{"clone", "--depth", "1"}
	// 若指定了分支名，则追加 --branch 参数。
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	// 若提供了认证令牌，则通过 Base64 编码的 Basic 认证头注入。
	if tok := strings.TrimSpace(in.AuthToken); tok != "" {
		// 使用 http.extraHeader 避免 Token 出现在 URL 或进程参数报错中。
		encoded := base64.StdEncoding.EncodeToString([]byte("oauth2:" + tok))
		args = append(args, "-c", "http.extraHeader=Authorization: Basic "+encoded)
	}
	// 使用 "--" 分隔选项与仓库地址、目标目录，防止 URL 被解析为选项。
	args = append(args, "--", u.String(), tmpDir)

	// 为 git clone 设置 45 秒独立超时上下文。
	cloneCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	// 直接调用 git 二进制（不经过 shell），并禁用交互式凭据提示。
	cmd := exec.CommandContext(cloneCtx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	// 执行克隆命令；失败时返回脱敏后的错误提示，避免回显包含请求头的输出。
	if _, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("git clone failed")
	}

	// 规范化用户指定的文档子路径并去除前导斜杠。
	sub := filepath.Clean(strings.TrimPrefix(strings.TrimSpace(in.DocsSubpath), "/"))
	// "." 与空字符串均视为仓库根目录。
	if sub == "." || sub == "" {
		sub = ""
	}
	// 拒绝包含上级目录引用的路径，防止路径穿越。
	if strings.HasPrefix(sub, "..") || strings.Contains(sub, `..`) {
		return nil, fmt.Errorf("invalid docs_subpath")
	}
	// 拼接扫描根目录并计算相对临时目录的路径做二次边界校验。
	scanRoot := filepath.Join(tmpDir, sub)
	rel, err := filepath.Rel(tmpDir, scanRoot)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, fmt.Errorf("invalid docs_subpath")
	}

	// 收集最多 100 个符合条件的 Markdown 文档。
	parsed := []ParsedDoc{}
	// 递归遍历扫描目录读取 Markdown 文件。
	_ = filepath.WalkDir(scanRoot, func(path string, d fs.DirEntry, walkErr error) error {
		// 跳过遍历错误项和目录；遇到 .git 目录时整体剪枝。
		if walkErr != nil || d.IsDir() {
			if d != nil && d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		// 单次仓库导入最多收集 100 篇文档，达到上限后终止遍历。
		if len(parsed) >= 100 {
			return filepath.SkipAll
		}
		// 仅处理 .md 和 .markdown 后缀的文件。
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".md" && ext != ".markdown" {
			return nil
		}
		// 读取文件原始内容，失败或超过单文件大小上限时跳过。
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) > maxSingleBytes {
			return nil
		}
		// 以去扩展名后的文件名作为兜底标题，从正文提取标题并加入待导入列表。
		base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		parsed = append(parsed, ParsedDoc{
			Title:     extractTitleFromMD(string(raw), base),
			ContentMd: string(raw),
		})
		return nil
	})
	// 若扫描路径下未找到任何有效 Markdown 文件，则返回错误。
	if len(parsed) == 0 {
		return nil, fmt.Errorf("repository subpath contains no markdown files")
	}
	// 将解析出的文档以 git 来源批量落库并发布。
	return s.ImportParsed(ctx, actor, spaceID, parsed, "git")
}
