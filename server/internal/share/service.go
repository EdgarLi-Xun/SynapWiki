package share

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	ErrNotFound  = errors.New("share link not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid share link")
	ErrBadPass   = errors.New("invalid password")
)

// SecretScanError 表示分享目标文档命中敏感信息。
type SecretScanError struct {
	Result security.ScanResult
}

func (e *SecretScanError) Error() string { return "secret detected in share target" }

// ShareLinkView 对外展示分享链接（不含密码哈希）。
type ShareLinkView struct {
	ID          uuid.UUID  `json:"id"`
	Token       string     `json:"token"`
	TargetType  string     `json:"target_type"`
	TargetID    uuid.UUID  `json:"target_id"`
	HasPassword bool       `json:"has_password"`
	AllowAIQA   bool       `json:"allow_ai_qa"`
	ExpiresAt   *time.Time `json:"expires_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
	CreatedAt   time.Time  `json:"created_at"`
	ShareURL    string     `json:"share_url"`
}

// Service 管理 share_links 表与密码会话令牌。
type Service struct {
	rt     *runtime.Runtime
	spaces *space.Service
	cfg    config.Config
	audit  *audit.Service
}

// NewService 创建分享服务。
func NewService(rt *runtime.Runtime, spaces *space.Service, cfg config.Config) *Service {
	return &Service{rt: rt, spaces: spaces, cfg: cfg}
}

// SetAudit 注入审计日志服务。
func (s *Service) SetAudit(svc *audit.Service) {
	s.audit = svc
}

func (s *Service) List(ctx context.Context, actor space.Actor, targetType string, targetID uuid.UUID) ([]ShareLinkView, error) {
	if err := s.requireTargetWrite(ctx, actor, targetType, targetID); err != nil {
		return nil, err
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, token, target_type, target_id,
		       (password_hash IS NOT NULL AND password_hash <> ''),
		       allow_ai_qa, expires_at, revoked_at, created_at
		FROM share_links
		WHERE target_type = $1 AND target_id = $2
		ORDER BY created_at DESC
	`, targetType, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ShareLinkView{}
	for rows.Next() {
		var v ShareLinkView
		if err := rows.Scan(&v.ID, &v.Token, &v.TargetType, &v.TargetID, &v.HasPassword, &v.AllowAIQA, &v.ExpiresAt, &v.RevokedAt, &v.CreatedAt); err != nil {
			return nil, err
		}
		v.ShareURL = "/s/" + v.Token
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Service) Create(ctx context.Context, actor space.Actor, targetType string, targetID uuid.UUID, password string, expiresAt *time.Time, allowAIQA, bypassSecretScan bool) (ShareLinkView, error) {
	if targetType != "space" && targetType != "document" && targetType != "roadmap" {
		return ShareLinkView{}, ErrInvalid
	}
	if err := s.requireTargetWrite(ctx, actor, targetType, targetID); err != nil {
		return ShareLinkView{}, err
	}
	if targetType == "document" {
		var title, content string
		var rawSettings []byte
		if err := s.rt.Pool().QueryRow(ctx, `
			SELECT d.title, d.content_md, sp.settings
			FROM documents d JOIN spaces sp ON sp.id = d.space_id
			WHERE d.id = $1 AND d.deleted_at IS NULL
		`, targetID).Scan(&title, &content, &rawSettings); err == nil && security.ParseSpacePolicy(rawSettings).SecretScanEnabled {
			res := security.Scan(title + "\n" + content)
			if res.HasBlockingFindings() {
				if bypassSecretScan {
					slog.Warn("share secret scan bypassed", "user_id", actor.ID, "doc_id", targetID, "finding_count", len(res.Findings))
					aid := actor.ID
					s.audit.Record(ctx, audit.Entry{
						ActorID:      &aid,
						ActorRole:    actor.GlobalRole,
						Category:     "security",
						Action:       "security.secret_scan_bypass",
						ResourceType: "document",
						ResourceID:   targetID.String(),
						ResourceName: title,
						Outcome:      audit.OutcomeSuccess,
						Summary:      fmt.Sprintf("外链分享敏感信息扫描被审计放行（命中 %d 项）", len(res.Findings)),
						Details:      map[string]any{"finding_count": len(res.Findings), "source": "share"},
					})
					_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET secret_scan_state = 'bypassed' WHERE id = $1`, targetID)
				} else {
					_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET secret_scan_state = 'warning' WHERE id = $1`, targetID)
					return ShareLinkView{}, &SecretScanError{Result: res}
				}
			}
		}
	}
	token, err := crypto.RandomToken(16)
	if err != nil {
		return ShareLinkView{}, err
	}
	var passHash *string
	if p := strings.TrimSpace(password); p != "" {
		h, err := crypto.HashPassword(p)
		if err != nil {
			return ShareLinkView{}, err
		}
		passHash = &h
	}
	var v ShareLinkView
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO share_links (token, target_type, target_id, created_by, password_hash, allow_ai_qa, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, token, target_type, target_id,
		          (password_hash IS NOT NULL AND password_hash <> ''),
		          allow_ai_qa, expires_at, revoked_at, created_at
	`, token, targetType, targetID, actor.ID, passHash, allowAIQA, expiresAt).Scan(
		&v.ID, &v.Token, &v.TargetType, &v.TargetID, &v.HasPassword, &v.AllowAIQA, &v.ExpiresAt, &v.RevokedAt, &v.CreatedAt,
	)
	v.ShareURL = "/s/" + v.Token
	return v, err
}

func (s *Service) Revoke(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	var targetType string
	var targetID uuid.UUID
	err := s.rt.Pool().QueryRow(ctx, `SELECT target_type, target_id FROM share_links WHERE id = $1`, id).Scan(&targetType, &targetID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := s.requireTargetWrite(ctx, actor, targetType, targetID); err != nil {
		return err
	}
	_, err = s.rt.Pool().Exec(ctx, `UPDATE share_links SET revoked_at = now() WHERE id = $1`, id)
	return err
}

// VerifyPassword 校验分享密码并返回短期 HMAC 会话令牌。
func (s *Service) VerifyPassword(ctx context.Context, token, password string) (string, error) {
	var (
		passHash  *string
		expiresAt *time.Time
		revokedAt *time.Time
	)
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT password_hash, expires_at, revoked_at
		FROM share_links WHERE token = $1
	`, token).Scan(&passHash, &expiresAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) || revokedAt != nil || (expiresAt != nil && expiresAt.Before(time.Now())) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if passHash != nil && *passHash != "" {
		if !crypto.VerifyPassword(password, *passHash) {
			return "", ErrBadPass
		}
	}
	return SignShareSession(s.cfg.JWTSecret, token, time.Now().Add(2*time.Hour)), nil
}

// SignShareSession 生成绑定分享 token 的短期 HMAC 签名会话。
func SignShareSession(secret, shareToken string, exp time.Time) string {
	payload := fmt.Sprintf("%s.%d", shareToken, exp.Unix())
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return payload + "." + hex.EncodeToString(mac.Sum(nil))
}

// VerifyShareSession 校验分享会话签名与有效期。
func VerifyShareSession(secret, shareToken, session string) bool {
	parts := strings.Split(session, ".")
	if len(parts) != 3 || parts[0] != shareToken {
		return false
	}
	var unix int64
	if _, err := fmt.Sscanf(parts[1], "%d", &unix); err != nil {
		return false
	}
	if time.Now().Unix() > unix {
		return false
	}
	payload := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	want := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(parts[2]))
}

func (s *Service) requireTargetWrite(ctx context.Context, actor space.Actor, targetType string, targetID uuid.UUID) error {
	var spaceID uuid.UUID
	switch targetType {
	case "space":
		spaceID = targetID
	case "document":
		if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM documents WHERE id = $1 AND deleted_at IS NULL`, targetID).Scan(&spaceID); err != nil {
			return ErrNotFound
		}
	case "roadmap":
		if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM roadmaps WHERE id = $1`, targetID).Scan(&spaceID); err != nil {
			return ErrNotFound
		}
	default:
		return ErrInvalid
	}
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return ErrNotFound
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return ErrForbidden
	}
	return nil
}

// Handler 暴露分享链接管理与公开校验接口。
type Handler struct {
	svc          *Service
	audit        *audit.Service
	cookieSecure bool
}

// NewHandler 创建处理器。
func NewHandler(svc *Service, cookieSecure bool) *Handler {
	return &Handler{svc: svc, cookieSecure: cookieSecure}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	h.audit = svc
}

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	targetType := r.URL.Query().Get("target_type")
	targetID, err := uuid.Parse(r.URL.Query().Get("target_id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "目标标识无效")
		return
	}
	items, err := h.svc.List(r.Context(), actorFrom(r), targetType, targetID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TargetType       string     `json:"target_type"`
		TargetID         uuid.UUID  `json:"target_id"`
		Password         string     `json:"password"`
		ExpiresAt        *time.Time `json:"expires_at"`
		AllowAIQA        bool       `json:"allow_ai_qa"`
		BypassSecretScan bool       `json:"bypass_secret_scan"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	item, err := h.svc.Create(r.Context(), actorFrom(r), in.TargetType, in.TargetID, in.Password, in.ExpiresAt, in.AllowAIQA, in.BypassSecretScan)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "share.create",
		ResourceType: "share_link",
		ResourceID:   item.ID.String(),
		ResourceName: item.TargetType + ":" + item.TargetID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "创建外链分享",
		Details: map[string]any{
			"target_type":  item.TargetType,
			"target_id":    item.TargetID.String(),
			"has_password": item.HasPassword,
			"allow_ai_qa":  item.AllowAIQA,
		},
	})
	httpx.Data(w, http.StatusCreated, item)
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "分享链接标识无效")
		return
	}
	if err := h.svc.Revoke(r.Context(), actorFrom(r), id); err != nil {
		writeErr(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "share.delete",
		ResourceType: "share_link",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "撤销外链分享",
	})
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) VerifyPublic(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	var in struct {
		Password string `json:"password"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	session, err := h.svc.VerifyPassword(r.Context(), token, in.Password)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "sw_share_" + token[:min(len(token), 8)],
		Value:    session,
		Path:     "/s/" + token,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.cookieSecure,
		MaxAge:   7200,
	})
	httpx.Data(w, http.StatusOK, map[string]any{"share_session": session})
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var scanErr *SecretScanError
	if errors.As(err, &scanErr) {
		httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "目标文档检测到疑似敏感凭证，已暂缓生成分享链接", scanErr.Result)
		return
	}
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "SHARE_NOT_FOUND", "分享链接不存在或已失效")
	case errors.Is(err, ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权管理该分享链接")
	case errors.Is(err, ErrBadPass):
		httpx.Error(w, r, http.StatusUnauthorized, "INVALID_PASSWORD", "访问密码错误")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_SHARE", "分享参数无效")
	default:
		slog.Error("share error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
