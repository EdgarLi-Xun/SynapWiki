package gitsync

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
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

var (
	ErrNotFound  = errors.New("repo not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid repo config")
)

// RepoView 对外展示 Git 同步配置（绝不回显 Token 或 Webhook Secret）。
type RepoView struct {
	ID           uuid.UUID  `json:"id"`
	SpaceID      uuid.UUID  `json:"space_id"`
	Provider     string     `json:"provider"`
	RepoURL      string     `json:"repo_url"`
	Branch       string     `json:"branch"`
	DocsSubpath  string     `json:"docs_subpath"`
	SyncMode     string     `json:"sync_mode"`
	SyncStatus   string     `json:"sync_status"`
	LastSyncedAt *time.Time `json:"last_synced_at"`
}

// CreateResult 创建时仅此一次返回 webhook_secret。
type CreateResult struct {
	RepoView
	WebhookSecret string `json:"webhook_secret"`
	WebhookURL    string `json:"webhook_url"`
}

// VerifyGitHubSignature 校验 GitHub X-Hub-Signature-256 HMAC-SHA256 签名。
func VerifyGitHubSignature(secret string, payload []byte, sigHeader string) bool {
	if secret == "" || !strings.HasPrefix(sigHeader, "sha256=") {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(strings.TrimSpace(sigHeader)))
}

// VerifyWebhookTokenHash 常量时间校验 X-Gitlab-Token / X-Webhook-Secret 的 SHA-256 哈希。
func VerifyWebhookTokenHash(storedHash, presentedToken string) bool {
	if storedHash == "" || strings.TrimSpace(presentedToken) == "" {
		return false
	}
	got := crypto.SHA256Hex(strings.TrimSpace(presentedToken))
	return subtle.ConstantTimeCompare([]byte(storedHash), []byte(got)) == 1
}

// Service 管理 git_sync_repos 与 Webhook 触发拉取。
type Service struct {
	rt     *runtime.Runtime
	spaces *space.Service
	imp    *importer.Service
	cfg    config.Config
}

func NewService(rt *runtime.Runtime, spaces *space.Service, imp *importer.Service, cfg config.Config) *Service {
	return &Service{rt: rt, spaces: spaces, imp: imp, cfg: cfg}
}

func (s *Service) List(ctx context.Context, actor space.Actor, spaceID uuid.UUID) ([]RepoView, error) {
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, ErrNotFound
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, space_id, provider, repo_url, branch, docs_subpath, sync_mode, sync_status, last_synced_at
		FROM git_sync_repos WHERE space_id = $1 ORDER BY id DESC
	`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RepoView{}
	for rows.Next() {
		var r RepoView
		if err := rows.Scan(&r.ID, &r.SpaceID, &r.Provider, &r.RepoURL, &r.Branch, &r.DocsSubpath, &r.SyncMode, &r.SyncStatus, &r.LastSyncedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, provider, repoURL, branch, subpath, authToken string) (CreateResult, error) {
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return CreateResult{}, ErrNotFound
	}
	if !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return CreateResult{}, ErrForbidden
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != "github" && provider != "gitlab" && provider != "gitea" {
		return CreateResult{}, ErrInvalid
	}
	if _, err := importer.ValidatePublicURL(ctx, repoURL); err != nil {
		return CreateResult{}, ErrInvalid
	}
	if strings.TrimSpace(branch) == "" {
		branch = "main"
	}
	if strings.TrimSpace(subpath) == "" {
		subpath = "/"
	}
	var encToken []byte
	if t := strings.TrimSpace(authToken); t != "" {
		encToken, err = crypto.EncryptAESGCM(s.cfg.EncryptionKey, []byte(t))
		if err != nil {
			return CreateResult{}, err
		}
	}
	secret, err := crypto.RandomToken(24)
	if err != nil {
		return CreateResult{}, err
	}
	var rv RepoView
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO git_sync_repos (space_id, provider, repo_url, branch, docs_subpath, auth_token_encrypted, webhook_secret_hash, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, space_id, provider, repo_url, branch, docs_subpath, sync_mode, sync_status, last_synced_at
	`, spaceID, provider, strings.TrimSpace(repoURL), strings.TrimSpace(branch), strings.TrimSpace(subpath), encToken, crypto.SHA256Hex(secret), actor.ID).Scan(
		&rv.ID, &rv.SpaceID, &rv.Provider, &rv.RepoURL, &rv.Branch, &rv.DocsSubpath, &rv.SyncMode, &rv.SyncStatus, &rv.LastSyncedAt,
	)
	if err != nil {
		return CreateResult{}, err
	}
	return CreateResult{
		RepoView:      rv,
		WebhookSecret: secret,
		WebhookURL:    "/api/v1/webhooks/git/" + rv.ID.String(),
	}, nil
}

func (s *Service) Delete(ctx context.Context, actor space.Actor, repoID uuid.UUID) error {
	var spaceID uuid.UUID
	if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM git_sync_repos WHERE id = $1`, repoID).Scan(&spaceID); err != nil {
		return ErrNotFound
	}
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return ErrNotFound
	}
	if !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return ErrForbidden
	}
	_, err = s.rt.Pool().Exec(ctx, `DELETE FROM git_sync_repos WHERE id = $1`, repoID)
	return err
}

func (s *Service) TriggerWebhook(ctx context.Context, repoID uuid.UUID, presentedToken string) (int, error) {
	var (
		spaceID     uuid.UUID
		repoURL     string
		branch      string
		subpath     string
		encToken    []byte
		secretHash  *string
		createdBy   uuid.UUID
	)
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, repo_url, branch, docs_subpath, auth_token_encrypted, webhook_secret_hash, created_by
		FROM git_sync_repos WHERE id = $1
	`, repoID).Scan(&spaceID, &repoURL, &branch, &subpath, &encToken, &secretHash, &createdBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if secretHash == nil || !VerifyWebhookTokenHash(*secretHash, presentedToken) {
		return 0, ErrForbidden
	}
	plainToken := ""
	if len(encToken) > 0 {
		if b, dErr := crypto.DecryptAESGCM(s.cfg.EncryptionKey, encToken); dErr == nil {
			plainToken = string(b)
		}
	}
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE git_sync_repos SET sync_status = 'running' WHERE id = $1`, repoID)
	actor := space.Actor{ID: createdBy, GlobalRole: space.RoleAdmin}
	docs, err := s.imp.ImportGit(ctx, actor, spaceID, importer.GitImportInput{
		RepoURL:     repoURL,
		Branch:      branch,
		DocsSubpath: subpath,
		AuthToken:   plainToken,
	})
	if err != nil {
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE git_sync_repos SET sync_status = 'failed' WHERE id = $1`, repoID)
		return 0, err
	}
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE git_sync_repos SET sync_status = 'ok', last_synced_at = now() WHERE id = $1`, repoID)
	return len(docs), nil
}

// Handler 暴露 Git 同步配置与 Webhook 入口。
type Handler struct {
	svc   *Service
	audit *audit.Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	h.audit = svc
}

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	items, err := h.svc.List(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "空间不存在")
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	var in struct {
		Provider    string `json:"provider"`
		RepoURL     string `json:"repo_url"`
		Branch      string `json:"branch"`
		DocsSubpath string `json:"docs_subpath"`
		AuthToken   string `json:"auth_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	res, err := h.svc.Create(r.Context(), actorFrom(r), spaceID, in.Provider, in.RepoURL, in.Branch, in.DocsSubpath, in.AuthToken)
	if err != nil {
		if errors.Is(err, ErrInvalid) {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "仓库地址或提供方无效（仅允许公网 URL）")
			return
		}
		if errors.Is(err, ErrForbidden) {
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "需要空间管理权限")
			return
		}
		slog.Error("create git sync repo", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "保存配置失败")
		return
	}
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
	httpx.Data(w, http.StatusCreated, res)
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	repoID, err := uuid.Parse(chi.URLParam(r, "repoId"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "配置标识无效")
		return
	}
	if err := h.svc.Delete(r.Context(), actorFrom(r), repoID); err != nil {
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "删除失败或无权限")
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "gitsync.delete",
		ResourceType: "git_sync_repo",
		ResourceID:   repoID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除 Git 自动同步配置",
	})
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) Webhook(w http.ResponseWriter, r *http.Request) {
	repoID, err := uuid.Parse(chi.URLParam(r, "repoId"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "配置标识无效")
		return
	}
	token := r.Header.Get("X-Gitlab-Token")
	if token == "" {
		token = r.Header.Get("X-Webhook-Secret")
	}
	count, err := h.svc.TriggerWebhook(r.Context(), repoID, token)
	if err != nil {
		if errors.Is(err, ErrForbidden) {
			httpx.Error(w, r, http.StatusUnauthorized, "INVALID_WEBHOOK_TOKEN", "Webhook 签名校验失败")
			return
		}
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "同步配置不存在")
			return
		}
		slog.Error("git webhook sync error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadGateway, "SYNC_FAILED", "仓库拉取同步失败")
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"synced_count": count})
}
