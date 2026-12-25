package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	rt "github.com/synapwiki/synapwiki/server/internal/platform/runtime"
)

var (
	ErrAlreadyInitialized = errors.New("already initialized")
	ErrNotInitialized     = errors.New("not initialized")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInviteInvalid      = errors.New("invite invalid")
	ErrConflict           = errors.New("conflict")
	ErrRuntimeNotReady    = errors.New("runtime not ready")
)

// Service 处理初始化、登录、邀请与个人偏好。
type Service struct {
	rt  *rt.Runtime
	cfg config.Config
}

// NewService 创建认证服务。
func NewService(runtime *rt.Runtime, cfg config.Config) *Service {
	return &Service{rt: runtime, cfg: cfg}
}

func (s *Service) q() *dbgen.Queries {
	return s.rt.Queries()
}

func (s *Service) ensureReady() error {
	if s.rt == nil || !s.rt.IsReady() || s.rt.Queries() == nil {
		return ErrRuntimeNotReady
	}
	return nil
}

// PublicUser 是对外返回的用户信息。
type PublicUser struct {
	ID          uuid.UUID       `json:"id"`
	Email       string          `json:"email"`
	Username    string          `json:"username"`
	DisplayName string          `json:"display_name"`
	GlobalRole  string          `json:"global_role"`
	Preferences json.RawMessage `json:"preferences"`
}

// SetupInitInput 是首次初始化请求。
type SetupInitInput struct {
	Admin AdminInput  `json:"admin"`
	Space SpaceInput  `json:"space"`
	Model *ModelInput `json:"model"`
}

// AdminInput 是管理员账号字段。
type AdminInput struct {
	Email       string `json:"email"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

// SpaceInput 是默认个人空间字段。
type SpaceInput struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// ModelInput 是初始化时可选的模型配置。
type ModelInput struct {
	Name            string   `json:"name"`
	ModelTypes      []string `json:"model_types"`
	ModelType       string   `json:"model_type"`
	Provider        string   `json:"provider"`
	BaseURL         string   `json:"base_url"`
	ModelIdentifier string   `json:"model_identifier"`
	APIKey          string   `json:"api_key"`
	EmbeddingDim    *int32   `json:"embedding_dim"`
	IsLocal         bool     `json:"is_local"`
}

// Session 是登录成功后的令牌与用户。
type Session struct {
	User         PublicUser
	AccessToken  string
	RefreshToken string
}

// Initialized 查询系统是否已有用户。
func (s *Service) Initialized(ctx context.Context) (bool, error) {
	if err := s.ensureReady(); err != nil {
		return false, nil
	}
	count, err := s.q().CountUsers(ctx)
	return count > 0, err
}

// SetupInit 在空库上创建管理员、个人空间和可选模型。
func (s *Service) SetupInit(ctx context.Context, input SetupInitInput) (Session, error) {
	if err := s.ensureReady(); err != nil {
		return Session{}, err
	}
	if err := validateAdmin(input.Admin); err != nil {
		return Session{}, err
	}
	spaceName := strings.TrimSpace(input.Space.Name)
	if spaceName == "" {
		spaceName = "个人空间"
	}
	spaceSlug := strings.TrimSpace(input.Space.Slug)
	if spaceSlug == "" {
		spaceSlug = "personal-" + input.Admin.Username
	}

	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback(ctx)
	q := s.q().WithTx(tx)

	count, err := q.CountUsers(ctx)
	if err != nil {
		return Session{}, err
	}
	if count > 0 {
		return Session{}, ErrAlreadyInitialized
	}

	user, err := createUser(ctx, q, input.Admin, "admin")
	if err != nil {
		return Session{}, err
	}
	if _, err := q.CreateSpace(ctx, dbgen.CreateSpaceParams{
		Slug:        spaceSlug,
		Name:        spaceName,
		SpaceType:   "personal",
		DefaultView: "tech_doc",
		Visibility:  "private",
		OwnerID:     user.ID,
		Settings:    []byte(`{}`),
	}); err != nil {
		return Session{}, err
	}
	if input.Model != nil && strings.TrimSpace(input.Model.Name) != "" {
		if err := s.createModel(ctx, tx, *input.Model); err != nil {
			return Session{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Session{}, err
	}
	return s.issueSession(user)
}

// Login 校验用户名或邮箱与密码。
func (s *Service) Login(ctx context.Context, login, password string) (Session, error) {
	initialized, err := s.Initialized(ctx)
	if err != nil {
		return Session{}, err
	}
	if !initialized {
		return Session{}, ErrNotInitialized
	}
	user, err := s.q().GetUserByLogin(ctx, strings.TrimSpace(login))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrInvalidCredentials
		}
		return Session{}, err
	}
	if !user.PasswordHash.Valid || !crypto.VerifyPassword(password, user.PasswordHash.String) {
		return Session{}, ErrInvalidCredentials
	}
	return s.issueSession(user)
}

// Refresh 使用刷新令牌签发新会话。
func (s *Service) Refresh(ctx context.Context, refreshToken string) (Session, error) {
	claims, err := ParseToken(s.cfg.JWTSecret, refreshToken, TokenTypeRefresh)
	if err != nil {
		return Session{}, ErrInvalidCredentials
	}
	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return Session{}, ErrInvalidCredentials
	}
	user, err := s.q().GetUserByID(ctx, userID)
	if err != nil {
		return Session{}, ErrInvalidCredentials
	}
	return s.issueSession(user)
}

// Me 返回当前用户。
func (s *Service) Me(ctx context.Context, userID uuid.UUID) (PublicUser, error) {
	if err := s.ensureReady(); err != nil {
		return PublicUser{}, err
	}
	user, err := s.q().GetUserByID(ctx, userID)
	if err != nil {
		return PublicUser{}, err
	}
	return toPublicUser(user), nil
}

// UpdatePreferences 按顶层 key 合并写入用户偏好，避免覆盖其他模块设置。
func (s *Service) UpdatePreferences(ctx context.Context, userID uuid.UUID, preferences json.RawMessage) (PublicUser, error) {
	if err := s.ensureReady(); err != nil {
		return PublicUser{}, err
	}
	if len(preferences) == 0 {
		preferences = []byte(`{}`)
	}
	if !json.Valid(preferences) {
		return PublicUser{}, fmt.Errorf("invalid preferences")
	}
	var patch map[string]json.RawMessage
	if err := json.Unmarshal(preferences, &patch); err != nil {
		return PublicUser{}, fmt.Errorf("invalid preferences object")
	}
	current, err := s.q().GetUserByID(ctx, userID)
	if err != nil {
		return PublicUser{}, err
	}
	merged := map[string]json.RawMessage{}
	if len(current.Preferences) > 0 {
		_ = json.Unmarshal(current.Preferences, &merged)
	}
	for k, v := range patch {
		merged[k] = v
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return PublicUser{}, err
	}
	user, err := s.q().UpdateUserPreferences(ctx, dbgen.UpdateUserPreferencesParams{
		ID:          userID,
		Preferences: raw,
	})
	if err != nil {
		return PublicUser{}, err
	}
	return toPublicUser(user), nil
}

// CreateInvite 由管理员签发一次性邀请码。
func (s *Service) CreateInvite(ctx context.Context, adminID uuid.UUID, role string, ttl time.Duration) (string, dbgen.UserInvite, error) {
	if err := s.ensureReady(); err != nil {
		return "", dbgen.UserInvite{}, err
	}
	if role != "member" && role != "viewer" {
		role = "member"
	}
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	raw, err := crypto.RandomToken(24)
	if err != nil {
		return "", dbgen.UserInvite{}, err
	}
	invite, err := s.q().CreateInvite(ctx, dbgen.CreateInviteParams{
		TokenHash:   crypto.SHA256Hex(raw),
		TokenPrefix: raw[:8],
		Role:        role,
		CreatedBy:   adminID,
		ExpiresAt:   pgtype.Timestamptz{Time: time.Now().Add(ttl), Valid: true},
	})
	return raw, invite, err
}

// RegisterInput 是邀请注册请求。
type RegisterInput struct {
	Invite      string `json:"invite"`
	Email       string `json:"email"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

// Register 消费邀请码并创建个人空间。
func (s *Service) Register(ctx context.Context, input RegisterInput) (Session, error) {
	if err := s.ensureReady(); err != nil {
		return Session{}, err
	}
	if err := validateAdmin(AdminInput{
		Email:       input.Email,
		Username:    input.Username,
		DisplayName: input.DisplayName,
		Password:    input.Password,
	}); err != nil {
		return Session{}, err
	}

	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback(ctx)
	q := s.q().WithTx(tx)

	invite, err := q.GetInviteByHash(ctx, crypto.SHA256Hex(strings.TrimSpace(input.Invite)))
	if err != nil {
		return Session{}, ErrInviteInvalid
	}
	var consumedAt *time.Time
	if invite.ConsumedAt.Valid {
		consumedAt = &invite.ConsumedAt.Time
	}
	if err := ValidateInvite(InviteState{ConsumedAt: consumedAt, ExpiresAt: invite.ExpiresAt.Time}, time.Now()); err != nil {
		return Session{}, ErrInviteInvalid
	}

	user, err := createUser(ctx, q, AdminInput{
		Email:       input.Email,
		Username:    input.Username,
		DisplayName: input.DisplayName,
		Password:    input.Password,
	}, invite.Role)
	if err != nil {
		return Session{}, err
	}
	if _, err := q.ConsumeInvite(ctx, dbgen.ConsumeInviteParams{
		ID:         invite.ID,
		ConsumedBy: pgtype.UUID{Bytes: user.ID, Valid: true},
	}); err != nil {
		return Session{}, ErrInviteInvalid
	}
	if _, err := q.CreateSpace(ctx, dbgen.CreateSpaceParams{
		Slug:        "personal-" + user.Username,
		Name:        user.DisplayName + " 的空间",
		SpaceType:   "personal",
		DefaultView: "tech_doc",
		Visibility:  "private",
		OwnerID:     user.ID,
		Settings:    []byte(`{}`),
	}); err != nil {
		return Session{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Session{}, err
	}
	return s.issueSession(user)
}

func (s *Service) issueSession(user dbgen.User) (Session, error) {
	access, err := IssueToken(s.cfg.JWTSecret, user.ID.String(), user.GlobalRole, TokenTypeAccess, s.cfg.AccessTokenTTL)
	if err != nil {
		return Session{}, err
	}
	refresh, err := IssueToken(s.cfg.JWTSecret, user.ID.String(), user.GlobalRole, TokenTypeRefresh, s.cfg.RefreshTokenTTL)
	if err != nil {
		return Session{}, err
	}
	return Session{User: toPublicUser(user), AccessToken: access, RefreshToken: refresh}, nil
}

func (s *Service) createModel(ctx context.Context, tx pgx.Tx, input ModelInput) error {
	rawTypes := input.ModelTypes
	if len(rawTypes) == 0 {
		mt := strings.TrimSpace(input.ModelType)
		if mt == "" {
			mt = "chat"
		}
		rawTypes = []string{mt}
	}
	modelTypes, err := modelcfg.NormalizeModelTypes(rawTypes)
	if err != nil {
		return err
	}
	var encrypted []byte
	if strings.TrimSpace(input.APIKey) != "" {
		encrypted, err = crypto.EncryptAESGCM(s.cfg.EncryptionKey, []byte(input.APIKey))
		if err != nil {
			return err
		}
	}
	dim := pgtype.Int4{}
	if input.EmbeddingDim != nil {
		dim = pgtype.Int4{Int32: *input.EmbeddingDim, Valid: true}
	}
	// 直接写入新列，避免强依赖未重新生成的 dbgen.CreateAIModelParams。
	_, err = tx.Exec(ctx, `
		INSERT INTO ai_models (
			name, model_types, default_for, provider, base_url, model_identifier,
			api_key_encrypted, embedding_dim, is_local, extra_config
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`, input.Name, modelTypes, modelTypes, input.Provider, input.BaseURL, input.ModelIdentifier, encrypted, dim, input.IsLocal, []byte(`{}`))
	return err
}

func createUser(ctx context.Context, q *dbgen.Queries, input AdminInput, role string) (dbgen.User, error) {
	hash, err := crypto.HashPassword(input.Password)
	if err != nil {
		return dbgen.User{}, err
	}
	user, err := q.CreateUser(ctx, dbgen.CreateUserParams{
		Email:        strings.TrimSpace(input.Email),
		Username:     strings.TrimSpace(input.Username),
		DisplayName:  strings.TrimSpace(input.DisplayName),
		PasswordHash: pgtype.Text{String: hash, Valid: true},
		GlobalRole:   role,
		Preferences:  []byte(`{"theme":{"mode":"dark","preset":"midnight"}}`),
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
			return dbgen.User{}, ErrConflict
		}
		return dbgen.User{}, err
	}
	return user, nil
}

func validateAdmin(input AdminInput) error {
	if strings.TrimSpace(input.Email) == "" || strings.TrimSpace(input.Username) == "" || strings.TrimSpace(input.DisplayName) == "" {
		return fmt.Errorf("missing account fields")
	}
	if len(input.Password) < 8 {
		return fmt.Errorf("password must be at least 8 characters")
	}
	return nil
}

func toPublicUser(user dbgen.User) PublicUser {
	prefs := json.RawMessage(user.Preferences)
	if len(prefs) == 0 {
		prefs = json.RawMessage(`{}`)
	}
	return PublicUser{
		ID:          user.ID,
		Email:       user.Email,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		GlobalRole:  user.GlobalRole,
		Preferences: prefs,
	}
}
