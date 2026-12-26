// 本文件实现基于 HS256 的访问令牌与刷新令牌 JWT 签发及解析校验。

package auth

import (
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// JWT 令牌类型常量，用于区分访问令牌与刷新令牌，防止跨用途混用。
const (
	// TokenTypeAccess 表示用于接口鉴权的短期访问令牌类型。
	TokenTypeAccess = "access"
	// TokenTypeRefresh 表示用于续期会话的长期刷新令牌类型。
	TokenTypeRefresh = "refresh"
)

// Claims 是访问令牌与刷新令牌共用的 JWT 声明。
type Claims struct {
	// Role 保存用户的全局角色标识（如 admin、member、viewer）。
	Role string `json:"role"`
	// TokenType 标识令牌用途，取值对应 TokenTypeAccess 或 TokenTypeRefresh。
	TokenType string `json:"token_type"`
	// TokenVersion 记录签发时的服务端令牌版本号，用于修改密码或登出时吊销旧令牌。
	TokenVersion int `json:"tv"`
	// RegisteredClaims 嵌入 JWT 标准注册声明（包含 Subject、IssuedAt、ExpiresAt、ID 等）。
	jwt.RegisteredClaims
}

// IssueToken 签发指定类型的 JWT（默认 token_version=0，兼容旧调用方）。
func IssueToken(secret, userID, role, tokenType string, ttl time.Duration) (string, error) {
	// 复用带版本号的签发函数，默认将版本号设为 0 以保持兼容。
	return IssueTokenWithVersion(secret, userID, role, tokenType, 0, ttl)
}

// IssueTokenWithVersion 签发携带服务端 token_version 的 JWT。
func IssueTokenWithVersion(secret, userID, role, tokenType string, tokenVersion int, ttl time.Duration) (string, error) {
	// 获取当前时间，作为签发时间与过期时间计算的统一基准。
	now := time.Now()
	// 构造自定义业务声明与标准 JWT 注册声明。
	claims := Claims{
		// 写入用户全局角色。
		Role: role,
		// 写入令牌类型以供解析端校验用途。
		TokenType: tokenType,
		// 写入服务端令牌版本号以支持即时失效控制。
		TokenVersion: tokenVersion,
		// 填充 JWT 标准注册声明字段。
		RegisteredClaims: jwt.RegisteredClaims{
			// 令牌主题设为目标用户 ID 字符串。
			Subject: userID,
			// 签发时间设为当前时刻。
			IssuedAt: jwt.NewNumericDate(now),
			// 过期时间设为当前时刻加上传入有效期。
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			// 为每枚令牌生成随机唯一标识（jti）。
			ID: uuid.NewString(),
		},
	}
	// 使用 HS256 对称签名算法封装声明，生成未签名的 JWT 对象。
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	// 使用服务端密钥字节切片执行签名并返回最终令牌字符串。
	return token.SignedString([]byte(secret))
}

// ParseToken 校验 JWT 并返回声明。
func ParseToken(secret, raw, expectedType string) (*Claims, error) {
	// 解析原始令牌字符串并反序列化到 Claims 结构体，同时在回调中校验签名算法。
	parsed, err := jwt.ParseWithClaims(raw, &Claims{}, func(token *jwt.Token) (any, error) {
		// 严格限定仅接受 HS256 算法，防止算法混淆攻击（如 none 或 RS256 切换）。
		if token.Method != jwt.SigningMethodHS256 {
			// 签名算法不匹配时拒绝返回密钥并报错。
			return nil, fmt.Errorf("unexpected signing method")
		}
		// 算法合法，返回 HMAC 校验所需的服务端密钥字节切片。
		return []byte(secret), nil
	})
	// 若解析、签名校验或标准时间声明校验失败，直接返回错误。
	if err != nil {
		// 向上透传 JWT 解析错误。
		return nil, err
	}
	// 将声明断言为自定义 Claims 指针并确认令牌处于有效状态。
	claims, ok := parsed.Claims.(*Claims)
	if !ok || !parsed.Valid {
		// 类型断言失败或令牌无效时返回统一错误。
		return nil, fmt.Errorf("invalid token")
	}
	// 核对令牌类型是否与调用方预期一致，避免刷新令牌被当作访问令牌使用（反之亦然）。
	if claims.TokenType != expectedType {
		// 令牌用途不符时拒绝并返回错误。
		return nil, fmt.Errorf("unexpected token type")
	}
	// 所有校验通过，返回解析出的令牌声明。
	return claims, nil
}
