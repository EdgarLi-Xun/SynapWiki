// Package gitsync 提供 Git 仓库自动同步配置管理、Webhook 验签拉取与文档双向回写能力。
package gitsync

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/importer"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 包级哨兵错误，用于向调用层区分资源不存在、无权限与配置非法三类业务失败。
var (
	// ErrNotFound 表示目标 Git 同步配置、空间或文档不存在（或调用方无可见权限）。
	ErrNotFound = errors.New("repo not found")
	// ErrForbidden 表示调用方缺少所需管理/写权限，或 Webhook 签名校验未通过。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 表示同步配置参数、托管平台类型或仓库地址不符合要求。
	ErrInvalid = errors.New("invalid repo config")
)

// RepoView 对外展示 Git 同步配置（绝不回显 Token 或 Webhook Secret）。
type RepoView struct {
	// ID 表示同步配置记录的 UUID 主键。
	ID uuid.UUID `json:"id"`
	// SpaceID 表示所属知识空间的 UUID。
	SpaceID uuid.UUID `json:"space_id"`
	// Provider 表示 Git 托管平台类型（github、gitlab 或 gitea）。
	Provider string `json:"provider"`
	// RepoURL 表示远端 Git 仓库的 HTTP/HTTPS 地址。
	RepoURL string `json:"repo_url"`
	// Branch 表示同步的目标分支名称。
	Branch string `json:"branch"`
	// DocsSubpath 表示仓库内文档所在子路径（如 "/" 或 "docs"）。
	DocsSubpath string `json:"docs_subpath"`
	// SyncMode 表示同步模式字段（由数据库默认值或配置决定）。
	SyncMode string `json:"sync_mode"`
	// SyncStatus 表示最近一次同步状态（如 running、ok、failed）。
	SyncStatus string `json:"sync_status"`
	// LastSyncedAt 表示最近一次成功同步时间；从未成功同步时为 nil。
	LastSyncedAt *time.Time `json:"last_synced_at"`
}

// CreateResult 创建时仅此一次返回 webhook_secret。
type CreateResult struct {
	// RepoView 内嵌新创建的同步配置脱敏视图。
	RepoView
	// WebhookSecret 表示本次生成的一次性明文 Webhook 密钥，服务端仅存储其哈希与密文。
	WebhookSecret string `json:"webhook_secret"`
	// WebhookURL 表示供 Git 平台回调的相对 Webhook 接口路径。
	WebhookURL string `json:"webhook_url"`
}

// VerifyGitHubSignature 校验 GitHub X-Hub-Signature-256 HMAC-SHA256 签名。
func VerifyGitHubSignature(secret string, payload []byte, sigHeader string) bool {
	// 密钥为空或签名头未携带 "sha256=" 前缀时直接判定失败。
	if secret == "" || !strings.HasPrefix(sigHeader, "sha256=") {
		return false
	}
	// 使用 Webhook 密钥初始化 HMAC-SHA256 计算器。
	mac := hmac.New(sha256.New, []byte(secret))
	// 写入原始请求体载荷计算消息认证码。
	mac.Write(payload)
	// 按 GitHub 约定拼接 "sha256=" 前缀与小写十六进制摘要。
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	// 使用常量时间 hmac.Equal 比较预期签名与去空白后的请求头，抵御时序攻击。
	return hmac.Equal([]byte(want), []byte(strings.TrimSpace(sigHeader)))
}

// VerifyWebhookTokenHash 常量时间校验 X-Gitlab-Token / X-Webhook-Secret 的 SHA-256 哈希。
func VerifyWebhookTokenHash(storedHash, presentedToken string) bool {
	// 数据库哈希为空或请求头令牌去空白后为空时直接拒绝。
	if storedHash == "" || strings.TrimSpace(presentedToken) == "" {
		return false
	}
	// 计算请求携带令牌去空白后的 SHA-256 十六进制哈希。
	got := crypto.SHA256Hex(strings.TrimSpace(presentedToken))
	// 使用常量时间字节比较，相等返回 true。
	return subtle.ConstantTimeCompare([]byte(storedHash), []byte(got)) == 1
}

// Service 管理 git_sync_repos 与 Webhook 触发拉取。
type Service struct {
	// rt 提供底层数据库连接池等运行时资源。
	rt *runtime.Runtime
	// spaces 提供空间访问解析与权限校验服务。
	spaces *space.Service
	// imp 提供 Git 仓库文档导入执行器。
	imp *importer.Service
	// cfg 保存加密密钥及是否允许内网 Git 导入等配置项。
	cfg config.Config
}

// NewService 构造 Git 同步领域服务实例。
func NewService(rt *runtime.Runtime, spaces *space.Service, imp *importer.Service, cfg config.Config) *Service {
	// 注入运行时依赖、空间服务、导入服务与全局配置并返回服务指针。
	return &Service{rt: rt, spaces: spaces, imp: imp, cfg: cfg}
}

// List 查询指定空间下的 Git 同步配置脱敏列表（按 ID 倒序）。
func (s *Service) List(ctx context.Context, actor space.Actor, spaceID uuid.UUID) ([]RepoView, error) {
	// 校验当前操作者能否访问目标空间，不可访问时返回 ErrNotFound。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, ErrNotFound
	}
	// 查询目标空间下所有配置记录，仅选取可对外回显的非敏感列。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, space_id, provider, repo_url, branch, docs_subpath, sync_mode, sync_status, last_synced_at
		FROM git_sync_repos WHERE space_id = $1 ORDER BY id DESC
	`, spaceID)
	if err != nil {
		return nil, err
	}
	// 函数退出前关闭结果集释放数据库连接。
	defer rows.Close()
	// 初始化空切片确保无记录时 JSON 序列化为 [] 而非 null。
	out := []RepoView{}
	// 逐行扫描并追加至结果切片。
	for rows.Next() {
		var r RepoView
		if err := rows.Scan(&r.ID, &r.SpaceID, &r.Provider, &r.RepoURL, &r.Branch, &r.DocsSubpath, &r.SyncMode, &r.SyncStatus, &r.LastSyncedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	// 返回列表以及迭代过程中可能发生的游标错误。
	return out, rows.Err()
}

// Create 在指定空间下新增 Git 同步配置，并仅本次返回明文 Webhook 密钥。
func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, provider, repoURL, branch, subpath, authToken string) (CreateResult, error) {
	// 校验当前操作者能否访问目标空间。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return CreateResult{}, ErrNotFound
	}
	// 仅空间管理者可新增自动同步配置。
	if !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return CreateResult{}, ErrForbidden
	}
	// 规范化提供方名称为小写并校验白名单。
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != "github" && provider != "gitlab" && provider != "gitea" {
		return CreateResult{}, ErrInvalid
	}
	// 未开启私有 Git 导入时严格校验公网 URL 防 SSRF；开启时仅要求 http/https 协议与非空主机名。
	if !s.cfg.AllowPrivateGitImport {
		if _, err := importer.ValidatePublicURL(ctx, repoURL); err != nil {
			return CreateResult{}, ErrInvalid
		}
	} else {
		u, uErr := url.Parse(strings.TrimSpace(repoURL))
		if uErr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return CreateResult{}, ErrInvalid
		}
	}
	// 分支为空时回退默认值 main。
	if strings.TrimSpace(branch) == "" {
		branch = "main"
	}
	// 文档子路径为空时回退为仓库根目录 "/"。
	if strings.TrimSpace(subpath) == "" {
		subpath = "/"
	}
	// 若提供了认证令牌，则使用 AES-GCM 加密后入库。
	var encToken []byte
	if t := strings.TrimSpace(authToken); t != "" {
		encToken, err = crypto.EncryptAESGCM(s.cfg.EncryptionKey, []byte(t))
		if err != nil {
			return CreateResult{}, err
		}
	}
	// 生成 24 字节随机 Webhook 密钥。
	secret, err := crypto.RandomToken(24)
	if err != nil {
		return CreateResult{}, err
	}
	// 对 Webhook 密钥做 AES-GCM 加密存储，用于后续 GitHub HMAC 验签解密。
	encSecret, err := crypto.EncryptAESGCM(s.cfg.EncryptionKey, []byte(secret))
	if err != nil {
		return CreateResult{}, err
	}
	// 插入新配置记录并同时返回生成的视图字段。
	var rv RepoView
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO git_sync_repos (space_id, provider, repo_url, branch, docs_subpath, auth_token_encrypted, webhook_secret_hash, webhook_secret_encrypted, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, space_id, provider, repo_url, branch, docs_subpath, sync_mode, sync_status, last_synced_at
	`, spaceID, provider, strings.TrimSpace(repoURL), strings.TrimSpace(branch), strings.TrimSpace(subpath), encToken, crypto.SHA256Hex(secret), encSecret, actor.ID).Scan(
		&rv.ID, &rv.SpaceID, &rv.Provider, &rv.RepoURL, &rv.Branch, &rv.DocsSubpath, &rv.SyncMode, &rv.SyncStatus, &rv.LastSyncedAt,
	)
	if err != nil {
		return CreateResult{}, err
	}
	// 返回配置视图、一次性明文密钥与相对 Webhook 回调路径。
	return CreateResult{
		RepoView:      rv,
		WebhookSecret: secret,
		WebhookURL:    "/api/v1/webhooks/git/" + rv.ID.String(),
	}, nil
}

// UpdateInput 更新 Git 同步配置；AuthToken 为 nil 时保留原密文，为空串时清空。
type UpdateInput struct {
	// Branch 为目标同步分支指针；为 nil 或去空白后为空时保持原值。
	Branch *string `json:"branch"`
	// DocsSubpath 为仓库文档子路径指针；为 nil 时保持原值，为空串时归一化为 "/"。
	DocsSubpath *string `json:"docs_subpath"`
	// AuthToken 为认证令牌指针；为 nil 时保留原密文，为空串时清空令牌，非空时重新加密替换。
	AuthToken *string `json:"auth_token"`
}

// Update 按字段局部更新指定 Git 同步配置的分支、文档子路径与访问令牌。
func (s *Service) Update(ctx context.Context, actor space.Actor, repoID uuid.UUID, in UpdateInput) (RepoView, error) {
	// 声明现有配置接收变量。
	var (
		spaceID  uuid.UUID
		branch   string
		subpath  string
		encToken []byte
	)
	// 读取待更新记录的当前值与所属空间。
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, branch, docs_subpath, auth_token_encrypted
		FROM git_sync_repos WHERE id = $1
	`, repoID).Scan(&spaceID, &branch, &subpath, &encToken); err != nil {
		// 记录不存在时映射为 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return RepoView{}, ErrNotFound
		}
		return RepoView{}, err
	}
	// 校验操作者对所属空间的访问权。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return RepoView{}, ErrNotFound
	}
	// 要求具备空间管理权限。
	if !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return RepoView{}, ErrForbidden
	}
	// 仅在传入非空分支名时覆盖原有分支。
	if in.Branch != nil && strings.TrimSpace(*in.Branch) != "" {
		branch = strings.TrimSpace(*in.Branch)
	}
	// 传入子路径指针时更新；空串归一化为根目录 "/"。
	if in.DocsSubpath != nil {
		sub := strings.TrimSpace(*in.DocsSubpath)
		if sub == "" {
			sub = "/"
		}
		subpath = sub
	}
	// 传入令牌指针时按空串清空或非空 AES-GCM 重加密处理。
	if in.AuthToken != nil {
		if t := strings.TrimSpace(*in.AuthToken); t == "" {
			encToken = nil
		} else {
			enc, err := crypto.EncryptAESGCM(s.cfg.EncryptionKey, []byte(t))
			if err != nil {
				return RepoView{}, err
			}
			encToken = enc
		}
	}
	// 回写更新字段并返回最新脱敏视图。
	var rv RepoView
	err = s.rt.Pool().QueryRow(ctx, `
		UPDATE git_sync_repos
		SET branch = $2, docs_subpath = $3, auth_token_encrypted = $4
		WHERE id = $1
		RETURNING id, space_id, provider, repo_url, branch, docs_subpath, sync_mode, sync_status, last_synced_at
	`, repoID, branch, subpath, encToken).Scan(
		&rv.ID, &rv.SpaceID, &rv.Provider, &rv.RepoURL, &rv.Branch, &rv.DocsSubpath, &rv.SyncMode, &rv.SyncStatus, &rv.LastSyncedAt,
	)
	return rv, err
}

// Delete 删除指定的 Git 同步配置（需要所属空间管理权限）。
func (s *Service) Delete(ctx context.Context, actor space.Actor, repoID uuid.UUID) error {
	// 查询配置所属空间 ID；记录不存在或查询失败时返回 ErrNotFound。
	var spaceID uuid.UUID
	if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM git_sync_repos WHERE id = $1`, repoID).Scan(&spaceID); err != nil {
		return ErrNotFound
	}
	// 校验操作者对所属空间的访问权。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return ErrNotFound
	}
	// 仅空间管理者允许删除同步配置。
	if !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return ErrForbidden
	}
	// 从数据库删除指定配置记录。
	_, err = s.rt.Pool().Exec(ctx, `DELETE FROM git_sync_repos WHERE id = $1`, repoID)
	return err
}

// VerifyWebhookRequest 优先使用 GitHub X-Hub-Signature-256 HMAC-SHA256 验签，并兼容 X-Gitlab-Token / X-Webhook-Secret。
func VerifyWebhookRequest(storedHash, plainSecret string, payload []byte, githubSig, tokenHeader string) bool {
	// 请求携带 GitHub 签名头时强制走 HMAC-SHA256 验签，不再回退令牌哈希比较。
	if strings.TrimSpace(githubSig) != "" {
		return plainSecret != "" && VerifyGitHubSignature(plainSecret, payload, githubSig)
	}
	// 否则回退校验 GitLab / 通用 Webhook 令牌的 SHA-256 哈希。
	if storedHash != "" && VerifyWebhookTokenHash(storedHash, tokenHeader) {
		return true
	}
	// 两种校验方式均未通过时返回 false。
	return false
}

// TriggerManual 由具备空间管理权限的用户手动立即触发拉取同步。
func (s *Service) TriggerManual(ctx context.Context, actor space.Actor, repoID uuid.UUID) (int, error) {
	// 声明拉取同步所需的仓库配置接收变量。
	var (
		spaceID  uuid.UUID
		repoURL  string
		branch   string
		subpath  string
		encToken []byte
	)
	// 从数据库读取指定同步配置。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, repo_url, branch, docs_subpath, auth_token_encrypted
		FROM git_sync_repos WHERE id = $1
	`, repoID).Scan(&spaceID, &repoURL, &branch, &subpath, &encToken)
	// 配置不存在时映射为 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	// 其余数据库错误原样上抛。
	if err != nil {
		return 0, err
	}
	// 校验操作者对所属空间的访问权。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return 0, ErrNotFound
	}
	// 仅空间管理者可手动触发同步。
	if !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return 0, ErrForbidden
	}
	// 调用内部同步执行器完成导入并返回同步文档数。
	return s.runSync(ctx, repoID, spaceID, actor, repoURL, branch, subpath, encToken)
}

// TriggerWebhook 校验 Webhook 签名或令牌，标记受代码变更影响的过期文档并触发拉取同步。
func (s *Service) TriggerWebhook(ctx context.Context, repoID uuid.UUID, payload []byte, githubSig, presentedToken string) (int, []string, error) {
	// 声明同步配置与验签凭据接收变量。
	var (
		spaceID    uuid.UUID
		repoURL    string
		branch     string
		subpath    string
		encToken   []byte
		secretHash *string
		encSecret  []byte
		createdBy  uuid.UUID
	)
	// 查询同步配置、Webhook 哈希/密文与配置创建者 ID。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, repo_url, branch, docs_subpath, auth_token_encrypted, webhook_secret_hash, webhook_secret_encrypted, created_by
		FROM git_sync_repos WHERE id = $1
	`, repoID).Scan(&spaceID, &repoURL, &branch, &subpath, &encToken, &secretHash, &encSecret, &createdBy)
	// 配置不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, ErrNotFound
	}
	// 其余数据库错误原样返回。
	if err != nil {
		return 0, nil, err
	}
	// 安全提取可空的 Webhook 密钥哈希。
	storedHash := ""
	if secretHash != nil {
		storedHash = *secretHash
	}
	// 若存在加密存储的 Webhook 明文密钥，则解密用于 GitHub HMAC 验签；解密失败时保持空串。
	plainSecret := ""
	if len(encSecret) > 0 {
		if b, dErr := crypto.DecryptAESGCM(s.cfg.EncryptionKey, encSecret); dErr == nil {
			plainSecret = string(b)
		}
	}
	// 校验请求签名或令牌，未通过时返回 ErrForbidden。
	if !VerifyWebhookRequest(storedHash, plainSecret, payload, githubSig, presentedToken) {
		return 0, nil, ErrForbidden
	}
	// 使用创建者在 users 表中的真实全局角色与空间权限执行同步，禁止硬编码提权。
	var creatorRole string
	if err := s.rt.Pool().QueryRow(ctx, `SELECT global_role FROM users WHERE id = $1`, createdBy).Scan(&creatorRole); err != nil {
		return 0, nil, ErrForbidden
	}
	// 以创建者真实身份构造 space.Actor 并复核空间访问与写入权限。
	actor := space.Actor{ID: createdBy, GlobalRole: creatorRole}
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return 0, nil, ErrForbidden
	}
	// 若创建者已失去写权限，则拒绝执行自动同步。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return 0, nil, ErrForbidden
	}
	// 解析 Push 载荷中的变更文件并将匹配的文档标为待复核过期。
	changed := ExtractChangedFilesFromPush(payload)
	staleDocs := s.MarkStaleByCodeChanges(ctx, spaceID, changed)
	// 执行 Git 仓库文档拉取同步并返回导入数量与过期文档标题列表。
	count, runErr := s.runSync(ctx, repoID, spaceID, actor, repoURL, branch, subpath, encToken)
	return count, staleDocs, runErr
}

// runSync 解密访问令牌、维护 sync_status 状态机并调用导入服务拉取仓库文档。
func (s *Service) runSync(ctx context.Context, repoID, spaceID uuid.UUID, actor space.Actor, repoURL, branch, subpath string, encToken []byte) (int, error) {
	// 若存在加密的仓库访问令牌则尝试 AES-GCM 解密；失败时回退空串（支持公开仓库）。
	plainToken := ""
	if len(encToken) > 0 {
		if b, dErr := crypto.DecryptAESGCM(s.cfg.EncryptionKey, encToken); dErr == nil {
			plainToken = string(b)
		}
	}
	// 将同步状态先置为 running，忽略状态写入错误。
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE git_sync_repos SET sync_status = 'running' WHERE id = $1`, repoID)
	// 调用导入服务拉取并写入目标空间文档。
	docs, err := s.imp.ImportGit(ctx, actor, spaceID, importer.GitImportInput{
		RepoURL:     repoURL,
		Branch:      branch,
		DocsSubpath: subpath,
		AuthToken:   plainToken,
	})
	// 导入失败时将状态更新为 failed 并返回错误。
	if err != nil {
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE git_sync_repos SET sync_status = 'failed' WHERE id = $1`, repoID)
		return 0, err
	}
	// 导入成功时将状态更新为 ok 并刷新 last_synced_at 时间戳。
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE git_sync_repos SET sync_status = 'ok', last_synced_at = now() WHERE id = $1`, repoID)
	// 返回本次同步导入的文档总数。
	return len(docs), nil
}

// Handler 暴露 Git 同步配置与 Webhook 入口。
type Handler struct {
	// svc 为 Git 同步领域服务。
	svc *Service
	// audit 为可选的审计日志记录服务。
	audit *audit.Service
}

// NewHandler 构造 Git 同步 HTTP 处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 保存注入的审计服务实例。
	h.audit = svc
}

// actorFrom 从请求上下文的登录态中提取 space.Actor。
func actorFrom(r *http.Request) space.Actor {
	// 读取鉴权中间件写入的用户信息（忽略未找到时的零值）。
	user, _ := middleware.UserFrom(r.Context())
	// 映射用户 ID 与全局角色返回。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// List 处理查询空间 Git 同步配置列表的 HTTP 请求。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用服务查询空间下的同步配置列表。
	items, err := h.svc.List(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "空间不存在")
		return
	}
	// 返回 200 OK 及配置列表。
	httpx.Data(w, http.StatusOK, items)
}

// Create 处理新增空间 Git 同步配置的 HTTP 请求。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 定义创建同步配置的请求体结构。
	var in struct {
		// Provider 表示托管平台类型（github、gitlab 或 gitea）。
		Provider string `json:"provider"`
		// RepoURL 表示远端仓库地址。
		RepoURL string `json:"repo_url"`
		// Branch 表示同步分支名称。
		Branch string `json:"branch"`
		// DocsSubpath 表示仓库内文档目录子路径。
		DocsSubpath string `json:"docs_subpath"`
		// AuthToken 表示可选的私有仓库访问令牌明文。
		AuthToken string `json:"auth_token"`
	}
	// 反序列化 JSON 请求体。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务创建配置并生成一次性 Webhook 密钥。
	res, err := h.svc.Create(r.Context(), actorFrom(r), spaceID, in.Provider, in.RepoURL, in.Branch, in.DocsSubpath, in.AuthToken)
	// 按业务错误类型返回对应 HTTP 状态码。
	if err != nil {
		if errors.Is(err, ErrInvalid) {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "仓库地址或提供方无效（仅允许公网 URL）")
			return
		}
		if errors.Is(err, ErrForbidden) {
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "需要空间管理权限")
			return
		}
		// 其余错误记录服务端日志并返回 500。
		slog.Error("create git sync repo", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "保存配置失败")
		return
	}
	// 记录新增 Git 自动同步配置的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "gitsync.create",
		ResourceType: "git_sync_repo",
		ResourceID:   res.ID.String(),
		ResourceName: res.RepoURL,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "新增 Git 自动同步配置",
		Details: map[string]any{
			"space_id": spaceID.String(),
			"provider": res.Provider,
			"branch":   res.Branch,
		},
	})
	// 返回 201 Created 及包含一次性 webhook_secret 的创建结果。
	httpx.Data(w, http.StatusCreated, res)
}

// Update 处理更新指定 Git 同步配置的 HTTP 请求。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析同步配置 UUID。
	repoID, err := uuid.Parse(chi.URLParam(r, "repoId"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "配置标识无效")
		return
	}
	// 从请求体反序列化局部更新参数。
	var in UpdateInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务执行配置更新。
	rv, err := h.svc.Update(r.Context(), actorFrom(r), repoID, in)
	// 按业务错误类型映射 HTTP 响应。
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "同步配置不存在")
			return
		}
		if errors.Is(err, ErrForbidden) {
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "需要空间管理权限")
			return
		}
		// 其余错误记录服务端日志并返回 500。
		slog.Error("update git sync repo", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "更新配置失败")
		return
	}
	// 记录更新 Git 自动同步配置的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "gitsync.update",
		ResourceType: "git_sync_repo",
		ResourceID:   rv.ID.String(),
		ResourceName: rv.RepoURL,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新 Git 自动同步配置",
		Details:      map[string]any{"branch": rv.Branch, "docs_subpath": rv.DocsSubpath},
	})
	// 返回 200 OK 及更新后的脱敏视图。
	httpx.Data(w, http.StatusOK, rv)
}

// SyncNow 处理手动立即触发 Git 仓库拉取同步的 HTTP 请求。
func (h *Handler) SyncNow(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析同步配置 UUID。
	repoID, err := uuid.Parse(chi.URLParam(r, "repoId"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "配置标识无效")
		return
	}
	// 调用服务触发手动拉取同步。
	count, err := h.svc.TriggerManual(r.Context(), actorFrom(r), repoID)
	// 按错误类型映射 HTTP 状态码。
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "同步配置不存在")
			return
		}
		if errors.Is(err, ErrForbidden) {
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "需要空间管理权限")
			return
		}
		// 同步执行失败记录日志并返回 502 Bad Gateway。
		slog.Error("manual git sync error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadGateway, "SYNC_FAILED", "仓库拉取同步失败")
		return
	}
	// 记录手动触发同步成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "gitsync.sync_manual",
		ResourceType: "git_sync_repo",
		ResourceID:   repoID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "手动触发 Git 仓库同步",
		Details:      map[string]any{"synced_count": count},
	})
	// 返回本次同步导入的文档数量。
	httpx.Data(w, http.StatusOK, map[string]any{"synced_count": count})
}

// Delete 处理删除 Git 同步配置的 HTTP 请求。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析同步配置 UUID。
	repoID, err := uuid.Parse(chi.URLParam(r, "repoId"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "配置标识无效")
		return
	}
	// 调用服务删除配置；失败时统一返回 403。
	if err := h.svc.Delete(r.Context(), actorFrom(r), repoID); err != nil {
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "删除失败或无权限")
		return
	}
	// 记录删除 Git 自动同步配置的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "gitsync.delete",
		ResourceType: "git_sync_repo",
		ResourceID:   repoID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除 Git 自动同步配置",
	})
	// 返回删除成功标志。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Webhook 处理 Git 托管平台推送回调，验签后自动标记过期文档并触发同步。
func (h *Handler) Webhook(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析同步配置 UUID。
	repoID, err := uuid.Parse(chi.URLParam(r, "repoId"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "配置标识无效")
		return
	}
	// 限制请求体最大读取 2 MiB 防止超大载荷耗尽内存。
	payload, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_BODY", "无法读取请求体")
		return
	}
	// 读取 GitHub HMAC 签名头与 GitLab/通用令牌头。
	githubSig := r.Header.Get("X-Hub-Signature-256")
	token := r.Header.Get("X-Gitlab-Token")
	// 未携带 X-Gitlab-Token 时回退读取通用 X-Webhook-Secret 头。
	if token == "" {
		token = r.Header.Get("X-Webhook-Secret")
	}
	// 调用服务执行验签、过期标记与仓库拉取同步。
	count, staleDocs, err := h.svc.TriggerWebhook(r.Context(), repoID, payload, githubSig, token)
	// 按业务错误映射对应的 HTTP 状态码。
	if err != nil {
		if errors.Is(err, ErrForbidden) {
			httpx.Error(w, r, http.StatusUnauthorized, "INVALID_WEBHOOK_TOKEN", "Webhook 签名校验失败")
			return
		}
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "同步配置不存在")
			return
		}
		// 其余同步错误记录服务端日志并返回 502 Bad Gateway。
		slog.Error("git webhook sync error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadGateway, "SYNC_FAILED", "仓库拉取同步失败")
		return
	}
	// 返回本次同步文档数量与被自动标为过期的文档标题列表。
	httpx.Data(w, http.StatusOK, map[string]any{"synced_count": count, "stale_docs": staleDocs})
}
