// Package pat 实现个人访问令牌（PAT）的生命周期管理、权限范围校验与主体解析。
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

// TokenPrefix 定义 SynapWiki 个人访问令牌的固定前缀，用于快速识别格式。
const TokenPrefix = "sw_pat_"

// PAT 服务对外返回的哨兵错误。
var (
	ErrNotFound  = errors.New("token not found")        // 表示指定令牌不存在或不属于目标用户。
	ErrInvalid   = errors.New("invalid token request")  // 表示令牌名称、权限范围或有效期参数不合法。
	ErrForbidden = errors.New("forbidden")              // 表示请求绑定的空间列表中包含当前用户无权访问的空间。
	ErrAuth      = errors.New("invalid or expired pat") // 表示提供的 PAT 格式非法、不存在、已过期或运行环境未就绪。
)

// allowedScopes 定义允许授予 PAT 的权限范围白名单。
var allowedScopes = map[string]bool{
	"read":    true, // 读取知识库内容权限。
	"write":   true, // 写入或修改内容权限。
	"inbox":   true, // 访问或写入收集箱权限。
	"checkin": true, // 执行签到相关操作权限。
	"mcp":     true, // 调用 MCP 接口权限。
}

// TokenView 对外展示令牌元信息（不含明文与哈希）。
type TokenView struct {
	ID            uuid.UUID   `json:"id"`             // 令牌在 api_tokens 表中的唯一标识。
	Name          string      `json:"name"`           // 用户为令牌设置的展示名称（1~80 字符）。
	TokenPrefix   string      `json:"token_prefix"`   // 明文令牌前部展示片段，用于识别令牌。
	Scopes        []string    `json:"scopes"`         // 该令牌获授的权限范围列表（如 read、write、inbox、checkin、mcp）。
	AllowedSpaces []uuid.UUID `json:"allowed_spaces"` // 允许访问的空间 ID 列表；空数组表示继承用户全部可访问空间。
	LastUsedAt    *time.Time  `json:"last_used_at"`   // 记录令牌最近一次通过校验的时间（从未调用时为 nil）。
	ExpiresAt     *time.Time  `json:"expires_at"`     // 记录令牌过期时间（永久有效时为 nil）。
	CreatedAt     time.Time   `json:"created_at"`     // 记录令牌创建时间。
}

// CreateResult 仅在创建当次返回完整明文 token。
type CreateResult struct {
	TokenView             // 内嵌新建令牌的持久化元信息。
	PlaintextToken string `json:"token"` // 完整的明文个人访问令牌（仅创建响应返回一次）。
}

// CreateInput 是创建 PAT 请求。
type CreateInput struct {
	Name          string      `json:"name"`            // 令牌名称（去除首尾空白后需为 1~80 个 Unicode 字符）。
	Scopes        []string    `json:"scopes"`          // 请求的权限范围列表；为空时默认 ["read"]。
	AllowedSpaces []uuid.UUID `json:"allowed_spaces"`  // 限定可访问的空间 ID 列表；为空时继承用户全部可访问空间。
	ExpiresInDays *int        `json:"expires_in_days"` // 相对当前时间的有效天数（可为 nil 表示不过期，非空需在 1~3650 之间）。
}

// Principal 表示通过 PAT 认证后的调用主体与授权边界。
type Principal struct {
	TokenID       uuid.UUID   // 当前认证使用的令牌 ID。
	UserID        uuid.UUID   // 令牌所属用户的 ID。
	Role          string      // 令牌所属用户当前的全局角色。
	Scopes        []string    // 该令牌具备的权限范围集合。
	AllowedSpaces []uuid.UUID // 该令牌允许访问的空间 ID 列表（为空表示不额外限制空间）。
}

// HasScope 判断是否具备指定 scope。
func (p Principal) HasScope(scope string) bool {
	// 在令牌已授予的 scope 切片中线性查找目标项。
	return slices.Contains(p.Scopes, scope)
}

// SpaceAllowed 判断 PAT 是否允许访问指定空间（allowed_spaces 为空表示继承用户全部可访问空间）。
func (p Principal) SpaceAllowed(spaceID uuid.UUID) bool {
	// 未配置空间白名单时默认放行。
	if len(p.AllowedSpaces) == 0 {
		return true
	}
	// 校验目标空间 ID 是否出现在白名单中。
	return slices.Contains(p.AllowedSpaces, spaceID)
}

// IntersectSpaces 将请求空间过滤条件与 PAT allowed_spaces 取交集；返回 allowed=false 表示完全无交集。
func (p Principal) IntersectSpaces(requested []uuid.UUID) ([]uuid.UUID, bool) {
	// PAT 未限定空间时原样返回请求过滤条件。
	if len(p.AllowedSpaces) == 0 {
		return requested, true
	}
	// 请求未指定空间过滤条件时返回 PAT 白名单的浅拷贝，避免外部修改底层切片。
	if len(requested) == 0 {
		out := make([]uuid.UUID, len(p.AllowedSpaces))
		copy(out, p.AllowedSpaces)
		return out, true
	}
	// 预分配交集结果切片并筛选同时存在于两侧的空间 ID。
	out := make([]uuid.UUID, 0, len(requested))
	for _, id := range requested {
		if slices.Contains(p.AllowedSpaces, id) {
			out = append(out, id)
		}
	}
	// 若交集为空则明确拒绝本次范围查询。
	if len(out) == 0 {
		return nil, false
	}
	// 返回非空交集并标记允许访问。
	return out, true
}

// Service 管理 api_tokens 个人访问令牌。
type Service struct {
	rt     *runtime.Runtime // 提供底层数据库连接池访问能力。
	spaces *space.Service   // 用于创建限定空间令牌时校验调用者对目标空间的访问权限。
}

// NewService 创建 PAT 服务。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	// 注入运行时资源与空间服务后返回实例。
	return &Service{rt: rt, spaces: spaces}
}

// NormalizeScopes 清洗并校验 scope 列表，空值默认 ["read"]。
func NormalizeScopes(raw []string) ([]string, error) {
	// 传入为空切片时默认授予 read 权限。
	if len(raw) == 0 {
		return []string{"read"}, nil
	}
	// 使用 seen 集合去除重复 scope。
	seen := map[string]bool{}
	// 预分配清洗后的输出切片。
	out := make([]string, 0, len(raw))
	// 逐项标准化、校验白名单并去重。
	for _, item := range raw {
		// 去除空白并统一转为小写。
		s := strings.ToLower(strings.TrimSpace(item))
		// 忽略空白项。
		if s == "" {
			continue
		}
		// 遇到白名单之外的 scope 时返回参数错误。
		if !allowedScopes[s] {
			return nil, ErrInvalid
		}
		// 仅首次出现的合法 scope 写入输出切片。
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	// 所有输入均为空白时回退为默认 ["read"]。
	if len(out) == 0 {
		return []string{"read"}, nil
	}
	// 返回清洗去重后的 scope 列表。
	return out, nil
}

// GenerateToken 生成 sw_pat_ 前缀随机明文、前缀与 SHA-256 哈希。
func GenerateToken() (plaintext, prefix, hash string, err error) {
	// 调用 crypto.RandomToken(24) 生成随机秘钥片段。
	secret, err := crypto.RandomToken(24)
	// 随机生成失败时返回空结果与错误。
	if err != nil {
		return "", "", "", err
	}
	// 拼接固定前缀得到完整明文令牌。
	plaintext = TokenPrefix + secret
	// 截取前 15 个字符作为可展示前缀；不足时保留全文。
	if len(plaintext) >= 15 {
		prefix = plaintext[:15]
	} else {
		prefix = plaintext
	}
	// 返回明文、展示前缀以及用于落库校验的 SHA-256 十六进制哈希。
	return plaintext, prefix, crypto.SHA256Hex(plaintext), nil
}

// List 返回当前用户的 PAT 列表。
func (s *Service) List(ctx context.Context, userID uuid.UUID) ([]TokenView, error) {
	// 按创建时间倒序查询当前用户全部令牌的公开元信息（不含 token_hash）。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, name, token_prefix, scopes, allowed_spaces, last_used_at, expires_at, created_at
		FROM api_tokens
		WHERE user_id = $1
		ORDER BY created_at DESC
	`, userID)
	// 查询执行失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 确保结果集游标在退出前释放连接。
	defer rows.Close()

	// 预先初始化为空切片，确保 JSON 序列化输出 [] 而非 null。
	out := []TokenView{}
	// 遍历每一行并扫描到 TokenView 结构。
	for rows.Next() {
		// v 存储当前行令牌视图。
		var v TokenView
		// spaces 临时接收数据库数组列，便于统一处理 NULL 为空切片。
		var spaces []uuid.UUID
		if err := rows.Scan(&v.ID, &v.Name, &v.TokenPrefix, &v.Scopes, &spaces, &v.LastUsedAt, &v.ExpiresAt, &v.CreatedAt); err != nil {
			// 行扫描异常时直接中止并返回错误。
			return nil, err
		}
		// 将 nil 空间列表归一化为空切片。
		if spaces == nil {
			spaces = []uuid.UUID{}
		}
		// 赋值规范化后的空间列表。
		v.AllowedSpaces = spaces
		// 追加至结果切片。
		out = append(out, v)
	}
	// 返回列表以及迭代过程中可能发生的游标错误。
	return out, rows.Err()
}

// Create 生成新 PAT 并仅返回一次明文。
func (s *Service) Create(ctx context.Context, actor space.Actor, input CreateInput) (CreateResult, error) {
	// 去除令牌名称首尾空白。
	name := strings.TrimSpace(input.Name)
	// 校验名称非空且按字符数计算不超过 80。
	if name == "" || len([]rune(name)) > 80 {
		return CreateResult{}, ErrInvalid
	}
	// 清洗、去重并校验权限范围列表。
	scopes, err := NormalizeScopes(input.Scopes)
	// scope 非法时返回错误。
	if err != nil {
		return CreateResult{}, err
	}
	// allowed 存储去重且已鉴权的空间 ID 列表。
	var allowed []uuid.UUID
	// 仅当调用方指定空间限制时逐一去重并校验当前用户访问权限。
	if len(input.AllowedSpaces) > 0 {
		// 记录已检查过的空间 ID，避免重复校验与重复入库。
		seen := map[uuid.UUID]bool{}
		for _, sid := range input.AllowedSpaces {
			// 跳过重复空间 ID。
			if seen[sid] {
				continue
			}
			// 确认创建者自身对目标空间拥有访问权限，否则拒绝提权创建。
			if _, _, err := s.spaces.ResolveAccess(ctx, actor, sid); err != nil {
				return CreateResult{}, ErrForbidden
			}
			// 标记为已通过校验并追加到白名单。
			seen[sid] = true
			allowed = append(allowed, sid)
		}
	}
	// expiresAt 为 nil 时表示令牌永不过期。
	var expiresAt *time.Time
	// 若指定了有效天数则校验范围并换算为过期时间点。
	if input.ExpiresInDays != nil {
		// 读取有效天数取值。
		days := *input.ExpiresInDays
		// 仅允许 1 至 3650 天（约 10 年）范围。
		if days < 1 || days > 3650 {
			return CreateResult{}, ErrInvalid
		}
		// 以当前时间加上对应天数计算过期时间点。
		t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		expiresAt = &t
	}

	// 生成明文令牌、展示前缀与 SHA-256 哈希。
	plaintext, prefix, hash, err := GenerateToken()
	// 随机生成失败时中止创建。
	if err != nil {
		return CreateResult{}, err
	}

	// v 接收 RETURNING 子句返回的持久化元信息。
	var v TokenView
	// spaces 接收数据库返回的空间数组列。
	var spaces []uuid.UUID
	// 将令牌哈希与元信息写入 api_tokens 并立即回读生成字段。
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO api_tokens (user_id, name, token_prefix, token_hash, scopes, allowed_spaces, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, name, token_prefix, scopes, allowed_spaces, last_used_at, expires_at, created_at
	`, actor.ID, name, prefix, hash, scopes, allowed, expiresAt).Scan(
		&v.ID, &v.Name, &v.TokenPrefix, &v.Scopes, &spaces, &v.LastUsedAt, &v.ExpiresAt, &v.CreatedAt,
	)
	// 入库或扫描失败时返回错误。
	if err != nil {
		return CreateResult{}, err
	}
	// 将 nil 空间切片转换为空切片保持 JSON 格式一致。
	if spaces == nil {
		spaces = []uuid.UUID{}
	}
	// 回填归一化后的空间限制列表。
	v.AllowedSpaces = spaces
	// 返回令牌元信息及本次唯一展示的明文令牌。
	return CreateResult{TokenView: v, PlaintextToken: plaintext}, nil
}

// Delete 吊销当前用户自己的 PAT。
func (s *Service) Delete(ctx context.Context, userID, tokenID uuid.UUID) error {
	// 仅删除 id 与 user_id 同时匹配的记录，防止越权吊销他人令牌。
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM api_tokens WHERE id = $1 AND user_id = $2`, tokenID, userID)
	// 数据库执行失败时直接返回错误。
	if err != nil {
		return err
	}
	// 未影响任何行说明令牌不存在或归属不匹配。
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// 删除成功返回 nil。
	return nil
}

// Resolve 校验原始 PAT 并返回授权主体。
func (s *Service) Resolve(ctx context.Context, raw string) (Principal, error) {
	// 去除输入令牌首尾空白字符。
	trimmed := strings.TrimSpace(raw)
	// 快速拒绝缺少固定前缀或随机部分过短的无效令牌。
	if !strings.HasPrefix(trimmed, TokenPrefix) || len(trimmed) < len(TokenPrefix)+16 {
		return Principal{}, ErrAuth
	}
	// 运行时或连接池未初始化时统一按认证失败处理。
	if s.rt == nil || s.rt.Pool() == nil {
		return Principal{}, ErrAuth
	}
	// 计算明文令牌的 SHA-256 哈希用于数据库索引查询。
	hash := crypto.SHA256Hex(trimmed)
	// p 存储解析出的认证主体。
	var p Principal
	// expiresAt 接收令牌可选的过期时间。
	var expiresAt *time.Time
	// 按 token_hash 联表查询令牌授权边界与所属用户当前全局角色。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT t.id, t.user_id, u.global_role, t.scopes, t.allowed_spaces, t.expires_at
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = $1
	`, hash).Scan(&p.TokenID, &p.UserID, &p.Role, &p.Scopes, &p.AllowedSpaces, &expiresAt)
	// 未查到匹配哈希时返回认证失败错误。
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrAuth
	}
	// 其他数据库异常直接上报。
	if err != nil {
		return Principal{}, err
	}
	// 存在过期时间且当前时刻已到达或超过过期时间时拒绝认证。
	if expiresAt != nil && !expiresAt.After(time.Now()) {
		return Principal{}, ErrAuth
	}
	// 尽力更新令牌最近使用时间，忽略非关键写入错误。
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE api_tokens SET last_used_at = now() WHERE id = $1`, p.TokenID)
	// 返回通过校验的调用主体与授权边界。
	return p, nil
}
