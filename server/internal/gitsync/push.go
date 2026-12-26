// Git Push 变更解析、文档过期自动标记与 GitHub/GitLab 双向回写实现。

package gitsync

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// ExtractChangedFilesFromPush 解析 GitHub / GitLab Push Webhook 中的变更文件路径清单。
func ExtractChangedFilesFromPush(payload []byte) []string {
	// 定义 Push Webhook 载荷的最小解析结构，覆盖 commits 与 head_commit 两个字段。
	var raw struct {
		// Commits 表示本次推送包含的提交列表。
		Commits []struct {
			// Added 表示该提交新增的文件路径列表。
			Added []string `json:"added"`
			// Modified 表示该提交修改的文件路径列表。
			Modified []string `json:"modified"`
			// Removed 表示该提交删除的文件路径列表。
			Removed []string `json:"removed"`
		} `json:"commits"`
		// HeadCommit 表示推送的头部提交（部分平台仅在此处或同时提供变更文件），可为空。
		HeadCommit *struct {
			// Added 表示头部提交新增的文件路径列表。
			Added []string `json:"added"`
			// Modified 表示头部提交修改的文件路径列表。
			Modified []string `json:"modified"`
			// Removed 表示头部提交删除的文件路径列表。
			Removed []string `json:"removed"`
		} `json:"head_commit"`
	}
	// 反序列化 JSON 载荷；解析失败时返回 nil 避免阻塞后续同步流程。
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil
	}
	// seen 用于对规范化后的文件路径去重。
	seen := map[string]bool{}
	// out 保存按出现顺序收集的去重变更文件路径。
	out := []string{}
	// add 规范化列表中的每个路径并去重追加到 out。
	add := func(list []string) {
		// 遍历传入的文件路径切片。
		for _, f := range list {
			// 去除首尾空白后拼接前导 "/" 做 POSIX 路径清理，再剥离前导 "/" 得到规范相对路径。
			norm := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(f)), "/")
			// 跳过空路径和已经记录过的重复路径。
			if norm == "" || seen[norm] {
				continue
			}
			// 标记为已见并追加到结果切片。
			seen[norm] = true
			out = append(out, norm)
		}
	}
	// 汇总所有提交中的新增、修改与删除文件。
	for _, c := range raw.Commits {
		add(c.Added)
		add(c.Modified)
		add(c.Removed)
	}
	// 若存在头部提交对象，同样合并其新增、修改与删除文件。
	if raw.HeadCommit != nil {
		add(raw.HeadCommit.Added)
		add(raw.HeadCommit.Modified)
		add(raw.HeadCommit.Removed)
	}
	// 返回去重后的变更文件路径清单。
	return out
}

// MatchCodePaths 判断变更文件列表是否命中文档 frontmatter.code_paths（支持精确、目录前缀与通配符）。
func MatchCodePaths(changedFiles, codePaths []string) bool {
	// 外层遍历每个变更文件路径。
	for _, cf := range changedFiles {
		// 规范化当前变更文件路径，去除首尾空白与多余分隔符。
		normFile := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(cf)), "/")
		// 内层遍历文档声明的 code_paths 匹配规则。
		for _, pat := range codePaths {
			// 去除规则首尾空白与前导 "/" 以便与规范相对路径比较。
			p := strings.TrimPrefix(strings.TrimSpace(pat), "/")
			// 忽略空规则。
			if p == "" {
				continue
			}
			// 处理以 "/**" 结尾的递归目录通配规则。
			if strings.HasSuffix(p, "/**") {
				// 提取目录前缀，匹配目录本身或其任意后代文件。
				prefix := strings.TrimSuffix(p, "/**")
				if normFile == prefix || strings.HasPrefix(normFile, prefix+"/") {
					return true
				}
				continue
			}
			// 处理以 "/" 结尾的目录前缀规则。
			if strings.HasSuffix(p, "/") {
				if strings.HasPrefix(normFile, p) {
					return true
				}
				continue
			}
			// 按 path.Match 通配符、精确相等或子路径前缀判断命中（忽略无效模式错误）。
			if matched, _ := path.Match(p, normFile); matched || normFile == p || strings.HasPrefix(normFile, p+"/") {
				return true
			}
		}
	}
	// 所有文件均未命中任何规则时返回 false。
	return false
}

// MarkStaleByCodeChanges 将空间内 frontmatter.code_paths 命中变更文件的文档自动标为待复核过期。
func (s *Service) MarkStaleByCodeChanges(ctx context.Context, spaceID uuid.UUID, changedFiles []string) []string {
	// 没有变更文件时直接返回 nil，避免无意义查库。
	if len(changedFiles) == 0 {
		return nil
	}
	// 查询目标空间内未删除、非文件夹且 frontmatter.code_paths 为 JSON 数组的文档。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, title, COALESCE(frontmatter->'code_paths', '[]'::jsonb)
		FROM documents
		WHERE space_id = $1 AND deleted_at IS NULL AND is_folder = false
		  AND jsonb_typeof(frontmatter->'code_paths') = 'array'
	`, spaceID)
	// 查询出错时降级返回 nil，不影响主同步任务继续执行。
	if err != nil {
		return nil
	}
	// 函数退出前关闭数据库结果集释放连接。
	defer rows.Close()

	// hit 记录命中代码变更规则的文档标识与标题。
	type hit struct {
		// id 表示命中的文档 UUID。
		id uuid.UUID
		// title 表示命中的文档标题。
		title string
	}
	// hits 收集所有需要标记为待复核过期的文档。
	hits := []hit{}
	// 逐行扫描候选文档并判断其 code_paths 是否命中本次变更。
	for rows.Next() {
		// 声明当前行的文档 ID、标题与 code_paths 原始 JSON 字节。
		var id uuid.UUID
		var title string
		var rawPaths []byte
		// 扫描失败时跳过当前行继续处理后续文档。
		if rows.Scan(&id, &title, &rawPaths) != nil {
			continue
		}
		// 解析 code_paths JSON 字符串数组；解析失败或为空数组则跳过。
		var patterns []string
		if json.Unmarshal(rawPaths, &patterns) != nil || len(patterns) == 0 {
			continue
		}
		// 命中变更文件路径时加入待更新列表。
		if MatchCodePaths(changedFiles, patterns) {
			hits = append(hits, hit{id: id, title: title})
		}
	}
	// 预分配与命中数量等容的标题切片。
	titles := make([]string, 0, len(hits))
	// 遍历命中文档，将其自身及分块的下次复核时间设为当前时间前 1 秒以触发过期提醒。
	for _, h := range hits {
		// 更新 documents 表的 next_review_at，忽略单条更新错误。
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET next_review_at = now() - interval '1 second' WHERE id = $1`, h.id)
		// 同步更新关联 document_chunks 表的 doc_next_review_at，保持检索冗余字段一致。
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE document_chunks SET doc_next_review_at = now() - interval '1 second' WHERE document_id = $1`, h.id)
		// 收集已标记过期文档的标题用于响应展示。
		titles = append(titles, h.title)
	}
	// 返回本次被标记为过期的文档标题列表。
	return titles
}

// PushInput 描述将文档双向回写至 Git 仓库（直接提交或创建 PR/MR）的参数。
type PushInput struct {
	// RepoID 表示目标 git_sync_repos 配置的 UUID。
	RepoID uuid.UUID `json:"repo_id"`
	// FilePath 表示写入仓库的目标相对文件路径；为空或非法时按文档 slug 自动生成。
	FilePath string `json:"file_path"`
	// CommitMessage 表示 Git 提交说明；为空时使用默认说明。
	CommitMessage string `json:"commit_message"`
	// TargetBranch 表示目标提交分支；为空时直接写入默认分支，若 CreatePR 为 true 则新建临时分支。
	TargetBranch string `json:"target_branch"`
	// CreatePR 表示是否基于目标分支向默认分支创建 PR（GitHub）或 MR（GitLab）。
	CreatePR bool `json:"create_pr"`
}

// PushResult 描述回写结果。
type PushResult struct {
	// Provider 表示目标托管平台标识（github 或 gitlab）。
	Provider string `json:"provider"`
	// Branch 表示实际提交写入的分支名称。
	Branch string `json:"branch"`
	// FilePath 表示实际写入仓库的相对文件路径。
	FilePath string `json:"file_path"`
	// PRURL 表示新建 PR/MR 的访问地址；未创建 PR/MR 时为空并省略 JSON 字段。
	PRURL string `json:"pr_url,omitempty"`
}

// parseOwnerRepo 从 Git 仓库 URL 中拆解出协议主机地址与 owner/repo 路径。
func parseOwnerRepo(repoURL string) (apiBase, ownerRepo string, err error) {
	// 去除首尾空白后解析 URL。
	u, err := url.Parse(strings.TrimSpace(repoURL))
	// 校验 URL 可解析且包含主机名。
	if err != nil || u.Host == "" {
		return "", "", errors.New("invalid repo url")
	}
	// 去除首尾斜杠并剥离可选的 ".git" 后缀。
	cleanPath := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	// 要求路径非空且至少包含一段 "/"（即包含 owner 与 repo）。
	if cleanPath == "" || !strings.Contains(cleanPath, "/") {
		return "", "", errors.New("invalid repo path")
	}
	// 返回 scheme://host 与规范化的仓库路径。
	return u.Scheme + "://" + u.Host, cleanPath, nil
}

// PushDocument 通过 GitHub / GitLab API 回写单篇文档并可选创建 PR/MR。
func (s *Service) PushDocument(ctx context.Context, actor space.Actor, docID uuid.UUID, in PushInput) (PushResult, error) {
	// 声明文档所属空间、标题、slug 与 Markdown 正文接收变量。
	var (
		docSpaceID uuid.UUID
		docTitle   string
		docSlug    string
		docMD      string
	)
	// 查询未删除的目标文档基础信息；不存在或查询失败时统一返回 ErrNotFound。
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, title, slug, content_md FROM documents WHERE id = $1 AND deleted_at IS NULL
	`, docID).Scan(&docSpaceID, &docTitle, &docSlug, &docMD); err != nil {
		return PushResult{}, ErrNotFound
	}
	// 校验当前操作者对文档所属空间的访问权限；无权访问时返回 ErrNotFound 避免信息泄露。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, docSpaceID)
	if err != nil {
		return PushResult{}, ErrNotFound
	}
	// 要求操作者对该空间具备写入权限，否则返回 ErrForbidden。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return PushResult{}, ErrForbidden
	}

	// 声明 Git 同步配置接收变量。
	var (
		repoSpaceID uuid.UUID
		provider    string
		repoURL     string
		baseBranch  string
		subpath     string
		encToken    []byte
	)
	// 查询指定仓库配置，并确保其与目标文档属于同一空间以防跨空间借用令牌。
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, provider, repo_url, branch, docs_subpath, auth_token_encrypted
		FROM git_sync_repos WHERE id = $1
	`, in.RepoID).Scan(&repoSpaceID, &provider, &repoURL, &baseBranch, &subpath, &encToken); err != nil || repoSpaceID != docSpaceID {
		return PushResult{}, ErrNotFound
	}
	// 双向回写必须配置认证令牌，为空时返回包装后的 ErrInvalid。
	if len(encToken) == 0 {
		return PushResult{}, fmt.Errorf("%w: missing auth token for git push", ErrInvalid)
	}
	// 使用系统加密密钥 AES-GCM 解密 Git 访问令牌。
	tokenBytes, err := crypto.DecryptAESGCM(s.cfg.EncryptionKey, encToken)
	if err != nil {
		return PushResult{}, err
	}
	// 去除令牌明文首尾空白。
	token := strings.TrimSpace(string(tokenBytes))

	// 规范化调用方传入的目标文件路径。
	fp := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(in.FilePath)), "/")
	// 若路径为空、当前目录或包含上级穿越片段，则基于 docs_subpath 与文档 slug 回退生成默认路径。
	if fp == "" || fp == "." || strings.Contains(fp, "..") {
		sub := strings.Trim(strings.TrimSpace(subpath), "/")
		if sub != "" {
			fp = sub + "/" + docSlug + ".md"
		} else {
			fp = docSlug + ".md"
		}
	}
	// 规范化提交说明；为空时生成默认回写提交信息。
	msg := strings.TrimSpace(in.CommitMessage)
	if msg == "" {
		msg = "docs: update " + docTitle + " via SynapWiki"
	}
	// 规范化目标分支；未指定时默认使用仓库配置分支。
	targetBranch := strings.TrimSpace(in.TargetBranch)
	if targetBranch == "" {
		targetBranch = baseBranch
		// 若需创建 PR/MR，则自动派生带时间戳的独立分支避免直接提交主分支。
		if in.CreatePR {
			targetBranch = fmt.Sprintf("synapwiki/%s-%d", docSlug, time.Now().Unix())
		}
	}

	// 解析远端 API 根主机与 owner/repo 路径。
	hostBase, ownerRepo, err := parseOwnerRepo(repoURL)
	if err != nil {
		return PushResult{}, ErrInvalid
	}
	// 创建带 20 秒超时的 HTTP 客户端调用托管平台 API。
	cli := &http.Client{Timeout: 20 * time.Second}
	// 按提供方分派至 GitHub 或 GitLab 回写实现。
	switch provider {
	case "github":
		// 调用 GitHub API 提交文件并按需发起 Pull Request。
		prURL, err := pushGitHub(ctx, cli, hostBase, ownerRepo, token, baseBranch, targetBranch, fp, docTitle, docMD, msg, in.CreatePR)
		if err != nil {
			return PushResult{}, err
		}
		// 返回 GitHub 回写结果。
		return PushResult{Provider: provider, Branch: targetBranch, FilePath: fp, PRURL: prURL}, nil
	case "gitlab":
		// 调用 GitLab API 提交文件并按需发起 Merge Request。
		prURL, err := pushGitLab(ctx, cli, hostBase, ownerRepo, token, baseBranch, targetBranch, fp, docTitle, docMD, msg, in.CreatePR)
		if err != nil {
			return PushResult{}, err
		}
		// 返回 GitLab 回写结果。
		return PushResult{Provider: provider, Branch: targetBranch, FilePath: fp, PRURL: prURL}, nil
	default:
		// 其余托管平台（如 gitea）暂不支持双向回写，返回参数错误。
		return PushResult{}, fmt.Errorf("%w: bidirectional push supports github and gitlab", ErrInvalid)
	}
}

// pushGitHub 调用 GitHub REST API（兼容 GitHub Enterprise /api/v3）提交文件并可选创建 Pull Request。
func pushGitHub(ctx context.Context, cli *http.Client, hostBase, ownerRepo, token, baseBranch, targetBranch, filePath, title, content, msg string, createPR bool) (string, error) {
	// 默认指向公网 GitHub API 根地址。
	apiRoot := "https://api.github.com"
	// 非 github.com 域名视为自建 GitHub Enterprise，拼接 /api/v3 前缀。
	if !strings.Contains(hostBase, "github.com") {
		apiRoot = hostBase + "/api/v3"
	}
	// doJSON 封装带 Bearer 鉴权的 JSON HTTP 请求，返回状态码并按需反序列化成功响应体。
	doJSON := func(method, endpoint string, payload any, out any) (int, error) {
		// 若存在请求载荷，则序列化为 JSON 并构建 reader。
		var body io.Reader
		if payload != nil {
			raw, _ := json.Marshal(payload)
			body = bytes.NewReader(raw)
		}
		// 构造绑定上下文的 HTTP 请求。
		req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
		if err != nil {
			return 0, err
		}
		// 设置 GitHub API 所需的鉴权与媒体类型请求头。
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("Content-Type", "application/json")
		// 发起远端请求。
		resp, err := cli.Do(req)
		if err != nil {
			return 0, err
		}
		// 函数返回前关闭响应体避免连接泄漏。
		defer resp.Body.Close()
		// 限制单次响应体读取上限为 2 MiB 防止异常大响应耗尽内存。
		rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		// 仅在调用方需要解析且 HTTP 状态码为 2xx 时反序列化 JSON。
		if out != nil && resp.StatusCode < 300 {
			_ = json.Unmarshal(rawResp, out)
		}
		// 返回 HTTP 状态码。
		return resp.StatusCode, nil
	}

	// 若需发起 PR 且目标分支不同于基准分支，则先从基准分支派生目标分支。
	if createPR && targetBranch != baseBranch {
		// ref 接收基准分支引用对象的 commit SHA。
		var ref struct {
			// Object 包装 Git 引用目标对象。
			Object struct {
				// SHA 表示引用指向的提交哈希。
				SHA string `json:"sha"`
			} `json:"object"`
		}
		// 读取基准分支当前指向的 SHA。
		st, err := doJSON(http.MethodGet, fmt.Sprintf("%s/repos/%s/git/ref/heads/%s", apiRoot, ownerRepo, url.PathEscape(baseBranch)), nil, &ref)
		if err != nil || st >= 300 || ref.Object.SHA == "" {
			return "", fmt.Errorf("github read base branch failed (%d)", st)
		}
		// 基于基准 SHA 创建目标分支引用；422 表示分支已存在，视为幂等可继续。
		st, err = doJSON(http.MethodPost, fmt.Sprintf("%s/repos/%s/git/refs", apiRoot, ownerRepo), map[string]string{
			"ref": "refs/heads/" + targetBranch,
			"sha": ref.Object.SHA,
		}, nil)
		if err != nil || (st >= 300 && st != 422) {
			return "", fmt.Errorf("github create branch failed (%d)", st)
		}
	}

	// existing 接收目标分支上既有文件的 blob SHA（更新已有文件时 GitHub 要求携带）。
	var existing struct {
		// SHA 表示已存在文件的 Git blob 哈希。
		SHA string `json:"sha"`
	}
	// 探测目标分支中是否已存在该文件，忽略探测错误（新文件会返回 404）。
	_, _ = doJSON(http.MethodGet, fmt.Sprintf("%s/repos/%s/contents/%s?ref=%s", apiRoot, ownerRepo, filePath, url.QueryEscape(targetBranch)), nil, &existing)
	// 构造 GitHub Contents API PUT 请求体，文件内容需经 Base64 编码。
	putBody := map[string]any{
		"message": msg,
		"content": base64.StdEncoding.EncodeToString([]byte(content)),
		"branch":  targetBranch,
	}
	// 文件已存在时附带原 SHA 执行覆盖更新。
	if existing.SHA != "" {
		putBody["sha"] = existing.SHA
	}
	// 提交文件创建或更新至目标分支。
	st, err := doJSON(http.MethodPut, fmt.Sprintf("%s/repos/%s/contents/%s", apiRoot, ownerRepo, filePath), putBody, nil)
	if err != nil || st >= 300 {
		return "", fmt.Errorf("github commit file failed (%d)", st)
	}
	// 不需要创建 PR 或目标分支即基准分支时直接返回空 PR URL。
	if !createPR || targetBranch == baseBranch {
		return "", nil
	}
	// pr 接收新建 Pull Request 的页面链接。
	var pr struct {
		// HTMLURL 表示 PR 的 Web 访问地址。
		HTMLURL string `json:"html_url"`
	}
	// 调用 GitHub Pulls API 创建 Pull Request。
	st, err = doJSON(http.MethodPost, fmt.Sprintf("%s/repos/%s/pulls", apiRoot, ownerRepo), map[string]string{
		"title": msg,
		"head":  targetBranch,
		"base":  baseBranch,
		"body":  "Synced from SynapWiki document: " + title,
	}, &pr)
	// 校验 PR 创建请求成功。
	if err != nil || st >= 300 {
		return "", fmt.Errorf("github create pr failed (%d)", st)
	}
	// 返回新建 PR 的网页地址。
	return pr.HTMLURL, nil
}

// pushGitLab 调用 GitLab v4 REST API 提交文件并可选创建 Merge Request。
func pushGitLab(ctx context.Context, cli *http.Client, hostBase, ownerRepo, token, baseBranch, targetBranch, filePath, title, content, msg string, createPR bool) (string, error) {
	// 对项目路径与文件路径做 URL 路径转义，满足 GitLab API 参数要求。
	projEnc := url.PathEscape(ownerRepo)
	fileEnc := url.PathEscape(filePath)
	// doJSON 封装带 PRIVATE-TOKEN 鉴权的 JSON HTTP 请求，返回状态码并按需解析成功响应。
	doJSON := func(method, endpoint string, payload any, out any) (int, error) {
		// 若存在请求体载荷，则序列化为 JSON 并构建 reader。
		var body io.Reader
		if payload != nil {
			raw, _ := json.Marshal(payload)
			body = bytes.NewReader(raw)
		}
		// 构造绑定上下文的 HTTP 请求。
		req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
		if err != nil {
			return 0, err
		}
		// 设置 GitLab API 私有令牌与 JSON 内容类型头。
		req.Header.Set("PRIVATE-TOKEN", token)
		req.Header.Set("Content-Type", "application/json")
		// 发起远端请求。
		resp, err := cli.Do(req)
		if err != nil {
			return 0, err
		}
		// 函数返回前关闭响应体释放连接。
		defer resp.Body.Close()
		// 限制单次响应体读取上限为 2 MiB。
		rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		// 仅在需要输出且 HTTP 状态码为 2xx 时反序列化 JSON。
		if out != nil && resp.StatusCode < 300 {
			_ = json.Unmarshal(rawResp, out)
		}
		// 返回 HTTP 状态码。
		return resp.StatusCode, nil
	}

	// 若需发起 MR 且目标分支不同于基准分支，则先从基准分支创建目标分支；400（分支已存在）视为可继续。
	if createPR && targetBranch != baseBranch {
		st, err := doJSON(http.MethodPost, fmt.Sprintf("%s/api/v4/projects/%s/repository/branches?branch=%s&ref=%s", hostBase, projEnc, url.QueryEscape(targetBranch), url.QueryEscape(baseBranch)), nil, nil)
		if err != nil || (st >= 300 && st != 400) {
			return "", fmt.Errorf("gitlab create branch failed (%d)", st)
		}
	}
	// 探测目标分支中是否已存在目标文件，以决定使用 POST 新建还是 PUT 更新。
	getSt, _ := doJSON(http.MethodGet, fmt.Sprintf("%s/api/v4/projects/%s/repository/files/%s?ref=%s", hostBase, projEnc, fileEnc, url.QueryEscape(targetBranch)), nil, nil)
	method := http.MethodPost
	// 文件已存在（200 OK）时切换为 PUT 执行覆盖更新。
	if getSt == http.StatusOK {
		method = http.MethodPut
	}
	// 调用 GitLab Repository Files API 提交文件内容。
	st, err := doJSON(method, fmt.Sprintf("%s/api/v4/projects/%s/repository/files/%s", hostBase, projEnc, fileEnc), map[string]string{
		"branch":         targetBranch,
		"content":        content,
		"commit_message": msg,
	}, nil)
	// 校验文件提交成功。
	if err != nil || st >= 300 {
		return "", fmt.Errorf("gitlab commit file failed (%d)", st)
	}
	// 不需要创建 MR 或目标分支与基准分支一致时直接返回空地址。
	if !createPR || targetBranch == baseBranch {
		return "", nil
	}
	// mr 接收新建 Merge Request 的 Web 访问地址。
	var mr struct {
		// WebURL 表示 MR 页面 URL。
		WebURL string `json:"web_url"`
	}
	// 调用 GitLab Merge Requests API 创建 MR。
	st, err = doJSON(http.MethodPost, fmt.Sprintf("%s/api/v4/projects/%s/merge_requests", hostBase, projEnc), map[string]string{
		"source_branch": targetBranch,
		"target_branch": baseBranch,
		"title":         msg,
		"description":   "Synced from SynapWiki document: " + title,
	}, &mr)
	// 校验 MR 创建成功。
	if err != nil || st >= 300 {
		return "", fmt.Errorf("gitlab create mr failed (%d)", st)
	}
	// 返回新建 MR 的网页地址。
	return mr.WebURL, nil
}

// PushDocument 处理文档一键回写 Git 仓库 / 发起 PR/MR。
func (h *Handler) PushDocument(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	docID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 从请求体反序列化回写参数。
	var in PushInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用领域服务执行文档回写。
	res, err := h.svc.PushDocument(r.Context(), actorFrom(r), docID, in)
	// 按错误类型映射为对应的 HTTP 状态码与业务错误码。
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "文档或 Git 同步配置不存在")
			return
		}
		if errors.Is(err, ErrForbidden) {
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权回写该空间文档")
			return
		}
		if errors.Is(err, ErrInvalid) {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
			return
		}
		// 其余远端或解密错误记录服务端日志并返回 502。
		slog.Error("git push document error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadGateway, "GIT_PUSH_FAILED", "Git 回写失败，请检查令牌权限与分支")
		return
	}
	// 记录文档回写成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "gitsync.push_doc",
		ResourceType: "document",
		ResourceID:   docID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "回写文档到 Git 仓库",
		Details:      map[string]any{"branch": res.Branch, "file_path": res.FilePath, "pr_url": res.PRURL},
	})
	// 返回 200 OK 及回写结果。
	httpx.Data(w, http.StatusOK, res)
}
