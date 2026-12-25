package pat

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

const TokenPrefix = "sw_pat_"

var (
	ErrNotFound  = errors.New("token not found")
	ErrInvalid   = errors.New("invalid token request")
	ErrForbidden = errors.New("forbidden")
	ErrAuth      = errors.New("invalid or expired pat")
)

var allowedScopes = map[string]bool{
	"read":    true,
	"write":   true,
	"inbox":   true,
	"checkin": true,
	"mcp":     true,
}

// TokenView 对外展示令牌元信息（不含明文与哈希）。
type TokenView struct {
	ID            uuid.UUID   `json:"id"`
	Name          string      `json:"name"`
	TokenPrefix   string      `json:"token_prefix"`
	Scopes        []string    `json:"scopes"`
	AllowedSpaces []uuid.UUID `json:"allowed_spaces"`
	LastUsedAt    *time.Time  `json:"last_used_at"`
	ExpiresAt     *time.Time  `json:"expires_at"`
	CreatedAt     time.Time   `json:"created_at"`
}

// CreateResult 仅在创建当次返回完整明文 token。
type CreateResult struct {
	TokenView
	PlaintextToken string `json:"token"`
}

// CreateInput 是创建 PAT 请求。
type CreateInput struct {
	Name          string      `json:"name"`
	Scopes        []string    `json:"scopes"`
	AllowedSpaces []uuid.UUID `json:"allowed_spaces"`
	ExpiresInDays *int        `json:"expires_in_days"`
}

// Principal 表示通过 PAT 认证后的调用主体与授权边界。
type Principal struct {
	TokenID       uuid.UUID
	UserID        uuid.UUID
	Role          string
	Scopes        []string
	AllowedSpaces []uuid.UUID
}

// HasScope 判断是否具备指定 scope。
func (p Principal) HasScope(scope string) bool {
	return slices.Contains(p.Scopes, scope)
}

// SpaceAllowed 判断 PAT 是否允许访问指定空间（allowed_spaces 为空表示继承用户全部可访问空间）。
func (p Principal) SpaceAllowed(spaceID uuid.UUID) bool {
	if len(p.AllowedSpaces) == 0 {
		return true
	}
	return slices.Contains(p.AllowedSpaces, spaceID)
}

// IntersectSpaces 将请求空间过滤条件与 PAT allowed_spaces 取交集；返回 allowed=false 表示完全无交集。
func (p Principal) IntersectSpaces(requested []uuid.UUID) ([]uuid.UUID, bool) {
	if len(p.AllowedSpaces) == 0 {
		return requested, true
	}
	if len(requested) == 0 {
		out := make([]uuid.UUID, len(p.AllowedSpaces))
		copy(out, p.AllowedSpaces)
		return out, true
	}
	out := make([]uuid.UUID, 0, len(requested))
	for _, id := range requested {
		if slices.Contains(p.AllowedSpaces, id) {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// Service 管理 api_tokens 个人访问令牌。
type Service struct {
	rt     *runtime.Runtime
	spaces *space.Service
}

// NewService 创建 PAT 服务。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	return &Service{rt: rt, spaces: spaces}
}

// NormalizeScopes 清洗并校验 scope 列表，空值默认 ["read"]。
func NormalizeScopes(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return []string{"read"}, nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s := strings.ToLower(strings.TrimSpace(item))
		if s == "" {
			continue
		}
		if !allowedScopes[s] {
			return nil, ErrInvalid
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return []string{"read"}, nil
	}
	return out, nil
}

// GenerateToken 生成 sw_pat_ 前缀随机明文、前缀与 SHA-256 哈希。
func GenerateToken() (plaintext, prefix, hash string, err error) {
	secret, err := crypto.RandomToken(24)
	if err != nil {
		return "", "", "", err
	}
	plaintext = TokenPrefix + secret
	if len(plaintext) >= 15 {
		prefix = plaintext[:15]
	} else {
		prefix = plaintext
	}
	return plaintext, prefix, crypto.SHA256Hex(plaintext), nil
}

// List 返回当前用户的 PAT 列表。
func (s *Service) List(ctx context.Context, userID uuid.UUID) ([]TokenView, error) {
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, name, token_prefix, scopes, allowed_spaces, last_used_at, expires_at, created_at
		FROM api_tokens
		WHERE user_id = $1
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []TokenView{}
	for rows.Next() {
		var v TokenView
		var spaces []uuid.UUID
		if err := rows.Scan(&v.ID, &v.Name, &v.TokenPrefix, &v.Scopes, &spaces, &v.LastUsedAt, &v.ExpiresAt, &v.CreatedAt); err != nil {
			return nil, err
		}
		if spaces == nil {
			spaces = []uuid.UUID{}
		}
		v.AllowedSpaces = spaces
		out = append(out, v)
	}
	return out, rows.Err()
}

// Create 生成新 PAT 并仅返回一次明文。
func (s *Service) Create(ctx context.Context, actor space.Actor, input CreateInput) (CreateResult, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || len([]rune(name)) > 80 {
		return CreateResult{}, ErrInvalid
	}
	scopes, err := NormalizeScopes(input.Scopes)
	if err != nil {
		return CreateResult{}, err
	}
	var allowed []uuid.UUID
	if len(input.AllowedSpaces) > 0 {
		seen := map[uuid.UUID]bool{}
		for _, sid := range input.AllowedSpaces {
			if seen[sid] {
				continue
			}
			if _, _, err := s.spaces.ResolveAccess(ctx, actor, sid); err != nil {
				return CreateResult{}, ErrForbidden
			}
			seen[sid] = true
			allowed = append(allowed, sid)
		}
	}
	var expiresAt *time.Time
	if input.ExpiresInDays != nil {
		days := *input.ExpiresInDays
		if days < 1 || days > 3650 {
			return CreateResult{}, ErrInvalid
		}
		t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		expiresAt = &t
	}

	plaintext, prefix, hash, err := GenerateToken()
	if err != nil {
		return CreateResult{}, err
	}

	var v TokenView
	var spaces []uuid.UUID
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO api_tokens (user_id, name, token_prefix, token_hash, scopes, allowed_spaces, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, name, token_prefix, scopes, allowed_spaces, last_used_at, expires_at, created_at
	`, actor.ID, name, prefix, hash, scopes, allowed, expiresAt).Scan(
		&v.ID, &v.Name, &v.TokenPrefix, &v.Scopes, &spaces, &v.LastUsedAt, &v.ExpiresAt, &v.CreatedAt,
	)
	if err != nil {
		return CreateResult{}, err
	}
	if spaces == nil {
		spaces = []uuid.UUID{}
	}
	v.AllowedSpaces = spaces
	return CreateResult{TokenView: v, PlaintextToken: plaintext}, nil
}

// Delete 吊销当前用户自己的 PAT。
func (s *Service) Delete(ctx context.Context, userID, tokenID uuid.UUID) error {
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM api_tokens WHERE id = $1 AND user_id = $2`, tokenID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Resolve 校验原始 PAT 并返回授权主体。
func (s *Service) Resolve(ctx context.Context, raw string) (Principal, error) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, TokenPrefix) || len(trimmed) < len(TokenPrefix)+16 {
		return Principal{}, ErrAuth
	}
	if s.rt == nil || s.rt.Pool() == nil {
		return Principal{}, ErrAuth
	}
	hash := crypto.SHA256Hex(trimmed)
	var p Principal
	var expiresAt *time.Time
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT t.id, t.user_id, u.global_role, t.scopes, t.allowed_spaces, t.expires_at
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = $1
	`, hash).Scan(&p.TokenID, &p.UserID, &p.Role, &p.Scopes, &p.AllowedSpaces, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrAuth
	}
	if err != nil {
		return Principal{}, err
	}
	if expiresAt != nil && !expiresAt.After(time.Now()) {
		return Principal{}, ErrAuth
	}
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE api_tokens SET last_used_at = now() WHERE id = $1`, p.TokenID)
	return p, nil
}
