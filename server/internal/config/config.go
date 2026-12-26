// Package config 负责从 .env 文件、环境变量与 config.json 加载并校验服务启动配置。
package config

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 数据库连接配置的来源常量。
const (
	// SourceEnv 表示数据库连接串来自环境变量 DATABASE_URL。
	SourceEnv = "env"
	// SourceFile 表示数据库连接串来自数据目录下的 config.json。
	SourceFile = "file"
	// SourceNone 表示当前尚未解析到任何数据库连接串。
	SourceNone = "none"
)

// Config 保存服务启动所需的环境配置。
type Config struct {
	// HTTPAddr 为 HTTP 服务监听地址，默认值为 ":8080"。
	HTTPAddr string
	// DataDir 为本地数据目录路径，用于存放 config.json 等文件，默认值为 "data"。
	DataDir string
	// DatabaseURL 为解析后的 PostgreSQL 连接串；为空表示尚未配置数据库。
	DatabaseURL string
	// DatabaseSource 为数据库连接串来源，取值为 SourceEnv、SourceFile 或 SourceNone。
	DatabaseSource string
	// JWTSecret 为 JWT 签名密钥，必填且长度至少为 32 个字符。
	JWTSecret string
	// EncryptionKey 为通用对称加密密钥，由 64 个十六进制字符解码得到（32 字节）。
	EncryptionKey []byte
	// MasterKey 为可选主密钥（32 字节），用于加解密 config.json 中的数据库连接串；未配置时为 nil。
	MasterKey []byte
	// SetupToken 为可选初始化安装令牌；为空表示未通过环境变量预设。
	SetupToken string
	// AccessTokenTTL 为访问令牌有效期，默认 15 分钟。
	AccessTokenTTL time.Duration
	// RefreshTokenTTL 为刷新令牌有效期，默认 7 天（168 小时）。
	RefreshTokenTTL time.Duration
	// CookieSecure 控制 Cookie 是否启用 Secure 标记，默认 false。
	CookieSecure bool
	// MigrateOnStart 控制服务启动时是否自动执行数据库迁移，默认 true。
	MigrateOnStart bool
	// WorkerConcurrency 为后台任务协程并发数，需为正整数，默认 2。
	WorkerConcurrency int
	// DisableRegistration 控制是否禁用用户自主注册，默认 false。
	DisableRegistration bool
	// AllowPrivateGitImport 控制是否允许从私网地址导入 Git 仓库，默认 false。
	AllowPrivateGitImport bool
	// TrustedOrigins 为可信来源（Origin）白名单，已去除首尾空白和末尾斜杠；未配置时为 nil。
	TrustedOrigins []string
	// BotNotifyWebhookURL 为机器人通知 Webhook URL；为空表示未启用。
	BotNotifyWebhookURL string
	// OIDCProviderName 为 OIDC 身份提供方展示名称，默认 "OIDC"。
	OIDCProviderName string
	// OIDCAuthURL 为 OIDC 授权端点 URL；为空表示未配置。
	OIDCAuthURL string
	// OIDCTokenURL 为 OIDC 令牌交换端点 URL；为空表示未配置。
	OIDCTokenURL string
	// OIDCUserInfoURL 为 OIDC 用户信息端点 URL；为空表示未配置。
	OIDCUserInfoURL string
	// OIDCClientID 为 OIDC 客户端标识；为空表示未配置。
	OIDCClientID string
	// OIDCClientSecret 为 OIDC 客户端密钥；为空表示未配置。
	OIDCClientSecret string
	// OIDCRedirectURL 为 OIDC 登录回调 URL；为空表示未配置。
	OIDCRedirectURL string
	// OIDCScopes 为 OIDC 请求的授权作用域列表（空格分隔），默认 "openid profile email"。
	OIDCScopes string
	// OIDCAutoProvision 控制 OIDC 登录用户不存在时是否自动创建账号，默认 false。
	OIDCAutoProvision bool
	// OIDCDefaultRole 为 OIDC 自动建号时分配的默认角色，默认 "viewer"。
	OIDCDefaultRole string
	// LogLevel 为运行日志级别（小写），默认 "info"。
	LogLevel string
	// LogFormat 为运行日志格式（小写，如 "json" 或 "text"），默认 "json"。
	LogFormat string
	// LogFile 为可选运行日志文件路径；为空表示仅输出至标准输出。
	LogFile string
	// LogMaxSizeMB 为单个日志文件触发轮转的大小阈值（单位 MB），需为正整数，默认 50。
	LogMaxSizeMB int
	// LogMaxBackups 为日志文件轮转保留的历史备份数量，需为正整数，默认 5。
	LogMaxBackups int
	// AuditRetentionDays 为审计日志保留天数，需为非负整数，默认 180。
	AuditRetentionDays int
}

// Load 读取环境变量与可选 config.json，DATABASE_URL 不再作为启动必填项。
func Load() (Config, error) {
	// 优先尝试从候选 .env 文件补充尚未设置的环境变量。
	loadDotEnv()

	// 从环境变量读取并填充各项配置，缺省或非法时回退到默认值。
	cfg := Config{
		// HTTP 监听地址。
		HTTPAddr: getenv("HTTP_ADDR", ":8080"),
		// 本地数据目录。
		DataDir: getenv("DATA_DIR", "data"),
		// JWT 签名密钥（去除首尾空白）。
		JWTSecret: strings.TrimSpace(os.Getenv("JWT_SECRET")),
		// 初始化安装令牌（去除首尾空白）。
		SetupToken: strings.TrimSpace(os.Getenv("SETUP_TOKEN")),
		// 访问令牌有效期，默认 15 分钟。
		AccessTokenTTL: durationEnv("JWT_ACCESS_TTL", 15*time.Minute),
		// 刷新令牌有效期，默认 7 天。
		RefreshTokenTTL: durationEnv("JWT_REFRESH_TTL", 7*24*time.Hour),
		// Cookie Secure 标记，默认关闭。
		CookieSecure: boolEnv("COOKIE_SECURE", false),
		// 启动时自动执行数据库迁移，默认开启。
		MigrateOnStart: boolEnv("MIGRATE_ON_START", true),
		// 后台 worker 并发度，默认 2。
		WorkerConcurrency: intEnv("WORKER_CONCURRENCY", 2),
		// 是否关闭用户注册，默认允许注册。
		DisableRegistration: boolEnv("DISABLE_REGISTRATION", false),
		// 是否允许导入私网 Git 仓库，默认禁止。
		AllowPrivateGitImport: boolEnv("ALLOW_PRIVATE_GIT_IMPORT", false),
		// 逗号分隔的可信 Origin 列表。
		TrustedOrigins: csvEnv("TRUSTED_ORIGINS"),
		// 机器人通知 Webhook 地址（去除首尾空白）。
		BotNotifyWebhookURL: strings.TrimSpace(os.Getenv("BOT_NOTIFY_WEBHOOK_URL")),
		// OIDC 提供方显示名称，默认 OIDC。
		OIDCProviderName: getenv("OIDC_PROVIDER_NAME", "OIDC"),
		// OIDC 授权端点 URL。
		OIDCAuthURL: strings.TrimSpace(os.Getenv("OIDC_AUTH_URL")),
		// OIDC 令牌端点 URL。
		OIDCTokenURL: strings.TrimSpace(os.Getenv("OIDC_TOKEN_URL")),
		// OIDC 用户信息端点 URL。
		OIDCUserInfoURL: strings.TrimSpace(os.Getenv("OIDC_USERINFO_URL")),
		// OIDC 客户端 ID。
		OIDCClientID: strings.TrimSpace(os.Getenv("OIDC_CLIENT_ID")),
		// OIDC 客户端密钥。
		OIDCClientSecret: strings.TrimSpace(os.Getenv("OIDC_CLIENT_SECRET")),
		// OIDC 回调 URL。
		OIDCRedirectURL: strings.TrimSpace(os.Getenv("OIDC_REDIRECT_URL")),
		// OIDC 作用域，默认请求 openid profile email。
		OIDCScopes: getenv("OIDC_SCOPES", "openid profile email"),
		// 是否自动创建 OIDC 首次登录用户，默认关闭。
		OIDCAutoProvision: boolEnv("OIDC_AUTO_PROVISION", false),
		// OIDC 自动创建用户的默认角色，默认 viewer。
		OIDCDefaultRole: getenv("OIDC_DEFAULT_ROLE", "viewer"),
		// 日志级别统一转为小写，默认 info。
		LogLevel: strings.ToLower(getenv("LOG_LEVEL", "info")),
		// 日志格式统一转为小写，默认 json。
		LogFormat: strings.ToLower(getenv("LOG_FORMAT", "json")),
		// 日志文件路径（去除首尾空白）。
		LogFile: strings.TrimSpace(os.Getenv("LOG_FILE")),
		// 单个日志文件轮转上限（MB），默认 50。
		LogMaxSizeMB: intEnv("LOG_MAX_SIZE_MB", 50),
		// 日志备份保留份数，默认 5。
		LogMaxBackups: intEnv("LOG_MAX_BACKUPS", 5),
		// 审计日志保留天数（允许为 0），默认 180。
		AuditRetentionDays: nonNegIntEnv("AUDIT_RETENTION_DAYS", 180),
	}

	// 校验 JWT 签名密钥最小长度，避免使用弱密钥启动服务。
	if len(cfg.JWTSecret) < 32 {
		// 密钥长度不足 32 字符时返回错误并中止加载。
		return Config{}, fmt.Errorf("JWT_SECRET must be at least 32 characters")
	}

	// 读取并清理十六进制编码的数据加密密钥。
	keyHex := strings.TrimSpace(os.Getenv("ENCRYPTION_KEY"))
	// 将十六进制字符串解码为原始字节切片。
	key, err := hex.DecodeString(keyHex)
	// 校验解码成功且密钥长度恰好为 32 字节（64 个十六进制字符）。
	if err != nil || len(key) != 32 {
		// 加密密钥格式或长度不合规时返回错误。
		return Config{}, fmt.Errorf("ENCRYPTION_KEY must be 64 hex characters")
	}
	// 保存解码后的对称加密密钥。
	cfg.EncryptionKey = key

	// 若环境变量提供了可选的 SW_MASTER_KEY，则同样按 32 字节十六进制密钥校验与解码。
	if master := strings.TrimSpace(os.Getenv("SW_MASTER_KEY")); master != "" {
		// 解码主密钥十六进制字符串。
		masterKey, err := hex.DecodeString(master)
		// 校验主密钥解码成功且长度恰好为 32 字节。
		if err != nil || len(masterKey) != 32 {
			// 主密钥无效时返回错误。
			return Config{}, fmt.Errorf("SW_MASTER_KEY must be 64 hex characters")
		}
		// 保存解码后的主密钥。
		cfg.MasterKey = masterKey
	}

	// 按环境变量优先、config.json 次之的顺序解析数据库连接串。
	if err := cfg.resolveDatabase(); err != nil {
		// 数据库配置读取或解密失败时向上返回错误。
		return Config{}, err
	}
	// 返回完成校验与填充的配置结构体。
	return cfg, nil
}

// HasDatabaseConfig 表示已从环境变量或 config.json 解析到数据库连接。
func (c Config) HasDatabaseConfig() bool {
	// 去除首尾空白后非空即视为已配置数据库连接。
	return strings.TrimSpace(c.DatabaseURL) != ""
}

// ConfigPath 返回数据目录中的 config.json 路径。
func (c Config) ConfigPath() string {
	// 拼接 DataDir 与固定文件名 config.json。
	return filepath.Join(c.DataDir, "config.json")
}

// resolveDatabase 按环境变量 DATABASE_URL、config.json 的优先级解析数据库连接串及来源。
func (c *Config) resolveDatabase() error {
	// 优先读取环境变量 DATABASE_URL，非空时直接采纳。
	if envURL := strings.TrimSpace(os.Getenv("DATABASE_URL")); envURL != "" {
		// 记录数据库连接串与环境变量来源标识。
		c.DatabaseURL = envURL
		c.DatabaseSource = SourceEnv
		return nil
	}
	// 环境变量未提供时，尝试从本地 config.json 读取并按需解密。
	fileURL, err := ReadDatabaseURL(c.ConfigPath(), c.MasterKey)
	// 读取、解析或解密失败时返回错误。
	if err != nil {
		return err
	}
	// 文件中存在连接串时记录连接串与文件来源标识。
	if fileURL != "" {
		c.DatabaseURL = fileURL
		c.DatabaseSource = SourceFile
		return nil
	}
	// 两者均未配置时标记来源为 none，允许服务进入初始化流程。
	c.DatabaseSource = SourceNone
	return nil
}

// getenv 读取指定环境变量并去除首尾空白；未设置或为空时返回 fallback。
func getenv(key, fallback string) string {
	// 环境变量非空时直接返回清理后的值。
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	// 否则回退到默认值。
	return fallback
}

// boolEnv 将环境变量解析为布尔值；为空或解析失败时返回 fallback。
func boolEnv(key string, fallback bool) bool {
	// 读取并去除环境变量首尾空白。
	value := strings.TrimSpace(os.Getenv(key))
	// 未配置时直接返回默认值。
	if value == "" {
		return fallback
	}
	// 交由标准库 ParseBool 解析常见布尔字面量。
	parsed, err := strconv.ParseBool(value)
	// 解析失败时回退到默认值。
	if err != nil {
		return fallback
	}
	// 返回解析后的布尔结果。
	return parsed
}

// durationEnv 将环境变量解析为 time.Duration；为空或解析失败时返回 fallback。
func durationEnv(key string, fallback time.Duration) time.Duration {
	// 读取并去除环境变量首尾空白。
	value := strings.TrimSpace(os.Getenv(key))
	// 未配置时直接返回默认值。
	if value == "" {
		return fallback
	}
	// 按 Go 时长格式（如 "15m"、"168h"）解析。
	parsed, err := time.ParseDuration(value)
	// 格式非法时回退到默认值。
	if err != nil {
		return fallback
	}
	// 返回解析后的时长。
	return parsed
}

// intEnv 将环境变量解析为正整数（> 0）；为空、非法或非正数时返回 fallback。
func intEnv(key string, fallback int) int {
	// 读取并去除环境变量首尾空白。
	value := strings.TrimSpace(os.Getenv(key))
	// 未配置时直接返回默认值。
	if value == "" {
		return fallback
	}
	// 解析为十进制整数。
	parsed, err := strconv.Atoi(value)
	// 解析失败或数值不大于 0 时回退到默认值。
	if err != nil || parsed <= 0 {
		return fallback
	}
	// 返回有效的正整数。
	return parsed
}

// nonNegIntEnv 将环境变量解析为非负整数（>= 0）；为空、非法或负数时返回 fallback。
func nonNegIntEnv(key string, fallback int) int {
	// 读取并去除环境变量首尾空白。
	value := strings.TrimSpace(os.Getenv(key))
	// 未配置时直接返回默认值。
	if value == "" {
		return fallback
	}
	// 解析为十进制整数。
	parsed, err := strconv.Atoi(value)
	// 解析失败或数值小于 0 时回退到默认值。
	if err != nil || parsed < 0 {
		return fallback
	}
	// 返回有效的非负整数。
	return parsed
}

// csvEnv 将逗号分隔的环境变量解析为去空并去除末尾斜杠的字符串切片；无有效项时返回 nil。
func csvEnv(key string) []string {
	// 读取并去除环境变量首尾空白。
	raw := strings.TrimSpace(os.Getenv(key))
	// 未配置时返回 nil。
	if raw == "" {
		return nil
	}
	// 按英文逗号拆分原始字符串。
	parts := strings.Split(raw, ",")
	// 预分配结果切片以减少扩容开销。
	out := make([]string, 0, len(parts))
	// 逐项清理空白与尾部斜杠。
	for _, p := range parts {
		// 去除单项首尾空白并裁掉末尾的 "/"。
		trimmed := strings.TrimRight(strings.TrimSpace(p), "/")
		// 仅保留非空条目。
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	// 若过滤后无有效项，统一返回 nil。
	if len(out) == 0 {
		return nil
	}
	// 返回清理后的字符串切片。
	return out
}

// loadDotEnv 按候选路径顺序加载首个存在的 .env 文件，仅填充尚未存在于进程环境中的键值。
func loadDotEnv() {
	// 依次尝试当前目录、上级目录和 deploy 目录下的 .env 文件。
	for _, path := range []string{".env", "../.env", "../deploy/.env"} {
		// 尝试打开候选 .env 文件。
		file, err := os.Open(path)
		// 文件不存在或无法打开时继续尝试下一个路径。
		if err != nil {
			continue
		}
		// 创建按行扫描器逐行解析 KEY=VALUE。
		scanner := bufio.NewScanner(file)
		// 遍历文件中的每一行。
		for scanner.Scan() {
			// 去除当前行首尾空白字符。
			line := strings.TrimSpace(scanner.Text())
			// 跳过空行与以 "#" 开头的注释行。
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			// 按首个 "=" 拆分键和值。
			key, value, ok := strings.Cut(line, "=")
			// 不含 "=" 的非标准行直接忽略。
			if !ok {
				continue
			}
			// 清理键名首尾空白。
			key = strings.TrimSpace(key)
			// 清理值首尾空白。
			value = strings.TrimSpace(value)
			// 去除值外侧成对或首尾出现的单双引号。
			value = strings.Trim(value, `"'`)
			// 键名为空时跳过该行。
			if key == "" {
				continue
			}
			// 仅当当前进程环境尚未设置该键时才写入，避免覆盖外部显式传入的变量。
			if _, exists := os.LookupEnv(key); !exists {
				// 忽略 Setenv 返回值，按尽力而为方式加载。
				_ = os.Setenv(key, value)
			}
		}
		// 关闭当前已读取完毕的 .env 文件句柄。
		_ = file.Close()
		// 命中首个可读的 .env 文件后即停止继续查找。
		return
	}
}
