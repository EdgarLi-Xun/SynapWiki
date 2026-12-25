package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	rt "github.com/synapwiki/synapwiki/server/internal/platform/runtime"
)

var (
	ErrAlreadyInitialized    = errors.New("already initialized")
	ErrNotInitialized        = errors.New("not initialized")
	ErrInvalidCredentials    = errors.New("invalid credentials")
	ErrInviteInvalid         = errors.New("invite invalid")
	ErrInviteNotFound        = errors.New("invite not found")
	ErrInviteAlreadyConsumed = errors.New("invite already consumed")
	ErrInvalidInviteInput    = errors.New("invalid invite input")
	ErrUserNotFound          = errors.New("user not found")
	ErrLastAdmin             = errors.New("cannot demote last admin")
	ErrInvalidUserInput      = errors.New("invalid user input")
	ErrInvalidProfile        = errors.New("invalid profile input")
	ErrInvalidPassword       = errors.New("invalid password input")
	ErrWrongPassword         = errors.New("wrong current password")
	ErrPasswordNotSet        = errors.New("password not set")
	ErrAvatarNotFound        = errors.New("avatar not found")
	ErrInvalidAvatar         = errors.New("invalid avatar")
	ErrConflict              = errors.New("conflict")
	ErrRuntimeNotReady       = errors.New("runtime not ready")
	ErrRegistrationDisabled  = errors.New("registration disabled")
	ErrRegistrationLocked    = errors.New("registration locked by env")
	ErrInvalidAuthSettings   = errors.New("invalid auth settings")
	ErrInvalidCreateUser     = errors.New("invalid create user input")
	ErrPersonalSpaceConflict = errors.New("personal space slug conflict")
)

const (
	MaxInviteTTL               = 30 * 24 * time.Hour
	MaxAvatarBytes             = 2 << 20
	MaxPasswordBytes           = 128
	RegistrationModeInviteOnly = "invite_only"
	RegistrationModeDisabled   = "disabled"
	RegistrationModeOpen       = "open"
	authSettingsKey            = "auth"
)

var (
	reUsername  = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,64}$`)
	reAvatarKey = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.(png|jpg|gif|webp)$`)
)

// ManagedUser 是管理员用户管理接口返回的基础用户信息（不含密码与偏好）。
type ManagedUser struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	GlobalRole  string    `json:"global_role"`
	CreatedAt   time.Time `json:"created_at"`
}

// UpdateUserInput 是管理员更新用户基础信息或角色的请求。
type UpdateUserInput struct {
	DisplayName *string `json:"display_name"`
	GlobalRole  *string `json:"global_role"`
}

// CreateUserInput 是管理员直接创建用户的请求。
type CreateUserInput struct {
	Email       string `json:"email"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
	GlobalRole  string `json:"global_role"`
}

// AuthSettings 描述系统注册策略及其来源状态。
type AuthSettings struct {
	RegistrationMode string `json:"registration_mode"`
	StoredMode       string `json:"stored_mode"`
	LockedByEnv      bool   `json:"locked_by_env"`
}

// IsValidRegistrationMode 校验注册策略取值。
func IsValidRegistrationMode(mode string) bool {
	return mode == RegistrationModeInviteOnly || mode == RegistrationModeDisabled || mode == RegistrationModeOpen
}

// EffectiveRegistrationMode 计算受环境变量硬开关约束后的实际注册策略。
func EffectiveRegistrationMode(storedMode string, envDisabled bool) string {
	if envDisabled {
		return RegistrationModeDisabled
	}
	if storedMode == RegistrationModeDisabled || storedMode == RegistrationModeOpen {
		return storedMode
	}
	return RegistrationModeInviteOnly
}

// ValidateCreateUserInput 校验管理员直接创建用户的字段并规范化取值。
func ValidateCreateUserInput(input CreateUserInput) (CreateUserInput, error) {
	email := input.Email
	username := input.Username
	displayName := input.DisplayName
	normName, normUsername, normEmail, err := ValidateProfileUpdate(UpdateProfileInput{
		DisplayName: &displayName,
		Username:    &username,
		Email:       &email,
	})
	if err != nil || normName == nil || normUsername == nil || normEmail == nil {
		return CreateUserInput{}, ErrInvalidCreateUser
	}
	if len(input.Password) < 8 || len(input.Password) > MaxPasswordBytes {
		return CreateUserInput{}, ErrInvalidCreateUser
	}
	role := strings.TrimSpace(input.GlobalRole)
	if role == "" {
		role = "member"
	}
	if !IsValidGlobalRole(role) {
		return CreateUserInput{}, ErrInvalidCreateUser
	}
	return CreateUserInput{
		Email:       *normEmail,
		Username:    *normUsername,
		DisplayName: *normName,
		Password:    input.Password,
		GlobalRole:  role,
	}, nil
}

// InviteItem 是邀请记录视图。
type InviteItem struct {
	ID           uuid.UUID  `json:"id"`
	TokenPrefix  string     `json:"token_prefix"`
	Role         string     `json:"role"`
	CreatedBy    uuid.UUID  `json:"created_by"`
	CreatorName  string     `json:"creator_name"`
	ExpiresAt    time.Time  `json:"expires_at"`
	ConsumedAt   *time.Time `json:"consumed_at"`
	ConsumedBy   *uuid.UUID `json:"consumed_by"`
	ConsumerName *string    `json:"consumer_name"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"created_at"`
}

// IsValidGlobalRole 校验全局角色取值。
func IsValidGlobalRole(role string) bool {
	return role == "admin" || role == "member" || role == "viewer"
}

// IsValidInviteRole 校验邀请默认角色取值。
func IsValidInviteRole(role string) bool {
	return role == "member" || role == "viewer"
}

// ValidateInviteTTL 校验邀请有效期范围（0 < ttl <= 30 天）。
func ValidateInviteTTL(ttl time.Duration) error {
	if ttl <= 0 || ttl > MaxInviteTTL {
		return ErrInvalidInviteInput
	}
	return nil
}

// ComputeInviteStatus 计算邀请状态：consumed / expired / active。
func ComputeInviteStatus(consumedAt *time.Time, expiresAt, now time.Time) string {
	if consumedAt != nil {
		return "consumed"
	}
	if !expiresAt.After(now) {
		return "expired"
	}
	return "active"
}

// ValidateUserUpdate 校验管理员修改用户显示名与全局角色的边界条件。
func ValidateUserUpdate(currentRole string, input UpdateUserInput, adminCount int64) (nextRole string, nextDisplayName *string, err error) {
	if input.DisplayName == nil && input.GlobalRole == nil {
		return "", nil, ErrInvalidUserInput
	}
	if input.DisplayName != nil {
		trimmed := strings.TrimSpace(*input.DisplayName)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > 80 {
			return "", nil, ErrInvalidUserInput
		}
		nextDisplayName = &trimmed
	}
	if input.GlobalRole != nil {
		role := strings.TrimSpace(*input.GlobalRole)
		if !IsValidGlobalRole(role) {
			return "", nil, ErrInvalidUserInput
		}
		if currentRole == "admin" && role != "admin" && adminCount <= 1 {
			return "", nil, ErrLastAdmin
		}
		nextRole = role
	}
	return nextRole, nextDisplayName, nil
}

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
	AvatarURL   *string         `json:"avatar_url"`
	GlobalRole  string          `json:"global_role"`
	Preferences json.RawMessage `json:"preferences"`
}

// UpdateProfileInput 是当前用户自助更新基础信息的请求。
type UpdateProfileInput struct {
	DisplayName *string `json:"display_name"`
	Username    *string `json:"username"`
	Email       *string `json:"email"`
}

// ChangePasswordInput 是当前用户自助修改密码的请求。
type ChangePasswordInput struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// ValidateProfileUpdate 校验当前用户自助修改的基础信息字段。
func ValidateProfileUpdate(input UpdateProfileInput) (displayName, username, email *string, err error) {
	if input.DisplayName == nil && input.Username == nil && input.Email == nil {
		return nil, nil, nil, ErrInvalidProfile
	}
	if input.DisplayName != nil {
		trimmed := strings.TrimSpace(*input.DisplayName)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > 80 {
			return nil, nil, nil, ErrInvalidProfile
		}
		displayName = &trimmed
	}
	if input.Username != nil {
		trimmed := strings.TrimSpace(*input.Username)
		if !reUsername.MatchString(trimmed) {
			return nil, nil, nil, ErrInvalidProfile
		}
		username = &trimmed
	}
	if input.Email != nil {
		trimmed := strings.TrimSpace(*input.Email)
		if trimmed == "" || len(trimmed) > 254 {
			return nil, nil, nil, ErrInvalidProfile
		}
		addr, parseErr := mail.ParseAddress(trimmed)
		if parseErr != nil || addr.Address != trimmed || !strings.Contains(addr.Address, "@") {
			return nil, nil, nil, ErrInvalidProfile
		}
		email = &trimmed
	}
	return displayName, username, email, nil
}

// ValidatePasswordChange 校验修改密码的边界条件。
func ValidatePasswordChange(currentPassword, newPassword string) error {
	if currentPassword == "" {
		return ErrInvalidPassword
	}
	if len(newPassword) < 8 || len(newPassword) > MaxPasswordBytes {
		return ErrInvalidPassword
	}
	if newPassword == currentPassword {
		return ErrInvalidPassword
	}
	return nil
}

// BuildAvatarURL 生成指向鉴权头像读取接口的地址，附带存储键用于防缓存。
func BuildAvatarURL(userID uuid.UUID, storageKey string) string {
	return "/api/v1/users/" + userID.String() + "/avatar?v=" + storageKey
}

// ExtractAvatarKey 从用户数据库保存的 avatar_url 解析本地存储键，并严格校验归属与格式。
func ExtractAvatarKey(userID uuid.UUID, rawURL string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return "", false
	}
	expectedPath := "/api/v1/users/" + userID.String() + "/avatar"
	if parsed.Path != expectedPath {
		return "", false
	}
	key := parsed.Query().Get("v")
	if !reAvatarKey.MatchString(key) {
		return "", false
	}
	return key, true
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique")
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

// UpdateProfile 更新当前用户基础信息（display_name / username / email）。
func (s *Service) UpdateProfile(ctx context.Context, userID uuid.UUID, input UpdateProfileInput) (PublicUser, error) {
	if err := s.ensureReady(); err != nil {
		return PublicUser{}, err
	}
	displayName, username, email, err := ValidateProfileUpdate(input)
	if err != nil {
		return PublicUser{}, err
	}
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return PublicUser{}, err
	}
	defer tx.Rollback(ctx)

	var current dbgen.User
	err = tx.QueryRow(ctx, `
		SELECT id, email, username, display_name, password_hash, avatar_url, global_role, preferences, created_at, updated_at
		FROM users
		WHERE id = $1
		FOR UPDATE
	`, userID).Scan(
		&current.ID, &current.Email, &current.Username, &current.DisplayName,
		&current.PasswordHash, &current.AvatarUrl, &current.GlobalRole,
		&current.Preferences, &current.CreatedAt, &current.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PublicUser{}, ErrUserNotFound
		}
		return PublicUser{}, err
	}
	if displayName != nil {
		current.DisplayName = *displayName
	}
	if username != nil {
		current.Username = *username
	}
	if email != nil {
		current.Email = *email
	}

	var updated dbgen.User
	err = tx.QueryRow(ctx, `
		UPDATE users
		SET display_name = $2, username = $3, email = $4, updated_at = now()
		WHERE id = $1
		RETURNING id, email, username, display_name, password_hash, avatar_url, global_role, preferences, created_at, updated_at
	`, userID, current.DisplayName, current.Username, current.Email).Scan(
		&updated.ID, &updated.Email, &updated.Username, &updated.DisplayName,
		&updated.PasswordHash, &updated.AvatarUrl, &updated.GlobalRole,
		&updated.Preferences, &updated.CreatedAt, &updated.UpdatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return PublicUser{}, ErrConflict
		}
		return PublicUser{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PublicUser{}, err
	}
	return toPublicUser(updated), nil
}

// ChangePassword 校验当前密码后更新为新密码，并重新签发会话。
func (s *Service) ChangePassword(ctx context.Context, userID uuid.UUID, input ChangePasswordInput) (Session, error) {
	if err := s.ensureReady(); err != nil {
		return Session{}, err
	}
	if err := ValidatePasswordChange(input.CurrentPassword, input.NewPassword); err != nil {
		return Session{}, err
	}
	user, err := s.q().GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrUserNotFound
		}
		return Session{}, err
	}
	if !user.PasswordHash.Valid || strings.TrimSpace(user.PasswordHash.String) == "" {
		return Session{}, ErrPasswordNotSet
	}
	if !crypto.VerifyPassword(input.CurrentPassword, user.PasswordHash.String) {
		return Session{}, ErrWrongPassword
	}
	hash, err := crypto.HashPassword(input.NewPassword)
	if err != nil {
		return Session{}, err
	}
	var updated dbgen.User
	err = s.rt.Pool().QueryRow(ctx, `
		UPDATE users
		SET password_hash = $2, updated_at = now()
		WHERE id = $1
		RETURNING id, email, username, display_name, password_hash, avatar_url, global_role, preferences, created_at, updated_at
	`, userID, hash).Scan(
		&updated.ID, &updated.Email, &updated.Username, &updated.DisplayName,
		&updated.PasswordHash, &updated.AvatarUrl, &updated.GlobalRole,
		&updated.Preferences, &updated.CreatedAt, &updated.UpdatedAt,
	)
	if err != nil {
		return Session{}, err
	}
	return s.issueSession(updated)
}

// UpdateAvatar 将新上传的头像存储键写入 users.avatar_url，并返回待清理的旧头像键。
func (s *Service) UpdateAvatar(ctx context.Context, userID uuid.UUID, storageKey string) (PublicUser, string, error) {
	if err := s.ensureReady(); err != nil {
		return PublicUser{}, "", err
	}
	if !reAvatarKey.MatchString(storageKey) {
		return PublicUser{}, "", ErrInvalidAvatar
	}
	return s.setAvatarURL(ctx, userID, pgtype.Text{String: BuildAvatarURL(userID, storageKey), Valid: true}, storageKey)
}

// ClearAvatar 清空当前用户头像，并返回待清理的旧头像键。
func (s *Service) ClearAvatar(ctx context.Context, userID uuid.UUID) (PublicUser, string, error) {
	if err := s.ensureReady(); err != nil {
		return PublicUser{}, "", err
	}
	return s.setAvatarURL(ctx, userID, pgtype.Text{}, "")
}

func (s *Service) setAvatarURL(ctx context.Context, userID uuid.UUID, next pgtype.Text, nextKey string) (PublicUser, string, error) {
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return PublicUser{}, "", err
	}
	defer tx.Rollback(ctx)

	var prevURL pgtype.Text
	if err := tx.QueryRow(ctx, `SELECT avatar_url FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&prevURL); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PublicUser{}, "", ErrUserNotFound
		}
		return PublicUser{}, "", err
	}

	var updated dbgen.User
	err = tx.QueryRow(ctx, `
		UPDATE users
		SET avatar_url = $2, updated_at = now()
		WHERE id = $1
		RETURNING id, email, username, display_name, password_hash, avatar_url, global_role, preferences, created_at, updated_at
	`, userID, next).Scan(
		&updated.ID, &updated.Email, &updated.Username, &updated.DisplayName,
		&updated.PasswordHash, &updated.AvatarUrl, &updated.GlobalRole,
		&updated.Preferences, &updated.CreatedAt, &updated.UpdatedAt,
	)
	if err != nil {
		return PublicUser{}, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return PublicUser{}, "", err
	}

	var oldKey string
	if prevURL.Valid {
		if k, ok := ExtractAvatarKey(userID, prevURL.String); ok && k != nextKey {
			oldKey = k
		}
	}
	return toPublicUser(updated), oldKey, nil
}

// GetAvatarKey 解析指定用户保存在数据库中的本地头像存储键。
func (s *Service) GetAvatarKey(ctx context.Context, userID uuid.UUID) (string, error) {
	if err := s.ensureReady(); err != nil {
		return "", err
	}
	var raw pgtype.Text
	err := s.rt.Pool().QueryRow(ctx, `SELECT avatar_url FROM users WHERE id = $1`, userID).Scan(&raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrAvatarNotFound
		}
		return "", err
	}
	if !raw.Valid {
		return "", ErrAvatarNotFound
	}
	key, ok := ExtractAvatarKey(userID, raw.String)
	if !ok {
		return "", ErrAvatarNotFound
	}
	return key, nil
}

// CreateInvite 由管理员签发一次性邀请码。
func (s *Service) CreateInvite(ctx context.Context, adminID uuid.UUID, role string, ttl time.Duration) (string, dbgen.UserInvite, error) {
	if err := s.ensureReady(); err != nil {
		return "", dbgen.UserInvite{}, err
	}
	role = strings.TrimSpace(role)
	if role == "" {
		role = "member"
	}
	if !IsValidInviteRole(role) {
		return "", dbgen.UserInvite{}, ErrInvalidInviteInput
	}
	if ttl == 0 {
		ttl = 7 * 24 * time.Hour
	}
	if err := ValidateInviteTTL(ttl); err != nil {
		return "", dbgen.UserInvite{}, err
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

// ListInvites 返回最近邀请记录及当前状态（不含令牌哈希或明文）。
func (s *Service) ListInvites(ctx context.Context) ([]InviteItem, error) {
	if err := s.ensureReady(); err != nil {
		return nil, err
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT i.id, i.token_prefix, i.role, i.created_by, c.display_name,
		       i.expires_at, i.consumed_at, i.consumed_by, u.display_name, i.created_at
		FROM user_invites i
		JOIN users c ON c.id = i.created_by
		LEFT JOIN users u ON u.id = i.consumed_by
		ORDER BY i.created_at DESC
		LIMIT 200
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now := time.Now()
	out := []InviteItem{}
	for rows.Next() {
		var (
			item         InviteItem
			expiresAt    pgtype.Timestamptz
			consumedAt   pgtype.Timestamptz
			consumedBy   pgtype.UUID
			consumerName pgtype.Text
			createdAt    pgtype.Timestamptz
		)
		if err := rows.Scan(
			&item.ID, &item.TokenPrefix, &item.Role, &item.CreatedBy, &item.CreatorName,
			&expiresAt, &consumedAt, &consumedBy, &consumerName, &createdAt,
		); err != nil {
			return nil, err
		}
		item.ExpiresAt = expiresAt.Time
		item.CreatedAt = createdAt.Time
		if consumedAt.Valid {
			t := consumedAt.Time
			item.ConsumedAt = &t
		}
		if consumedBy.Valid {
			id := uuid.UUID(consumedBy.Bytes)
			item.ConsumedBy = &id
		}
		if consumerName.Valid {
			name := consumerName.String
			item.ConsumerName = &name
		}
		item.Status = ComputeInviteStatus(item.ConsumedAt, item.ExpiresAt, now)
		out = append(out, item)
	}
	return out, rows.Err()
}

// DeleteInvite 撤销未消费的邀请记录。
func (s *Service) DeleteInvite(ctx context.Context, inviteID uuid.UUID) error {
	if err := s.ensureReady(); err != nil {
		return err
	}
	var consumedAt pgtype.Timestamptz
	err := s.rt.Pool().QueryRow(ctx, `SELECT consumed_at FROM user_invites WHERE id = $1`, inviteID).Scan(&consumedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInviteNotFound
		}
		return err
	}
	if consumedAt.Valid {
		return ErrInviteAlreadyConsumed
	}
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM user_invites WHERE id = $1 AND consumed_at IS NULL`, inviteID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrInviteAlreadyConsumed
	}
	return nil
}

// ListUsers 返回系统用户基础列表（不含密码与个人偏好）。
func (s *Service) ListUsers(ctx context.Context) ([]ManagedUser, error) {
	if err := s.ensureReady(); err != nil {
		return nil, err
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, email, username, display_name, global_role, created_at
		FROM users
		ORDER BY created_at ASC, username ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ManagedUser{}
	for rows.Next() {
		var (
			item      ManagedUser
			createdAt pgtype.Timestamptz
		)
		if err := rows.Scan(&item.ID, &item.Email, &item.Username, &item.DisplayName, &item.GlobalRole, &createdAt); err != nil {
			return nil, err
		}
		item.CreatedAt = createdAt.Time
		out = append(out, item)
	}
	return out, rows.Err()
}

// UpdateUser 由管理员修改用户显示名或全局角色，并保护最后一个管理员不被降级。
func (s *Service) UpdateUser(ctx context.Context, targetID uuid.UUID, input UpdateUserInput) (ManagedUser, error) {
	if err := s.ensureReady(); err != nil {
		return ManagedUser{}, err
	}
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return ManagedUser{}, err
	}
	defer tx.Rollback(ctx)

	var (
		current   ManagedUser
		createdAt pgtype.Timestamptz
	)
	err = tx.QueryRow(ctx, `
		SELECT id, email, username, display_name, global_role, created_at
		FROM users
		WHERE id = $1
		FOR UPDATE
	`, targetID).Scan(&current.ID, &current.Email, &current.Username, &current.DisplayName, &current.GlobalRole, &createdAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ManagedUser{}, ErrUserNotFound
		}
		return ManagedUser{}, err
	}
	current.CreatedAt = createdAt.Time

	var adminCount int64
	if current.GlobalRole == "admin" && input.GlobalRole != nil && strings.TrimSpace(*input.GlobalRole) != "admin" {
		// 锁定全部管理员行，避免并发请求同时降级最后两名管理员导致系统无管理员。
		rows, err := tx.Query(ctx, `SELECT id FROM users WHERE global_role = 'admin' FOR UPDATE`)
		if err != nil {
			return ManagedUser{}, err
		}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return ManagedUser{}, err
			}
			adminCount++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return ManagedUser{}, err
		}
	}

	nextRole, nextDisplayName, err := ValidateUserUpdate(current.GlobalRole, input, adminCount)
	if err != nil {
		return ManagedUser{}, err
	}
	if nextDisplayName != nil {
		current.DisplayName = *nextDisplayName
	}
	if nextRole != "" {
		current.GlobalRole = nextRole
	}

	var updatedCreatedAt pgtype.Timestamptz
	err = tx.QueryRow(ctx, `
		UPDATE users
		SET display_name = $2, global_role = $3, updated_at = now()
		WHERE id = $1
		RETURNING id, email, username, display_name, global_role, created_at
	`, targetID, current.DisplayName, current.GlobalRole).Scan(
		&current.ID, &current.Email, &current.Username, &current.DisplayName, &current.GlobalRole, &updatedCreatedAt,
	)
	if err != nil {
		return ManagedUser{}, err
	}
	current.CreatedAt = updatedCreatedAt.Time

	if err := tx.Commit(ctx); err != nil {
		return ManagedUser{}, err
	}
	return current, nil
}

// GetRegistrationStatus 返回受环境变量硬开关约束后的注册策略与锁定状态。
func (s *Service) GetRegistrationStatus(ctx context.Context) (mode string, locked bool, err error) {
	if s.cfg.DisableRegistration {
		return RegistrationModeDisabled, true, nil
	}
	if err := s.ensureReady(); err != nil {
		return RegistrationModeInviteOnly, false, nil
	}
	stored, err := s.loadStoredRegistrationMode(ctx)
	if err != nil {
		return "", false, err
	}
	return EffectiveRegistrationMode(stored, false), false, nil
}

// GetAuthSettings 返回系统注册策略详情（管理员）。
func (s *Service) GetAuthSettings(ctx context.Context) (AuthSettings, error) {
	if err := s.ensureReady(); err != nil {
		return AuthSettings{}, err
	}
	stored, err := s.loadStoredRegistrationMode(ctx)
	if err != nil {
		return AuthSettings{}, err
	}
	return AuthSettings{
		RegistrationMode: EffectiveRegistrationMode(stored, s.cfg.DisableRegistration),
		StoredMode:       stored,
		LockedByEnv:      s.cfg.DisableRegistration,
	}, nil
}

// UpdateAuthSettings 更新数据库中的注册策略；环境变量锁定时拒绝修改。
func (s *Service) UpdateAuthSettings(ctx context.Context, mode string) (AuthSettings, error) {
	if err := s.ensureReady(); err != nil {
		return AuthSettings{}, err
	}
	if s.cfg.DisableRegistration {
		return AuthSettings{}, ErrRegistrationLocked
	}
	normalized := strings.TrimSpace(mode)
	if !IsValidRegistrationMode(normalized) {
		return AuthSettings{}, ErrInvalidAuthSettings
	}
	payload, err := json.Marshal(map[string]string{"registration_mode": normalized})
	if err != nil {
		return AuthSettings{}, err
	}
	if _, err := s.rt.Pool().Exec(ctx, `
		INSERT INTO system_settings (key, value, updated_at)
		VALUES ($1, $2::jsonb, now())
		ON CONFLICT (key) DO UPDATE
		SET value = EXCLUDED.value, updated_at = now()
	`, authSettingsKey, payload); err != nil {
		return AuthSettings{}, err
	}
	return AuthSettings{
		RegistrationMode: normalized,
		StoredMode:       normalized,
		LockedByEnv:      false,
	}, nil
}

func (s *Service) loadStoredRegistrationMode(ctx context.Context) (string, error) {
	var raw []byte
	err := s.rt.Pool().QueryRow(ctx, `SELECT value FROM system_settings WHERE key = $1`, authSettingsKey).Scan(&raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RegistrationModeInviteOnly, nil
		}
		return "", err
	}
	var doc struct {
		RegistrationMode string `json:"registration_mode"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", err
	}
	mode := strings.TrimSpace(doc.RegistrationMode)
	if mode == "" {
		return RegistrationModeInviteOnly, nil
	}
	if !IsValidRegistrationMode(mode) {
		return "", fmt.Errorf("invalid stored registration_mode: %q", mode)
	}
	return mode, nil
}

// CreateUserByAdmin 由管理员直接创建用户及其独立个人私有空间。
func (s *Service) CreateUserByAdmin(ctx context.Context, input CreateUserInput) (ManagedUser, error) {
	if err := s.ensureReady(); err != nil {
		return ManagedUser{}, err
	}
	normalized, err := ValidateCreateUserInput(input)
	if err != nil {
		return ManagedUser{}, err
	}
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return ManagedUser{}, err
	}
	defer tx.Rollback(ctx)
	q := s.q().WithTx(tx)

	user, err := createUser(ctx, q, AdminInput{
		Email:       normalized.Email,
		Username:    normalized.Username,
		DisplayName: normalized.DisplayName,
		Password:    normalized.Password,
	}, normalized.GlobalRole)
	if err != nil {
		return ManagedUser{}, err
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
		if isUniqueViolation(err) {
			return ManagedUser{}, ErrPersonalSpaceConflict
		}
		return ManagedUser{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ManagedUser{}, err
	}
	return toManagedUser(user), nil
}

// RegisterInput 是邀请注册请求。
type RegisterInput struct {
	Invite      string `json:"invite"`
	Email       string `json:"email"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

// Register 依当前注册策略执行自由注册或邀请注册，并创建独立个人私有空间。
func (s *Service) Register(ctx context.Context, input RegisterInput) (Session, error) {
	if err := s.ensureReady(); err != nil {
		return Session{}, err
	}
	mode, _, err := s.GetRegistrationStatus(ctx)
	if err != nil {
		return Session{}, err
	}
	if mode == RegistrationModeDisabled {
		return Session{}, ErrRegistrationDisabled
	}
	inviteCode := strings.TrimSpace(input.Invite)
	if mode == RegistrationModeOpen && inviteCode == "" {
		return s.registerOpen(ctx, input)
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

	invite, err := q.GetInviteByHash(ctx, crypto.SHA256Hex(inviteCode))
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

func (s *Service) registerOpen(ctx context.Context, input RegisterInput) (Session, error) {
	// 自由注册固定赋予最低权限 viewer，忽略任何外部角色输入。
	normalized, err := ValidateCreateUserInput(CreateUserInput{
		Email:       input.Email,
		Username:    input.Username,
		DisplayName: input.DisplayName,
		Password:    input.Password,
		GlobalRole:  "viewer",
	})
	if err != nil {
		return Session{}, err
	}

	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback(ctx)
	q := s.q().WithTx(tx)

	user, err := createUser(ctx, q, AdminInput{
		Email:       normalized.Email,
		Username:    normalized.Username,
		DisplayName: normalized.DisplayName,
		Password:    normalized.Password,
	}, "viewer")
	if err != nil {
		return Session{}, err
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
		if isUniqueViolation(err) {
			return Session{}, ErrPersonalSpaceConflict
		}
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
		if isUniqueViolation(err) {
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

func toManagedUser(user dbgen.User) ManagedUser {
	return ManagedUser{
		ID:          user.ID,
		Email:       user.Email,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		GlobalRole:  user.GlobalRole,
		CreatedAt:   user.CreatedAt.Time,
	}
}

func toPublicUser(user dbgen.User) PublicUser {
	prefs := json.RawMessage(user.Preferences)
	if len(prefs) == 0 {
		prefs = json.RawMessage(`{}`)
	}
	var avatarURL *string
	if user.AvatarUrl.Valid && strings.TrimSpace(user.AvatarUrl.String) != "" {
		v := user.AvatarUrl.String
		avatarURL = &v
	}
	return PublicUser{
		ID:          user.ID,
		Email:       user.Email,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		AvatarURL:   avatarURL,
		GlobalRole:  user.GlobalRole,
		Preferences: prefs,
	}
}
