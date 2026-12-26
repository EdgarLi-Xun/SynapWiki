// Package auth 提供系统初始化、用户认证、JWT 令牌版本控制、邀请管理、个人资料与头像、管理员用户管理及注册策略等服务。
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
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	rt "github.com/synapwiki/synapwiki/server/internal/platform/runtime"
)

// 认证与用户管理领域哨兵错误定义。
var (
	// ErrAlreadyInitialized 表示系统已完成初始化，不能重复执行首次初始化。
	ErrAlreadyInitialized = errors.New("already initialized")
	// ErrNotInitialized 表示系统尚未初始化（用户表为空），暂不可登录。
	ErrNotInitialized = errors.New("not initialized")
	// ErrInvalidCredentials 表示账号不存在、密码错误或刷新令牌无效/已失效。
	ErrInvalidCredentials = errors.New("invalid credentials")
	// ErrInviteInvalid 表示邀请码不存在、已消费或已过期。
	ErrInviteInvalid = errors.New("invite invalid")
	// ErrInviteNotFound 表示按 ID 查询的邀请记录不存在。
	ErrInviteNotFound = errors.New("invite not found")
	// ErrInviteAlreadyConsumed 表示邀请记录已被使用，不能重复撤销。
	ErrInviteAlreadyConsumed = errors.New("invite already consumed")
	// ErrInvalidInviteInput 表示创建邀请时的角色或有效期参数不合法。
	ErrInvalidInviteInput = errors.New("invalid invite input")
	// ErrUserNotFound 表示目标用户不存在。
	ErrUserNotFound = errors.New("user not found")
	// ErrLastAdmin 表示试图降级系统最后一个管理员账号，被安全策略拒绝。
	ErrLastAdmin = errors.New("cannot demote last admin")
	// ErrInvalidUserInput 表示管理员更新用户时的参数为空或格式不合法。
	ErrInvalidUserInput = errors.New("invalid user input")
	// ErrInvalidProfile 表示用户自助更新资料时的字段为空或格式不合法。
	ErrInvalidProfile = errors.New("invalid profile input")
	// ErrInvalidPassword 表示密码为空、长度越界或新旧密码相同。
	ErrInvalidPassword = errors.New("invalid password input")
	// ErrWrongPassword 表示用户自助改密时提供的当前密码不匹配。
	ErrWrongPassword = errors.New("wrong current password")
	// ErrPasswordNotSet 表示目标账号尚未设置本地密码哈希。
	ErrPasswordNotSet = errors.New("password not set")
	// ErrAvatarNotFound 表示用户未设置本地头像或头像地址不符合规范。
	ErrAvatarNotFound = errors.New("avatar not found")
	// ErrInvalidAvatar 表示上传后的头像存储键格式非法。
	ErrInvalidAvatar = errors.New("invalid avatar")
	// ErrConflict 表示邮箱或用户名等唯一约束冲突。
	ErrConflict = errors.New("conflict")
	// ErrRuntimeNotReady 表示数据库运行时尚未就绪或查询实例未初始化。
	ErrRuntimeNotReady = errors.New("runtime not ready")
	// ErrRegistrationDisabled 表示当前系统注册策略为禁用状态。
	ErrRegistrationDisabled = errors.New("registration disabled")
	// ErrRegistrationLocked 表示注册策略已被环境变量强制锁定为禁用。
	ErrRegistrationLocked = errors.New("registration locked by env")
	// ErrInvalidAuthSettings 表示管理员提交的注册策略取值不合法。
	ErrInvalidAuthSettings = errors.New("invalid auth settings")
	// ErrInvalidCreateUser 表示管理员直接创建用户的请求字段校验失败。
	ErrInvalidCreateUser = errors.New("invalid create user input")
	// ErrPersonalSpaceConflict 表示为用户创建默认个人空间时发生 slug 唯一冲突。
	ErrPersonalSpaceConflict = errors.New("personal space slug conflict")
)

// 认证策略与字段约束常量定义。
const (
	// MaxInviteTTL 为邀请码允许的最大有效期（30 天）。
	MaxInviteTTL = 30 * 24 * time.Hour
	// MaxAvatarBytes 为头像文件允许的最大字节数（2 MiB）。
	MaxAvatarBytes = 2 << 20
	// MaxPasswordBytes 为密码允许的最大字节数（128 字节）。
	MaxPasswordBytes = 128
	// RegistrationModeInviteOnly 表示仅允许凭有效邀请码注册。
	RegistrationModeInviteOnly = "invite_only"
	// RegistrationModeDisabled 表示关闭所有新用户注册。
	RegistrationModeDisabled = "disabled"
	// RegistrationModeOpen 表示允许无邀请码自由注册（默认赋予 viewer 角色）。
	RegistrationModeOpen = "open"
	// authSettingsKey 为认证策略在 system_settings 表中的配置键名。
	authSettingsKey = "auth"
)

// 格式校验用预编译正则表达式。
var (
	// reUsername 校验用户名：仅允许字母、数字、点、下划线和连字符，长度 3 到 64。
	reUsername = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,64}$`)
	// reAvatarKey 校验本地头像存储键：小写 UUID v4 格式加上 png/jpg/gif/webp 扩展名。
	reAvatarKey = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.(png|jpg|gif|webp)$`)
)

// ManagedUser 是管理员用户管理接口返回的基础用户信息（不含密码与偏好）。
type ManagedUser struct {
	// ID 为用户唯一标识 UUID。
	ID uuid.UUID `json:"id"`
	// Email 为用户电子邮箱。
	Email string `json:"email"`
	// Username 为用户登录名。
	Username string `json:"username"`
	// DisplayName 为用户展示名称。
	DisplayName string `json:"display_name"`
	// GlobalRole 为用户全局角色（admin / member / viewer）。
	GlobalRole string `json:"global_role"`
	// CreatedAt 为用户账号创建时间。
	CreatedAt time.Time `json:"created_at"`
}

// UpdateUserInput 是管理员更新用户基础信息或角色的请求。
type UpdateUserInput struct {
	// DisplayName 为待更新的用户展示名，nil 表示不修改。
	DisplayName *string `json:"display_name"`
	// GlobalRole 为待更新的全局角色（admin / member / viewer），nil 表示不修改。
	GlobalRole *string `json:"global_role"`
}

// CreateUserInput 是管理员直接创建用户的请求。
type CreateUserInput struct {
	// Email 为新用户电子邮箱。
	Email string `json:"email"`
	// Username 为新用户登录名。
	Username string `json:"username"`
	// DisplayName 为新用户展示名称。
	DisplayName string `json:"display_name"`
	// Password 为新用户初始明文密码（8 至 MaxPasswordBytes 字节）。
	Password string `json:"password"`
	// GlobalRole 为新用户全局角色（admin / member / viewer），留空默认 member。
	GlobalRole string `json:"global_role"`
}

// AuthSettings 描述系统注册策略及其来源状态。
type AuthSettings struct {
	// RegistrationMode 为经环境变量硬开关约束后的实际生效策略（invite_only / disabled / open）。
	RegistrationMode string `json:"registration_mode"`
	// StoredMode 为数据库 system_settings 表中存储的原始注册策略。
	StoredMode string `json:"stored_mode"`
	// LockedByEnv 指示是否被环境变量 DisableRegistration 强制锁定为禁用。
	LockedByEnv bool `json:"locked_by_env"`
}

// IsValidRegistrationMode 校验注册策略取值。
func IsValidRegistrationMode(mode string) bool {
	// 仅允许 invite_only、disabled、open 三种合法策略值。
	return mode == RegistrationModeInviteOnly || mode == RegistrationModeDisabled || mode == RegistrationModeOpen
}

// EffectiveRegistrationMode 计算受环境变量硬开关约束后的实际注册策略。
func EffectiveRegistrationMode(storedMode string, envDisabled bool) string {
	// 环境变量禁用开关优先级最高，直接返回 disabled。
	if envDisabled {
		return RegistrationModeDisabled
	}
	// 数据库已明确配置为 disabled 或 open 时沿用存储值。
	if storedMode == RegistrationModeDisabled || storedMode == RegistrationModeOpen {
		return storedMode
	}
	// 其他情况（含空值或 invite_only）默认回退为仅邀请注册。
	return RegistrationModeInviteOnly
}

// ValidateCreateUserInput 校验管理员直接创建用户的字段并规范化取值。
func ValidateCreateUserInput(input CreateUserInput) (CreateUserInput, error) {
	// 提取待校验的邮箱、用户名与展示名，以便构造指针传给复用校验函数。
	email := input.Email
	username := input.Username
	displayName := input.DisplayName
	// 复用自助资料校验函数完成三项基础字段的去空白与格式检查。
	normName, normUsername, normEmail, err := ValidateProfileUpdate(UpdateProfileInput{
		DisplayName: &displayName,
		Username:    &username,
		Email:       &email,
	})
	// 任一字段校验失败或规范化结果缺失时统一返回 ErrInvalidCreateUser。
	if err != nil || normName == nil || normUsername == nil || normEmail == nil {
		return CreateUserInput{}, ErrInvalidCreateUser
	}
	// 校验初始密码字节长度必须在 [8, MaxPasswordBytes] 范围内。
	if len(input.Password) < 8 || len(input.Password) > MaxPasswordBytes {
		return CreateUserInput{}, ErrInvalidCreateUser
	}
	// 去除全局角色首尾空白；为空时默认赋予 member 角色。
	role := strings.TrimSpace(input.GlobalRole)
	if role == "" {
		role = "member"
	}
	// 校验最终角色是否属于合法全局角色集合。
	if !IsValidGlobalRole(role) {
		return CreateUserInput{}, ErrInvalidCreateUser
	}
	// 返回规范化后的创建用户参数，密码保持原值不做 trim。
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
	// ID 为邀请记录唯一标识 UUID。
	ID uuid.UUID `json:"id"`
	// TokenPrefix 为邀请码明文前 8 位前缀，用于管理界面识别但不暴露完整令牌。
	TokenPrefix string `json:"token_prefix"`
	// Role 为被邀请人注册后获得的默认全局角色（member / viewer）。
	Role string `json:"role"`
	// CreatedBy 为签发该邀请码的管理员用户 ID。
	CreatedBy uuid.UUID `json:"created_by"`
	// CreatorName 为签发该邀请码的管理员展示名。
	CreatorName string `json:"creator_name"`
	// ExpiresAt 为邀请码过期时间。
	ExpiresAt time.Time `json:"expires_at"`
	// ConsumedAt 为邀请码消费时间，未消费时为 nil。
	ConsumedAt *time.Time `json:"consumed_at"`
	// ConsumedBy 为消费该邀请码的用户 ID，未消费时为 nil。
	ConsumedBy *uuid.UUID `json:"consumed_by"`
	// ConsumerName 为消费该邀请码的用户展示名，未消费时为 nil。
	ConsumerName *string `json:"consumer_name"`
	// Status 为计算得出的邀请状态（consumed / expired / active）。
	Status string `json:"status"`
	// CreatedAt 为邀请记录创建时间。
	CreatedAt time.Time `json:"created_at"`
}

// IsValidGlobalRole 校验全局角色取值。
func IsValidGlobalRole(role string) bool {
	// 仅允许 admin、member、viewer 三种全局角色。
	return role == "admin" || role == "member" || role == "viewer"
}

// IsValidInviteRole 校验邀请默认角色取值。
func IsValidInviteRole(role string) bool {
	// 邀请码仅允许签发 member 或 viewer，禁止通过邀请直接创建 admin。
	return role == "member" || role == "viewer"
}

// ValidateInviteTTL 校验邀请有效期范围（0 < ttl <= 30 天）。
func ValidateInviteTTL(ttl time.Duration) error {
	// 拒绝非正数或超过最大允许时长 MaxInviteTTL 的有效期。
	if ttl <= 0 || ttl > MaxInviteTTL {
		return ErrInvalidInviteInput
	}
	// 校验通过返回 nil。
	return nil
}

// ComputeInviteStatus 计算邀请状态：consumed / expired / active。
func ComputeInviteStatus(consumedAt *time.Time, expiresAt, now time.Time) string {
	// 已被消费的邀请优先级最高，直接返回 consumed。
	if consumedAt != nil {
		return "consumed"
	}
	// 过期时间不晚于当前时间时视为已过期。
	if !expiresAt.After(now) {
		return "expired"
	}
	// 未消费且未过期时为可用状态。
	return "active"
}

// ValidateUserUpdate 校验管理员修改用户显示名与全局角色的边界条件。
func ValidateUserUpdate(currentRole string, input UpdateUserInput, adminCount int64) (nextRole string, nextDisplayName *string, err error) {
	// 显示名与角色都未提供时视为无效更新请求。
	if input.DisplayName == nil && input.GlobalRole == nil {
		return "", nil, ErrInvalidUserInput
	}
	// 若提供了显示名，则去除首尾空白并校验非空且字符数不超过 80 个 Rune。
	if input.DisplayName != nil {
		trimmed := strings.TrimSpace(*input.DisplayName)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > 80 {
			return "", nil, ErrInvalidUserInput
		}
		// 仅在校验通过后回填规范化的显示名指针。
		nextDisplayName = &trimmed
	}
	// 若提供了全局角色，则去除首尾空白并校验取值合法性。
	if input.GlobalRole != nil {
		role := strings.TrimSpace(*input.GlobalRole)
		if !IsValidGlobalRole(role) {
			return "", nil, ErrInvalidUserInput
		}
		// 保护系统至少保留一名管理员，禁止将最后一名管理员降级。
		if currentRole == "admin" && role != "admin" && adminCount <= 1 {
			return "", nil, ErrLastAdmin
		}
		// 记录校验通过的目标角色。
		nextRole = role
	}
	// 返回规范化后的目标角色与显示名指针。
	return nextRole, nextDisplayName, nil
}

// tvCacheEntry 保存单个用户的 token_version 内存缓存条目。
type tvCacheEntry struct {
	// version 为缓存的令牌版本号。
	version int
	// expiresAt 为缓存条目过期时间点。
	expiresAt time.Time
}

// Service 处理初始化、登录、邀请与个人偏好。
type Service struct {
	// rt 为运行期资源管理器，提供数据库连接池与 sqlc 查询句柄。
	rt *rt.Runtime
	// cfg 为应用配置（包含 JWT 密钥、令牌 TTL、加密密钥与注册禁用开关等）。
	cfg config.Config
	// tvMu 为保护 tvCache 的读写锁。
	tvMu sync.RWMutex
	// tvCache 为 userID 到 token_version 缓存条目的内存映射。
	tvCache map[uuid.UUID]tvCacheEntry
	// tvOverride 仅用于单元测试替代数据库查询 token_version 的钩子函数，生产环境为 nil。
	tvOverride func(ctx context.Context, userID uuid.UUID) (int, error)
}

// SetTokenVersionLookupForTest 仅在无真实数据库的单元测试中覆盖 token_version 查询。
func (s *Service) SetTokenVersionLookupForTest(fn func(ctx context.Context, userID uuid.UUID) (int, error)) {
	// 注入测试替身函数覆盖默认的数据库查询与缓存路径。
	s.tvOverride = fn
}

// NewService 创建认证服务。
func NewService(runtime *rt.Runtime, cfg config.Config) *Service {
	// 构造并返回绑定运行时资源与应用配置的 Service 实例。
	return &Service{rt: runtime, cfg: cfg}
}

// q 返回 sqlc 生成的数据库查询对象。
func (s *Service) q() *dbgen.Queries {
	// 代理读取运行时持有的 Queries 实例。
	return s.rt.Queries()
}

// ensureReady 检查运行时、就绪状态与查询对象是否均已初始化。
func (s *Service) ensureReady() error {
	// 任一依赖未就绪时返回 ErrRuntimeNotReady 阻止后续数据库调用。
	if s.rt == nil || !s.rt.IsReady() || s.rt.Queries() == nil {
		return ErrRuntimeNotReady
	}
	// 运行时就绪返回 nil。
	return nil
}

// PublicUser 是对外返回的用户信息。
type PublicUser struct {
	// ID 为用户唯一标识 UUID。
	ID uuid.UUID `json:"id"`
	// Email 为用户电子邮箱。
	Email string `json:"email"`
	// Username 为用户登录名。
	Username string `json:"username"`
	// DisplayName 为用户展示名称。
	DisplayName string `json:"display_name"`
	// AvatarURL 为鉴权头像读取路径（含防缓存参数），未设置时为 nil。
	AvatarURL *string `json:"avatar_url"`
	// GlobalRole 为用户全局角色（admin / member / viewer）。
	GlobalRole string `json:"global_role"`
	// Preferences 为用户个人偏好 JSON 对象，空值时规范化为 {}。
	Preferences json.RawMessage `json:"preferences"`
}

// UpdateProfileInput 是当前用户自助更新基础信息的请求。
type UpdateProfileInput struct {
	// DisplayName 为待更新的展示名称，nil 表示不修改。
	DisplayName *string `json:"display_name"`
	// Username 为待更新的登录名，nil 表示不修改。
	Username *string `json:"username"`
	// Email 为待更新的电子邮箱，nil 表示不修改。
	Email *string `json:"email"`
}

// ChangePasswordInput 是当前用户自助修改密码的请求。
type ChangePasswordInput struct {
	// CurrentPassword 为用于身份确认的当前明文密码。
	CurrentPassword string `json:"current_password"`
	// NewPassword 为待设置的新明文密码（8 至 MaxPasswordBytes 字节，且不能与当前密码相同）。
	NewPassword string `json:"new_password"`
}

// ValidateProfileUpdate 校验当前用户自助修改的基础信息字段。
func ValidateProfileUpdate(input UpdateProfileInput) (displayName, username, email *string, err error) {
	// 三项字段均为空时拒绝无意义的空更新请求。
	if input.DisplayName == nil && input.Username == nil && input.Email == nil {
		return nil, nil, nil, ErrInvalidProfile
	}
	// 若传入展示名，去除首尾空白并校验非空且字符数不超过 80 个 Rune。
	if input.DisplayName != nil {
		trimmed := strings.TrimSpace(*input.DisplayName)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > 80 {
			return nil, nil, nil, ErrInvalidProfile
		}
		// 保存去空白后的展示名。
		displayName = &trimmed
	}
	// 若传入用户名，去除首尾空白并按正则校验字符集与长度。
	if input.Username != nil {
		trimmed := strings.TrimSpace(*input.Username)
		if !reUsername.MatchString(trimmed) {
			return nil, nil, nil, ErrInvalidProfile
		}
		// 保存去空白后的用户名。
		username = &trimmed
	}
	// 若传入邮箱，去除首尾空白并校验长度与 RFC 5322 纯地址格式。
	if input.Email != nil {
		trimmed := strings.TrimSpace(*input.Email)
		// 遵循 RFC 5321 邮箱总长度上限 254 字节。
		if trimmed == "" || len(trimmed) > 254 {
			return nil, nil, nil, ErrInvalidProfile
		}
		// 解析地址并要求无显示名前缀且包含 @ 符号。
		addr, parseErr := mail.ParseAddress(trimmed)
		if parseErr != nil || addr.Address != trimmed || !strings.Contains(addr.Address, "@") {
			return nil, nil, nil, ErrInvalidProfile
		}
		// 保存校验通过后的邮箱地址。
		email = &trimmed
	}
	// 返回各规范化字段指针。
	return displayName, username, email, nil
}

// ValidatePasswordChange 校验修改密码的边界条件。
func ValidatePasswordChange(currentPassword, newPassword string) error {
	// 当前密码不能为空。
	if currentPassword == "" {
		return ErrInvalidPassword
	}
	// 新密码字节长度必须在 [8, MaxPasswordBytes] 范围内。
	if len(newPassword) < 8 || len(newPassword) > MaxPasswordBytes {
		return ErrInvalidPassword
	}
	// 禁止新密码与当前密码完全一致。
	if newPassword == currentPassword {
		return ErrInvalidPassword
	}
	// 校验通过返回 nil。
	return nil
}

// BuildAvatarURL 生成指向鉴权头像读取接口的地址，附带存储键用于防缓存。
func BuildAvatarURL(userID uuid.UUID, storageKey string) string {
	// 拼接相对路径并使用查询参数 v 携带存储键作为缓存破坏标识。
	return "/api/v1/users/" + userID.String() + "/avatar?v=" + storageKey
}

// ExtractAvatarKey 从用户数据库保存的 avatar_url 解析本地存储键，并严格校验归属与格式。
func ExtractAvatarKey(userID uuid.UUID, rawURL string) (string, bool) {
	// 去除首尾空白，空字符串视为无本地头像。
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false
	}
	// 解析 URL 并拒绝包含 scheme 或 host 的外部绝对地址。
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return "", false
	}
	// 严格校验路径必须归属于指定 userID 的头像端点。
	expectedPath := "/api/v1/users/" + userID.String() + "/avatar"
	if parsed.Path != expectedPath {
		return "", false
	}
	// 读取查询参数 v 并校验其满足本地头像存储键正则。
	key := parsed.Query().Get("v")
	if !reAvatarKey.MatchString(key) {
		return "", false
	}
	// 校验全部通过，返回存储键与成功标记。
	return key, true
}

// isUniqueViolation 判断错误是否由数据库唯一约束冲突（PostgreSQL 23505）引起。
func isUniqueViolation(err error) bool {
	// 空错误直接返回 false。
	if err == nil {
		return false
	}
	// 优先识别 PostgreSQL 驱动错误码 23505（unique_violation）。
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return true
	}
	// 回退匹配错误文本中的 duplicate 或 unique 关键字以兼容包装错误。
	msg := err.Error()
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique")
}

// SetupInitInput 是首次初始化请求。
type SetupInitInput struct {
	// Admin 为待创建的初始管理员账号信息。
	Admin AdminInput  `json:"admin"`
	// Space 为待创建的默认个人空间信息。
	Space SpaceInput  `json:"space"`
	// Model 为初始化时可选创建的默认 AI 模型配置，为 nil 时跳过创建。
	Model *ModelInput `json:"model"`
}

// AdminInput 是管理员账号字段。
type AdminInput struct {
	// Email 为管理员电子邮箱。
	Email       string `json:"email"`
	// Username 为管理员登录名。
	Username    string `json:"username"`
	// DisplayName 为管理员展示名称。
	DisplayName string `json:"display_name"`
	// Password 为管理员初始明文密码（至少 8 字节）。
	Password    string `json:"password"`
}

// SpaceInput 是默认个人空间字段。
type SpaceInput struct {
	// Name 为默认个人空间展示名称，留空时默认 "个人空间"。
	Name string `json:"name"`
	// Slug 为默认个人空间唯一标识 slug，留空时默认 "personal-<username>"。
	Slug string `json:"slug"`
}

// ModelInput 是初始化时可选的模型配置。
type ModelInput struct {
	// Name 为模型配置显示名称，为空时跳过初始化模型创建。
	Name            string   `json:"name"`
	// ModelTypes 为模型能力类型列表（如 chat、embedding 等）。
	ModelTypes      []string `json:"model_types"`
	// ModelType 为兼容旧版的单模型类型字段，仅在 ModelTypes 为空时使用。
	ModelType       string   `json:"model_type"`
	// Provider 为模型供应商标识。
	Provider        string   `json:"provider"`
	// BaseURL 为模型服务基础 API 地址。
	BaseURL         string   `json:"base_url"`
	// ModelIdentifier 为供应商侧的具体模型标识名。
	ModelIdentifier string   `json:"model_identifier"`
	// APIKey 为模型访问密钥明文，落库前经 AES-GCM 加密。
	APIKey          string   `json:"api_key"`
	// EmbeddingDim 为向量模型的维度，非向量模型时为 nil。
	EmbeddingDim    *int32   `json:"embedding_dim"`
	// IsLocal 标识该模型是否为本地部署模型。
	IsLocal         bool     `json:"is_local"`
}

// Session 是登录成功后的令牌与用户。
type Session struct {
	// User 为对外安全裁剪后的当前用户信息。
	User         PublicUser
	// AccessToken 为签发的访问令牌 JWT。
	AccessToken  string
	// RefreshToken 为签发的刷新令牌 JWT。
	RefreshToken string
}

// Initialized 查询系统是否已有用户。
func (s *Service) Initialized(ctx context.Context) (bool, error) {
	// 运行时尚未就绪时视作未初始化且不向上抛错。
	if err := s.ensureReady(); err != nil {
		return false, nil
	}
	// 查询用户总数，存在至少一条用户记录即认为系统已完成初始化。
	count, err := s.q().CountUsers(ctx)
	return count > 0, err
}

// SetupInit 在空库上创建管理员、个人空间和可选模型。
func (s *Service) SetupInit(ctx context.Context, input SetupInitInput) (Session, error) {
	// 确认数据库连接池与查询对象已就绪。
	if err := s.ensureReady(); err != nil {
		return Session{}, err
	}
	// 校验初始管理员账号必填字段与密码最小长度。
	if err := validateAdmin(input.Admin); err != nil {
		return Session{}, err
	}
	// 规范化默认空间名称，为空时回退为 "个人空间"。
	spaceName := strings.TrimSpace(input.Space.Name)
	if spaceName == "" {
		spaceName = "个人空间"
	}
	// 规范化默认空间 slug，为空时按管理员用户名拼接前缀。
	spaceSlug := strings.TrimSpace(input.Space.Slug)
	if spaceSlug == "" {
		spaceSlug = "personal-" + input.Admin.Username
	}

	// 开启事务保证管理员、个人空间与可选模型原子写入。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Session{}, err
	}
	// 确保异常路径自动回滚未提交事务。
	defer tx.Rollback(ctx)
	// 绑定当前事务生成 sqlc 查询句柄。
	q := s.q().WithTx(tx)

	// 在事务内检查用户数，防止并发重复初始化。
	count, err := q.CountUsers(ctx)
	if err != nil {
		return Session{}, err
	}
	// 若已有用户则拒绝再次初始化。
	if count > 0 {
		return Session{}, ErrAlreadyInitialized
	}

	// 创建初始 admin 角色用户。
	user, err := createUser(ctx, q, input.Admin, "admin")
	if err != nil {
		return Session{}, err
	}
	// 为该管理员创建私有默认个人空间（tech_doc 视图）。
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
	// 若用户填写了初始模型名称，则在同一事务内加密并写入 AI 模型配置。
	if input.Model != nil && strings.TrimSpace(input.Model.Name) != "" {
		if err := s.createModel(ctx, tx, *input.Model); err != nil {
			return Session{}, err
		}
	}
	// 提交事务完成初始化落库。
	if err := tx.Commit(ctx); err != nil {
		return Session{}, err
	}
	// 读取数据库中的 token_version 并签发访问与刷新令牌。
	return s.issueSessionWithDBVersion(ctx, user)
}

// Login 校验用户名或邮箱与密码。
func (s *Service) Login(ctx context.Context, login, password string) (Session, error) {
	// 先确认系统已完成初始化。
	initialized, err := s.Initialized(ctx)
	if err != nil {
		return Session{}, err
	}
	// 未初始化时返回 ErrNotInitialized 引导前端进入初始化流程。
	if !initialized {
		return Session{}, ErrNotInitialized
	}
	// 去除登录账号首尾空白，并按用户名或邮箱查询用户。
	user, err := s.q().GetUserByLogin(ctx, strings.TrimSpace(login))
	if err != nil {
		// 查无此人统一返回 ErrInvalidCredentials 避免账号枚举。
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrInvalidCredentials
		}
		// 其他数据库错误原样上抛。
		return Session{}, err
	}
	// 校验用户存在密码哈希且明文密码校验通过，失败统一返回 ErrInvalidCredentials。
	if !user.PasswordHash.Valid || !crypto.VerifyPassword(password, user.PasswordHash.String) {
		return Session{}, ErrInvalidCredentials
	}
	// 凭据校验通过后读取最新 token_version 并签发会话。
	return s.issueSessionWithDBVersion(ctx, user)
}

// Refresh 使用刷新令牌签发新会话，并校验服务端 token_version。
func (s *Service) Refresh(ctx context.Context, refreshToken string) (Session, error) {
	// 使用 JWT 密钥解析并校验刷新令牌签名、有效期与令牌类型。
	claims, err := ParseToken(s.cfg.JWTSecret, refreshToken, TokenTypeRefresh)
	if err != nil {
		return Session{}, ErrInvalidCredentials
	}
	// 解析令牌主题字段中的用户 UUID。
	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return Session{}, ErrInvalidCredentials
	}
	// 获取服务端当前 token_version 并比对，防止已吊销的旧令牌继续续期。
	currentTV, err := s.TokenVersion(ctx, userID)
	if err != nil || currentTV != claims.TokenVersion {
		return Session{}, ErrInvalidCredentials
	}
	// 从数据库加载用户最新资料与角色（避免续期沿用过期角色）。
	user, err := s.q().GetUserByID(ctx, userID)
	if err != nil {
		return Session{}, ErrInvalidCredentials
	}
	// 基于已核验的 currentTV 签发新一对访问与刷新令牌。
	return s.issueSessionWithVersion(user, currentTV)
}

// TokenVersion 查询用户当前 token_version（10 秒内存缓存，失效操作会立即清除）。
func (s *Service) TokenVersion(ctx context.Context, userID uuid.UUID) (int, error) {
	// 单元测试注入了查询替身时优先走测试钩子。
	if s.tvOverride != nil {
		return s.tvOverride(ctx, userID)
	}
	// 记录当前时间用于缓存过期判定。
	now := time.Now()
	// 加读锁查询内存缓存，命中且未过期时立即返回。
	s.tvMu.RLock()
	if entry, ok := s.tvCache[userID]; ok && now.Before(entry.expiresAt) {
		s.tvMu.RUnlock()
		return entry.version, nil
	}
	// 未命中或已过期时释放读锁，避免持锁进行数据库 IO。
	s.tvMu.RUnlock()

	// 确保数据库运行时已就绪。
	if err := s.ensureReady(); err != nil {
		return 0, err
	}
	// 直接从 users 表读取该用户最新的 token_version。
	var tv int
	if err := s.rt.Pool().QueryRow(ctx, `SELECT token_version FROM users WHERE id = $1`, userID).Scan(&tv); err != nil {
		return 0, err
	}
	// 回写内存缓存并设置 10 秒 TTL。
	s.setCachedTokenVersion(userID, tv, now)
	return tv, nil
}

// BumpTokenVersion 递增用户 token_version，令该用户已签发的所有旧 JWT 立即失效。
func (s *Service) BumpTokenVersion(ctx context.Context, userID uuid.UUID) (int, error) {
	// 确保数据库连接池已就绪。
	if err := s.ensureReady(); err != nil {
		return 0, err
	}
	// 原子递增用户 token_version 并刷新 updated_at，同时返回新版本号。
	var tv int
	err := s.rt.Pool().QueryRow(ctx, `
		UPDATE users
		SET token_version = token_version + 1, updated_at = now()
		WHERE id = $1
		RETURNING token_version
	`, userID).Scan(&tv)
	if err != nil {
		// 目标用户不存在时映射为领域错误 ErrUserNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrUserNotFound
		}
		// 其他数据库错误直接上抛。
		return 0, err
	}
	// 立即覆盖本地缓存为新版本号，使旧令牌即刻失效。
	s.setCachedTokenVersion(userID, tv, time.Now())
	return tv, nil
}

// setCachedTokenVersion 线程安全地写入或刷新用户 token_version 内存缓存。
func (s *Service) setCachedTokenVersion(userID uuid.UUID, version int, now time.Time) {
	// 加写锁并在函数返回时释放。
	s.tvMu.Lock()
	defer s.tvMu.Unlock()
	// 缓存未初始化或条目超过 2048 上限时整表重建，防止内存无限增长。
	if s.tvCache == nil || len(s.tvCache) > 2048 {
		s.tvCache = make(map[uuid.UUID]tvCacheEntry)
	}
	// 写入新版本号与 10 秒后的过期时间。
	s.tvCache[userID] = tvCacheEntry{version: version, expiresAt: now.Add(10 * time.Second)}
}

// Me 返回当前用户。
func (s *Service) Me(ctx context.Context, userID uuid.UUID) (PublicUser, error) {
	// 检查运行时与查询句柄是否就绪。
	if err := s.ensureReady(); err != nil {
		return PublicUser{}, err
	}
	// 按用户 ID 读取完整记录。
	user, err := s.q().GetUserByID(ctx, userID)
	if err != nil {
		return PublicUser{}, err
	}
	// 转换为对外安全的 PublicUser 结构并返回。
	return toPublicUser(user), nil
}

// UpdatePreferences 按顶层 key 合并写入用户偏好，避免覆盖其他模块设置。
func (s *Service) UpdatePreferences(ctx context.Context, userID uuid.UUID, preferences json.RawMessage) (PublicUser, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return PublicUser{}, err
	}
	// 空请求体回退为空 JSON 对象，保证后续反序列化安全。
	if len(preferences) == 0 {
		preferences = []byte(`{}`)
	}
	// 校验传入内容必须是合法 JSON 语法。
	if !json.Valid(preferences) {
		return PublicUser{}, fmt.Errorf("invalid preferences")
	}
	// 反序列化为顶层键值映射，拒绝数组、标量等非对象输入。
	var patch map[string]json.RawMessage
	if err := json.Unmarshal(preferences, &patch); err != nil {
		return PublicUser{}, fmt.Errorf("invalid preferences object")
	}
	// 读取用户现有偏好记录。
	current, err := s.q().GetUserByID(ctx, userID)
	if err != nil {
		return PublicUser{}, err
	}
	// 初始化合并容器并尽量解析原有偏好（旧数据异常时忽略解析错误并安全覆盖）。
	merged := map[string]json.RawMessage{}
	if len(current.Preferences) > 0 {
		_ = json.Unmarshal(current.Preferences, &merged)
	}
	// 按顶层 key 覆盖或新增偏好项，保留未提及的其他模块键。
	for k, v := range patch {
		merged[k] = v
	}
	// 重新编码合并后的偏好对象为 JSON 字节。
	raw, err := json.Marshal(merged)
	if err != nil {
		return PublicUser{}, err
	}
	// 写回数据库并获取更新后的用户记录。
	user, err := s.q().UpdateUserPreferences(ctx, dbgen.UpdateUserPreferencesParams{
		ID:          userID,
		Preferences: raw,
	})
	if err != nil {
		return PublicUser{}, err
	}
	// 返回裁剪后的 PublicUser。
	return toPublicUser(user), nil
}

// UpdateProfile 更新当前用户基础信息（display_name / username / email）。
func (s *Service) UpdateProfile(ctx context.Context, userID uuid.UUID, input UpdateProfileInput) (PublicUser, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return PublicUser{}, err
	}
	// 校验并规范化待更新字段。
	displayName, username, email, err := ValidateProfileUpdate(input)
	if err != nil {
		return PublicUser{}, err
	}
	// 开启事务配合行锁执行部分字段合并更新。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return PublicUser{}, err
	}
	// 保证失败或提前返回时回滚事务。
	defer tx.Rollback(ctx)

	// 锁定目标用户行并读取当前值，防止并发修改丢失更新。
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
		// 未找到用户时返回 ErrUserNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return PublicUser{}, ErrUserNotFound
		}
		// 其他查询错误原样返回。
		return PublicUser{}, err
	}
	// 仅对请求中显式传入的非 nil 字段进行覆盖。
	if displayName != nil {
		current.DisplayName = *displayName
	}
	if username != nil {
		current.Username = *username
	}
	if email != nil {
		current.Email = *email
	}

	// 回写更新后的展示名、用户名与邮箱，并刷新 updated_at 返回最新行。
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
		// 邮箱或用户名触发唯一约束冲突时映射为 ErrConflict。
		if isUniqueViolation(err) {
			return PublicUser{}, ErrConflict
		}
		// 其他更新错误原样返回。
		return PublicUser{}, err
	}
	// 提交事务使修改生效。
	if err := tx.Commit(ctx); err != nil {
		return PublicUser{}, err
	}
	// 转换为 PublicUser 返回。
	return toPublicUser(updated), nil
}

// ChangePassword 校验当前密码后更新为新密码，并重新签发会话。
func (s *Service) ChangePassword(ctx context.Context, userID uuid.UUID, input ChangePasswordInput) (Session, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return Session{}, err
	}
	// 校验当前密码非空、新密码长度合法且不同于当前密码。
	if err := ValidatePasswordChange(input.CurrentPassword, input.NewPassword); err != nil {
		return Session{}, err
	}
	// 读取目标用户以校验现有密码哈希。
	user, err := s.q().GetUserByID(ctx, userID)
	if err != nil {
		// 用户不存在时返回 ErrUserNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrUserNotFound
		}
		// 其他查询错误原样上抛。
		return Session{}, err
	}
	// 账号没有本地密码哈希时禁止自助改密。
	if !user.PasswordHash.Valid || strings.TrimSpace(user.PasswordHash.String) == "" {
		return Session{}, ErrPasswordNotSet
	}
	// 验证提交的当前密码与库中哈希是否匹配。
	if !crypto.VerifyPassword(input.CurrentPassword, user.PasswordHash.String) {
		return Session{}, ErrWrongPassword
	}
	// 使用安全哈希算法生成新密码哈希。
	hash, err := crypto.HashPassword(input.NewPassword)
	if err != nil {
		return Session{}, err
	}
	// 更新密码哈希并原子递增 token_version，令旧设备上所有会话立即失效。
	var (
		updated dbgen.User
		nextTV  int
	)
	err = s.rt.Pool().QueryRow(ctx, `
		UPDATE users
		SET password_hash = $2, token_version = token_version + 1, updated_at = now()
		WHERE id = $1
		RETURNING id, email, username, display_name, password_hash, avatar_url, global_role, preferences, created_at, updated_at, token_version
	`, userID, hash).Scan(
		&updated.ID, &updated.Email, &updated.Username, &updated.DisplayName,
		&updated.PasswordHash, &updated.AvatarUrl, &updated.GlobalRole,
		&updated.Preferences, &updated.CreatedAt, &updated.UpdatedAt, &nextTV,
	)
	if err != nil {
		return Session{}, err
	}
	// 立即更新本地 token_version 缓存。
	s.setCachedTokenVersion(userID, nextTV, time.Now())
	// 按新版本号重新签发访问与刷新令牌供当前客户端继续使用。
	return s.issueSessionWithVersion(updated, nextTV)
}

// AdminResetPassword 允许管理员直接重置目标用户密码，并递增 token_version 令旧会话立即失效。
func (s *Service) AdminResetPassword(ctx context.Context, targetID uuid.UUID, newPassword string) (ManagedUser, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return ManagedUser{}, err
	}
	// 校验管理员设置的新密码长度在 [8, MaxPasswordBytes] 字节范围内。
	if len(newPassword) < 8 || len(newPassword) > MaxPasswordBytes {
		return ManagedUser{}, ErrInvalidPassword
	}
	// 对新密码计算安全哈希。
	hash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return ManagedUser{}, err
	}
	// 声明返回字段接收变量。
	var (
		user      ManagedUser
		createdAt pgtype.Timestamptz
		nextTV    int
	)
	// 更新目标用户密码并递增 token_version，使被重置用户的旧令牌即刻失效。
	err = s.rt.Pool().QueryRow(ctx, `
		UPDATE users
		SET password_hash = $2, token_version = token_version + 1, updated_at = now()
		WHERE id = $1
		RETURNING id, email, username, display_name, global_role, created_at, token_version
	`, targetID, hash).Scan(
		&user.ID, &user.Email, &user.Username, &user.DisplayName,
		&user.GlobalRole, &createdAt, &nextTV,
	)
	if err != nil {
		// 目标用户不存在时映射为 ErrUserNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return ManagedUser{}, ErrUserNotFound
		}
		// 其他数据库错误直接上抛。
		return ManagedUser{}, err
	}
	// 转换数据库时间戳为 Go time.Time。
	user.CreatedAt = createdAt.Time
	// 立即刷新缓存中的 token_version。
	s.setCachedTokenVersion(targetID, nextTV, time.Now())
	return user, nil
}

// UpdateAvatar 将新上传的头像存储键写入 users.avatar_url，并返回待清理的旧头像键。
func (s *Service) UpdateAvatar(ctx context.Context, userID uuid.UUID, storageKey string) (PublicUser, string, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return PublicUser{}, "", err
	}
	// 严格校验存储键符合 UUID + 允许图片扩展名格式。
	if !reAvatarKey.MatchString(storageKey) {
		return PublicUser{}, "", ErrInvalidAvatar
	}
	// 构造带防缓存参数的相对头像地址并委托事务方法更新。
	return s.setAvatarURL(ctx, userID, pgtype.Text{String: BuildAvatarURL(userID, storageKey), Valid: true}, storageKey)
}

// ClearAvatar 清空当前用户头像，并返回待清理的旧头像键。
func (s *Service) ClearAvatar(ctx context.Context, userID uuid.UUID) (PublicUser, string, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return PublicUser{}, "", err
	}
	// 传入空 pgtype.Text（SQL NULL）与空存储键清空用户头像字段。
	return s.setAvatarURL(ctx, userID, pgtype.Text{}, "")
}

// setAvatarURL 在事务内锁定用户行并更新 avatar_url，返回更新后的用户视图及需要删除的旧本地头像键。
func (s *Service) setAvatarURL(ctx context.Context, userID uuid.UUID, next pgtype.Text, nextKey string) (PublicUser, string, error) {
	// 开启事务保证读取旧头像与写入新头像的原子性。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return PublicUser{}, "", err
	}
	// 保证异常退出时自动回滚事务。
	defer tx.Rollback(ctx)

	// 行锁读取现有 avatar_url，避免并发上传/删除头像时漏删旧文件。
	var prevURL pgtype.Text
	if err := tx.QueryRow(ctx, `SELECT avatar_url FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&prevURL); err != nil {
		// 用户不存在时返回 ErrUserNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return PublicUser{}, "", ErrUserNotFound
		}
		// 其他查询错误原样返回。
		return PublicUser{}, "", err
	}

	// 写入新的 avatar_url（设置或清空为 NULL）并刷新 updated_at 返回完整用户记录。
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
	// 提交事务后再对外返回旧存储键，防止事务回滚时误删仍在使用的旧头像。
	if err := tx.Commit(ctx); err != nil {
		return PublicUser{}, "", err
	}

	// 若原头像合法且与新存储键不同，则返回旧存储键交由调用方异步或随后清理文件。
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
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return "", err
	}
	// 查询目标用户的 avatar_url 字段。
	var raw pgtype.Text
	err := s.rt.Pool().QueryRow(ctx, `SELECT avatar_url FROM users WHERE id = $1`, userID).Scan(&raw)
	if err != nil {
		// 用户不存在时返回 ErrAvatarNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrAvatarNotFound
		}
		// 其他数据库错误直接上抛。
		return "", err
	}
	// 字段为 NULL 时视为未设置头像。
	if !raw.Valid {
		return "", ErrAvatarNotFound
	}
	// 从相对地址提取并校验本地存储键归属与格式。
	key, ok := ExtractAvatarKey(userID, raw.String)
	if !ok {
		return "", ErrAvatarNotFound
	}
	return key, nil
}

// CreateInvite 由管理员签发一次性邀请码。
func (s *Service) CreateInvite(ctx context.Context, adminID uuid.UUID, role string, ttl time.Duration) (string, dbgen.UserInvite, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return "", dbgen.UserInvite{}, err
	}
	// 规范化受邀角色，为空时默认赋予 member。
	role = strings.TrimSpace(role)
	if role == "" {
		role = "member"
	}
	// 校验受邀角色仅限 member 或 viewer。
	if !IsValidInviteRole(role) {
		return "", dbgen.UserInvite{}, ErrInvalidInviteInput
	}
	// 未显式指定有效期时默认 7 天。
	if ttl == 0 {
		ttl = 7 * 24 * time.Hour
	}
	// 校验有效期在合法范围 (0, MaxInviteTTL] 内。
	if err := ValidateInviteTTL(ttl); err != nil {
		return "", dbgen.UserInvite{}, err
	}
	// 生成 24 字节随机邀请令牌明文。
	raw, err := crypto.RandomToken(24)
	if err != nil {
		return "", dbgen.UserInvite{}, err
	}
	// 数据库仅保存令牌 SHA-256 哈希与前 8 位展示前缀，不落库完整明文。
	invite, err := s.q().CreateInvite(ctx, dbgen.CreateInviteParams{
		TokenHash:   crypto.SHA256Hex(raw),
		TokenPrefix: raw[:8],
		Role:        role,
		CreatedBy:   adminID,
		ExpiresAt:   pgtype.Timestamptz{Time: time.Now().Add(ttl), Valid: true},
	})
	// 返回一次性明文邀请码及落库记录。
	return raw, invite, err
}

// ListInvites 返回最近邀请记录及当前状态（不含令牌哈希或明文）。
func (s *Service) ListInvites(ctx context.Context) ([]InviteItem, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return nil, err
	}
	// 关联创建人与消费人展示名，按创建时间倒序最多返回最近 200 条邀请记录。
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
	// 确保函数返回时关闭结果集释放连接。
	defer rows.Close()

	// 统一使用查询开始时刻计算各条邀请的状态，保证同一页视图口径一致。
	now := time.Now()
	// 初始化空切片避免无记录时 JSON 序列化为 null。
	out := []InviteItem{}
	// 逐行扫描结果并转换可空字段。
	for rows.Next() {
		var (
			item         InviteItem
			expiresAt    pgtype.Timestamptz
			consumedAt   pgtype.Timestamptz
			consumedBy   pgtype.UUID
			consumerName pgtype.Text
			createdAt    pgtype.Timestamptz
		)
		// 扫描单条邀请记录及其关联用户信息。
		if err := rows.Scan(
			&item.ID, &item.TokenPrefix, &item.Role, &item.CreatedBy, &item.CreatorName,
			&expiresAt, &consumedAt, &consumedBy, &consumerName, &createdAt,
		); err != nil {
			return nil, err
		}
		// 赋值非空时间戳字段。
		item.ExpiresAt = expiresAt.Time
		item.CreatedAt = createdAt.Time
		// 消费时间非 NULL 时转为指针。
		if consumedAt.Valid {
			t := consumedAt.Time
			item.ConsumedAt = &t
		}
		// 消费人 ID 非 NULL 时转换为 google/uuid 并取指针。
		if consumedBy.Valid {
			id := uuid.UUID(consumedBy.Bytes)
			item.ConsumedBy = &id
		}
		// 消费人展示名非 NULL 时转为指针。
		if consumerName.Valid {
			name := consumerName.String
			item.ConsumerName = &name
		}
		// 根据消费时间与过期时间计算当前状态（consumed / expired / active）。
		item.Status = ComputeInviteStatus(item.ConsumedAt, item.ExpiresAt, now)
		// 追加到输出列表。
		out = append(out, item)
	}
	// 检查遍历过程是否发生迭代错误并返回列表。
	return out, rows.Err()
}

// DeleteInvite 撤销未消费的邀请记录。
func (s *Service) DeleteInvite(ctx context.Context, inviteID uuid.UUID) error {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return err
	}
	// 先查询目标邀请的消费状态，以区分不存在与已消费两种错误。
	var consumedAt pgtype.Timestamptz
	err := s.rt.Pool().QueryRow(ctx, `SELECT consumed_at FROM user_invites WHERE id = $1`, inviteID).Scan(&consumedAt)
	if err != nil {
		// 邀请记录不存在时返回 ErrInviteNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInviteNotFound
		}
		// 其他查询错误原样返回。
		return err
	}
	// 已被消费的邀请禁止撤销。
	if consumedAt.Valid {
		return ErrInviteAlreadyConsumed
	}
	// 使用条件删除防止检查后到删除前被并发消费。
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM user_invites WHERE id = $1 AND consumed_at IS NULL`, inviteID)
	if err != nil {
		return err
	}
	// 影响行数为 0 说明在并发窗口内已被消费，返回 ErrInviteAlreadyConsumed。
	if tag.RowsAffected() == 0 {
		return ErrInviteAlreadyConsumed
	}
	return nil
}

// ListUsers 返回系统用户基础列表（不含密码与个人偏好）。
func (s *Service) ListUsers(ctx context.Context) ([]ManagedUser, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return nil, err
	}
	// 按创建时间与用户名升序读取全部用户基础信息。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, email, username, display_name, global_role, created_at
		FROM users
		ORDER BY created_at ASC, username ASC
	`)
	if err != nil {
		return nil, err
	}
	// 及时关闭结果集归还连接。
	defer rows.Close()

	// 初始化空切片避免空结果序列化为 null。
	out := []ManagedUser{}
	// 逐行扫描并组装 ManagedUser 切片。
	for rows.Next() {
		var (
			item      ManagedUser
			createdAt pgtype.Timestamptz
		)
		// 扫描单行用户字段。
		if err := rows.Scan(&item.ID, &item.Email, &item.Username, &item.DisplayName, &item.GlobalRole, &createdAt); err != nil {
			return nil, err
		}
		// 转换数据库时间戳为 Go time.Time。
		item.CreatedAt = createdAt.Time
		// 追加至结果切片。
		out = append(out, item)
	}
	// 返回结果及迭代期间可能出现的错误。
	return out, rows.Err()
}

// UpdateUser 由管理员修改用户显示名或全局角色，并保护最后一个管理员不被降级。
func (s *Service) UpdateUser(ctx context.Context, targetID uuid.UUID, input UpdateUserInput) (ManagedUser, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return ManagedUser{}, err
	}
	// 开启事务保证行锁检查管理员人数与角色更新原子完成。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return ManagedUser{}, err
	}
	// 保证失败路径自动回滚。
	defer tx.Rollback(ctx)

	// 行锁读取目标用户当前基础信息。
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
		// 用户不存在时返回 ErrUserNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return ManagedUser{}, ErrUserNotFound
		}
		// 其他查询错误原样上抛。
		return ManagedUser{}, err
	}
	// 同步原始创建时间。
	current.CreatedAt = createdAt.Time

	// 仅在把现有 admin 降级为非 admin 时锁定并统计当前管理员总数。
	var adminCount int64
	if current.GlobalRole == "admin" && input.GlobalRole != nil && strings.TrimSpace(*input.GlobalRole) != "admin" {
		// 锁定全部管理员行，避免并发请求同时降级最后两名管理员导致系统无管理员。
		rows, err := tx.Query(ctx, `SELECT id FROM users WHERE global_role = 'admin' FOR UPDATE`)
		if err != nil {
			return ManagedUser{}, err
		}
		// 遍历被锁定的管理员结果集累加数量。
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return ManagedUser{}, err
			}
			adminCount++
		}
		// 主动关闭结果集以释放游标，避免同一事务后续语句冲突。
		rows.Close()
		// 检查遍历期间是否发生错误。
		if err := rows.Err(); err != nil {
			return ManagedUser{}, err
		}
	}

	// 校验展示名、角色取值以及最后一个管理员降级保护约束。
	nextRole, nextDisplayName, err := ValidateUserUpdate(current.GlobalRole, input, adminCount)
	if err != nil {
		return ManagedUser{}, err
	}
	// 仅应用请求中提供的非空变更字段。
	if nextDisplayName != nil {
		current.DisplayName = *nextDisplayName
	}
	if nextRole != "" {
		current.GlobalRole = nextRole
	}

	// 写回更新后的展示名与全局角色并返回最终状态。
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
	// 回填数据库返回的时间戳。
	current.CreatedAt = updatedCreatedAt.Time

	// 提交事务使角色或显示名变更生效。
	if err := tx.Commit(ctx); err != nil {
		return ManagedUser{}, err
	}
	return current, nil
}

// GetRegistrationStatus 返回受环境变量硬开关约束后的注册策略与锁定状态。
func (s *Service) GetRegistrationStatus(ctx context.Context) (mode string, locked bool, err error) {
	// 环境变量禁用注册时立即返回 disabled 且锁定为 true，无需访问数据库。
	if s.cfg.DisableRegistration {
		return RegistrationModeDisabled, true, nil
	}
	// 运行时尚未就绪时默认返回仅邀请模式且未锁定，避免启动阶段报错。
	if err := s.ensureReady(); err != nil {
		return RegistrationModeInviteOnly, false, nil
	}
	// 从 system_settings 表读取持久化注册策略。
	stored, err := s.loadStoredRegistrationMode(ctx)
	if err != nil {
		return "", false, err
	}
	// 计算实际生效策略并返回未锁定状态。
	return EffectiveRegistrationMode(stored, false), false, nil
}

// GetAuthSettings 返回系统注册策略详情（管理员）。
func (s *Service) GetAuthSettings(ctx context.Context) (AuthSettings, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return AuthSettings{}, err
	}
	// 读取数据库存储的原始注册策略。
	stored, err := s.loadStoredRegistrationMode(ctx)
	if err != nil {
		return AuthSettings{}, err
	}
	// 组合返回实际生效策略、数据库原始值与环境变量锁定标记。
	return AuthSettings{
		RegistrationMode: EffectiveRegistrationMode(stored, s.cfg.DisableRegistration),
		StoredMode:       stored,
		LockedByEnv:      s.cfg.DisableRegistration,
	}, nil
}

// UpdateAuthSettings 更新数据库中的注册策略；环境变量锁定时拒绝修改。
func (s *Service) UpdateAuthSettings(ctx context.Context, mode string) (AuthSettings, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return AuthSettings{}, err
	}
	// 环境变量已强制禁用注册时拒绝修改数据库配置。
	if s.cfg.DisableRegistration {
		return AuthSettings{}, ErrRegistrationLocked
	}
	// 去除首尾空白并校验策略枚举取值合法。
	normalized := strings.TrimSpace(mode)
	if !IsValidRegistrationMode(normalized) {
		return AuthSettings{}, ErrInvalidAuthSettings
	}
	// 序列化待写入 system_settings 的 JSON 配置对象。
	payload, err := json.Marshal(map[string]string{"registration_mode": normalized})
	if err != nil {
		return AuthSettings{}, err
	}
	// 使用 upsert 写入或更新 auth 配置键。
	if _, err := s.rt.Pool().Exec(ctx, `
		INSERT INTO system_settings (key, value, updated_at)
		VALUES ($1, $2::jsonb, now())
		ON CONFLICT (key) DO UPDATE
		SET value = EXCLUDED.value, updated_at = now()
	`, authSettingsKey, payload); err != nil {
		return AuthSettings{}, err
	}
	// 返回更新后的最新认证设置（此时未受环境变量锁定）。
	return AuthSettings{
		RegistrationMode: normalized,
		StoredMode:       normalized,
		LockedByEnv:      false,
	}, nil
}

// loadStoredRegistrationMode 从 system_settings 表读取并校验持久化的注册策略。
func (s *Service) loadStoredRegistrationMode(ctx context.Context) (string, error) {
	// 查询 auth 键对应的 JSONB 字节内容。
	var raw []byte
	err := s.rt.Pool().QueryRow(ctx, `SELECT value FROM system_settings WHERE key = $1`, authSettingsKey).Scan(&raw)
	if err != nil {
		// 尚无配置行时默认回退为仅邀请注册。
		if errors.Is(err, pgx.ErrNoRows) {
			return RegistrationModeInviteOnly, nil
		}
		// 其他查询错误原样上抛。
		return "", err
	}
	// 解析配置 JSON 中的 registration_mode 字段。
	var doc struct {
		// RegistrationMode 为数据库中持久化的注册策略字符串。
		RegistrationMode string `json:"registration_mode"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", err
	}
	// 去除首尾空白；为空时同样回退为仅邀请注册。
	mode := strings.TrimSpace(doc.RegistrationMode)
	if mode == "" {
		return RegistrationModeInviteOnly, nil
	}
	// 拒绝数据库中出现的非法策略值，防止静默降级或误开放注册。
	if !IsValidRegistrationMode(mode) {
		return "", fmt.Errorf("invalid stored registration_mode: %q", mode)
	}
	return mode, nil
}

// CreateUserByAdmin 由管理员直接创建用户及其独立个人私有空间。
func (s *Service) CreateUserByAdmin(ctx context.Context, input CreateUserInput) (ManagedUser, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return ManagedUser{}, err
	}
	// 校验并规范化新用户邮箱、用户名、展示名、密码长度及全局角色。
	normalized, err := ValidateCreateUserInput(input)
	if err != nil {
		return ManagedUser{}, err
	}
	// 开启事务保证用户与默认个人空间原子创建。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return ManagedUser{}, err
	}
	// 异常路径自动回滚事务。
	defer tx.Rollback(ctx)
	// 绑定事务查询对象。
	q := s.q().WithTx(tx)

	// 插入新用户记录。
	user, err := createUser(ctx, q, AdminInput{
		Email:       normalized.Email,
		Username:    normalized.Username,
		DisplayName: normalized.DisplayName,
		Password:    normalized.Password,
	}, normalized.GlobalRole)
	if err != nil {
		return ManagedUser{}, err
	}
	// 为新用户创建独立的私有默认个人空间。
	if _, err := q.CreateSpace(ctx, dbgen.CreateSpaceParams{
		Slug:        "personal-" + user.Username,
		Name:        defaultPersonalSpaceName(ctx, user.DisplayName),
		SpaceType:   "personal",
		DefaultView: "tech_doc",
		Visibility:  "private",
		OwnerID:     user.ID,
		Settings:    []byte(`{}`),
	}); err != nil {
		// 个人空间 slug 唯一冲突时映射为专用错误 ErrPersonalSpaceConflict。
		if isUniqueViolation(err) {
			return ManagedUser{}, ErrPersonalSpaceConflict
		}
		// 其他创建错误原样返回。
		return ManagedUser{}, err
	}
	// 提交事务使新用户与空间生效。
	if err := tx.Commit(ctx); err != nil {
		return ManagedUser{}, err
	}
	// 转换为管理端安全用户视图返回。
	return toManagedUser(user), nil
}

// defaultPersonalSpaceName 按上下文语言生成新建用户的默认个人空间名。
func defaultPersonalSpaceName(ctx context.Context, displayName string) string {
	if httpx.LocaleFromContext(ctx) == httpx.LocaleEN {
		return displayName + "'s Space"
	}
	return displayName + " 的空间"
}

// RegisterInput 是邀请注册请求。
type RegisterInput struct {
	// Invite 为邀请码明文；在 open 注册模式下可留空走自由注册。
	Invite      string `json:"invite"`
	// Email 为新用户电子邮箱。
	Email       string `json:"email"`
	// Username 为新用户登录名。
	Username    string `json:"username"`
	// DisplayName 为新用户展示名称。
	DisplayName string `json:"display_name"`
	// Password 为新用户初始明文密码。
	Password    string `json:"password"`
}

// Register 依当前注册策略执行自由注册或邀请注册，并创建独立个人私有空间。
func (s *Service) Register(ctx context.Context, input RegisterInput) (Session, error) {
	// 检查运行时是否就绪。
	if err := s.ensureReady(); err != nil {
		return Session{}, err
	}
	// 查询经环境变量硬开关约束后的当前注册策略。
	mode, _, err := s.GetRegistrationStatus(ctx)
	if err != nil {
		return Session{}, err
	}
	// 禁用注册时直接拒绝。
	if mode == RegistrationModeDisabled {
		return Session{}, ErrRegistrationDisabled
	}
	// 开放注册模式且未提交邀请码时，转入自由注册流程（固定赋予 viewer 角色）。
	inviteCode := strings.TrimSpace(input.Invite)
	if mode == RegistrationModeOpen && inviteCode == "" {
		return s.registerOpen(ctx, input)
	}
	// 邀请注册路径校验必填账号字段与密码最小长度。
	if err := validateAdmin(AdminInput{
		Email:       input.Email,
		Username:    input.Username,
		DisplayName: input.DisplayName,
		Password:    input.Password,
	}); err != nil {
		return Session{}, err
	}

	// 开启事务保证校验邀请、创建用户、核销邀请与创建个人空间原子执行。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Session{}, err
	}
	// 异常路径自动回滚事务。
	defer tx.Rollback(ctx)
	// 绑定事务查询句柄。
	q := s.q().WithTx(tx)

	// 按邀请码 SHA-256 哈希查询邀请记录；未命中统一返回 ErrInviteInvalid。
	invite, err := q.GetInviteByHash(ctx, crypto.SHA256Hex(inviteCode))
	if err != nil {
		return Session{}, ErrInviteInvalid
	}
	// 将 pgtype.Timestamptz 转换为可空指针以供邀请有效性校验。
	var consumedAt *time.Time
	if invite.ConsumedAt.Valid {
		consumedAt = &invite.ConsumedAt.Time
	}
	// 校验邀请未被消费且尚未过期。
	if err := ValidateInvite(InviteState{ConsumedAt: consumedAt, ExpiresAt: invite.ExpiresAt.Time}, time.Now()); err != nil {
		return Session{}, ErrInviteInvalid
	}

	// 按邀请记录指定的角色创建新用户。
	user, err := createUser(ctx, q, AdminInput{
		Email:       input.Email,
		Username:    input.Username,
		DisplayName: input.DisplayName,
		Password:    input.Password,
	}, invite.Role)
	if err != nil {
		return Session{}, err
	}
	// 原子核销邀请记录并关联新用户 ID，防止同一邀请码并发复用。
	if _, err := q.ConsumeInvite(ctx, dbgen.ConsumeInviteParams{
		ID:         invite.ID,
		ConsumedBy: pgtype.UUID{Bytes: user.ID, Valid: true},
	}); err != nil {
		return Session{}, ErrInviteInvalid
	}
	// 为新用户创建默认私有个人空间。
	if _, err := q.CreateSpace(ctx, dbgen.CreateSpaceParams{
		Slug:        "personal-" + user.Username,
		Name:        defaultPersonalSpaceName(ctx, user.DisplayName),
		SpaceType:   "personal",
		DefaultView: "tech_doc",
		Visibility:  "private",
		OwnerID:     user.ID,
		Settings:    []byte(`{}`),
	}); err != nil {
		return Session{}, err
	}
	// 提交注册事务。
	if err := tx.Commit(ctx); err != nil {
		return Session{}, err
	}
	// 读取新用户 token_version 并签发登录会话。
	return s.issueSessionWithDBVersion(ctx, user)
}

// registerOpen 在 open 模式下执行无邀请码自由注册，并强制赋予最低权限 viewer。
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

	// 开启事务保证用户与个人空间原子写入。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Session{}, err
	}
	// 异常路径自动回滚事务。
	defer tx.Rollback(ctx)
	// 绑定事务查询句柄。
	q := s.q().WithTx(tx)

	// 创建 viewer 角色新用户。
	user, err := createUser(ctx, q, AdminInput{
		Email:       normalized.Email,
		Username:    normalized.Username,
		DisplayName: normalized.DisplayName,
		Password:    normalized.Password,
	}, "viewer")
	if err != nil {
		return Session{}, err
	}
	// 为新用户创建独立私有默认个人空间。
	if _, err := q.CreateSpace(ctx, dbgen.CreateSpaceParams{
		Slug:        "personal-" + user.Username,
		Name:        defaultPersonalSpaceName(ctx, user.DisplayName),
		SpaceType:   "personal",
		DefaultView: "tech_doc",
		Visibility:  "private",
		OwnerID:     user.ID,
		Settings:    []byte(`{}`),
	}); err != nil {
		// 个人空间 slug 唯一冲突时返回 ErrPersonalSpaceConflict。
		if isUniqueViolation(err) {
			return Session{}, ErrPersonalSpaceConflict
		}
		// 其他数据库错误原样上抛。
		return Session{}, err
	}
	// 提交事务使自由注册结果生效。
	if err := tx.Commit(ctx); err != nil {
		return Session{}, err
	}
	// 读取数据库 token_version 并签发访问与刷新令牌。
	return s.issueSessionWithDBVersion(ctx, user)
}

// issueSessionWithDBVersion 查询用户当前 token_version 后签发会话令牌。
func (s *Service) issueSessionWithDBVersion(ctx context.Context, user dbgen.User) (Session, error) {
	// 读取用户当前令牌版本号；读取失败时兜底使用 0。
	tv, err := s.TokenVersion(ctx, user.ID)
	if err != nil {
		tv = 0
	}
	// 基于该版本号签发成对访问令牌与刷新令牌。
	return s.issueSessionWithVersion(user, tv)
}

// issueSessionWithVersion 使用指定 token_version 为用户签发访问与刷新 JWT。
func (s *Service) issueSessionWithVersion(user dbgen.User, tokenVersion int) (Session, error) {
	// 签发访问令牌（AccessToken）。
	access, err := IssueTokenWithVersion(s.cfg.JWTSecret, user.ID.String(), user.GlobalRole, TokenTypeAccess, tokenVersion, s.cfg.AccessTokenTTL)
	if err != nil {
		return Session{}, err
	}
	// 签发刷新令牌（RefreshToken）。
	refresh, err := IssueTokenWithVersion(s.cfg.JWTSecret, user.ID.String(), user.GlobalRole, TokenTypeRefresh, tokenVersion, s.cfg.RefreshTokenTTL)
	if err != nil {
		return Session{}, err
	}
	// 组装对外安全的用户视图及双令牌返回。
	return Session{User: toPublicUser(user), AccessToken: access, RefreshToken: refresh}, nil
}

// createModel 在初始化事务中规范化模型能力类型、加密 APIKey 并插入 ai_models 表。
func (s *Service) createModel(ctx context.Context, tx pgx.Tx, input ModelInput) error {
	// 优先使用 ModelTypes；为空时回退兼容旧字段 ModelType，再为空则默认 "chat"。
	rawTypes := input.ModelTypes
	if len(rawTypes) == 0 {
		mt := strings.TrimSpace(input.ModelType)
		if mt == "" {
			mt = "chat"
		}
		rawTypes = []string{mt}
	}
	// 规范化并校验模型能力类型集合。
	modelTypes, err := modelcfg.NormalizeModelTypes(rawTypes)
	if err != nil {
		return err
	}
	// 若提供了非空 APIKey，则使用系统 AES-GCM 密钥加密后再落库。
	var encrypted []byte
	if strings.TrimSpace(input.APIKey) != "" {
		encrypted, err = crypto.EncryptAESGCM(s.cfg.EncryptionKey, []byte(input.APIKey))
		if err != nil {
			return err
		}
	}
	// 将可选的向量维度指针转换为 PostgreSQL 可空整数类型。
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

// createUser 计算密码哈希并使用默认深色主题偏好在数据库创建新用户。
func createUser(ctx context.Context, q *dbgen.Queries, input AdminInput, role string) (dbgen.User, error) {
	// 对用户初始明文密码执行安全哈希。
	hash, err := crypto.HashPassword(input.Password)
	if err != nil {
		return dbgen.User{}, err
	}
	// 去除邮箱、用户名与展示名首尾空白，并写入默认午夜深色主题偏好。
	user, err := q.CreateUser(ctx, dbgen.CreateUserParams{
		Email:        strings.TrimSpace(input.Email),
		Username:     strings.TrimSpace(input.Username),
		DisplayName:  strings.TrimSpace(input.DisplayName),
		PasswordHash: pgtype.Text{String: hash, Valid: true},
		GlobalRole:   role,
		Preferences:  []byte(`{"theme":{"mode":"dark","preset":"midnight"}}`),
	})
	if err != nil {
		// 邮箱或用户名唯一约束冲突时映射为 ErrConflict。
		if isUniqueViolation(err) {
			return dbgen.User{}, ErrConflict
		}
		// 其他数据库错误原样上抛。
		return dbgen.User{}, err
	}
	return user, nil
}

// validateAdmin 校验管理员初始化或邀请注册所需的必填账号字段与密码最小长度。
func validateAdmin(input AdminInput) error {
	// 邮箱、用户名与展示名去空白后均不能为空。
	if strings.TrimSpace(input.Email) == "" || strings.TrimSpace(input.Username) == "" || strings.TrimSpace(input.DisplayName) == "" {
		return fmt.Errorf("missing account fields")
	}
	// 密码长度至少为 8 字节。
	if len(input.Password) < 8 {
		return fmt.Errorf("password must be at least 8 characters")
	}
	return nil
}

// toManagedUser 将数据库用户模型转换为管理端列表返回的基础视图（剔除密码哈希与偏好）。
func toManagedUser(user dbgen.User) ManagedUser {
	// 仅拷贝管理端展示所需的非敏感字段。
	return ManagedUser{
		ID:          user.ID,
		Email:       user.Email,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		GlobalRole:  user.GlobalRole,
		CreatedAt:   user.CreatedAt.Time,
	}
}

// toPublicUser 将数据库用户模型转换为对外安全的 PublicUser 视图。
func toPublicUser(user dbgen.User) PublicUser {
	// 将偏好字段规范化为合法 JSON 对象，空切片默认返回 {}。
	prefs := json.RawMessage(user.Preferences)
	if len(prefs) == 0 {
		prefs = json.RawMessage(`{}`)
	}
	// 仅在头像字段非 NULL 且非空白时对外返回指针地址。
	var avatarURL *string
	if user.AvatarUrl.Valid && strings.TrimSpace(user.AvatarUrl.String) != "" {
		v := user.AvatarUrl.String
		avatarURL = &v
	}
	// 构造并返回剔除密码哈希等敏感信息的用户视图。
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
