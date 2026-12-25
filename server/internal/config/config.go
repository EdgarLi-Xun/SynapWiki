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

const (
	SourceEnv  = "env"
	SourceFile = "file"
	SourceNone = "none"
)

// Config 保存服务启动所需的环境配置。
type Config struct {
	HTTPAddr        string
	DataDir         string
	DatabaseURL     string
	DatabaseSource  string
	JWTSecret       string
	EncryptionKey   []byte
	MasterKey       []byte
	SetupToken      string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
	CookieSecure        bool
	MigrateOnStart      bool
	WorkerConcurrency   int
	DisableRegistration bool
	LogLevel            string
	LogFormat           string
	LogFile             string
	LogMaxSizeMB        int
	LogMaxBackups       int
	AuditRetentionDays  int
}

// Load 读取环境变量与可选 config.json，DATABASE_URL 不再作为启动必填项。
func Load() (Config, error) {
	loadDotEnv()

	cfg := Config{
		HTTPAddr:          getenv("HTTP_ADDR", ":8080"),
		DataDir:           getenv("DATA_DIR", "data"),
		JWTSecret:         strings.TrimSpace(os.Getenv("JWT_SECRET")),
		SetupToken:        strings.TrimSpace(os.Getenv("SETUP_TOKEN")),
		AccessTokenTTL:    durationEnv("JWT_ACCESS_TTL", 15*time.Minute),
		RefreshTokenTTL:   durationEnv("JWT_REFRESH_TTL", 7*24*time.Hour),
		CookieSecure:        boolEnv("COOKIE_SECURE", false),
		MigrateOnStart:      boolEnv("MIGRATE_ON_START", true),
		WorkerConcurrency:   intEnv("WORKER_CONCURRENCY", 2),
		DisableRegistration: boolEnv("DISABLE_REGISTRATION", false),
		LogLevel:            strings.ToLower(getenv("LOG_LEVEL", "info")),
		LogFormat:           strings.ToLower(getenv("LOG_FORMAT", "json")),
		LogFile:             strings.TrimSpace(os.Getenv("LOG_FILE")),
		LogMaxSizeMB:        intEnv("LOG_MAX_SIZE_MB", 50),
		LogMaxBackups:       intEnv("LOG_MAX_BACKUPS", 5),
		AuditRetentionDays:  nonNegIntEnv("AUDIT_RETENTION_DAYS", 180),
	}

	if len(cfg.JWTSecret) < 32 {
		return Config{}, fmt.Errorf("JWT_SECRET must be at least 32 characters")
	}

	keyHex := strings.TrimSpace(os.Getenv("ENCRYPTION_KEY"))
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) != 32 {
		return Config{}, fmt.Errorf("ENCRYPTION_KEY must be 64 hex characters")
	}
	cfg.EncryptionKey = key

	if master := strings.TrimSpace(os.Getenv("SW_MASTER_KEY")); master != "" {
		masterKey, err := hex.DecodeString(master)
		if err != nil || len(masterKey) != 32 {
			return Config{}, fmt.Errorf("SW_MASTER_KEY must be 64 hex characters")
		}
		cfg.MasterKey = masterKey
	}

	if err := cfg.resolveDatabase(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// HasDatabaseConfig 表示已从环境变量或 config.json 解析到数据库连接。
func (c Config) HasDatabaseConfig() bool {
	return strings.TrimSpace(c.DatabaseURL) != ""
}

// ConfigPath 返回数据目录中的 config.json 路径。
func (c Config) ConfigPath() string {
	return filepath.Join(c.DataDir, "config.json")
}

func (c *Config) resolveDatabase() error {
	if envURL := strings.TrimSpace(os.Getenv("DATABASE_URL")); envURL != "" {
		c.DatabaseURL = envURL
		c.DatabaseSource = SourceEnv
		return nil
	}
	fileURL, err := ReadDatabaseURL(c.ConfigPath(), c.MasterKey)
	if err != nil {
		return err
	}
	if fileURL != "" {
		c.DatabaseURL = fileURL
		c.DatabaseSource = SourceFile
		return nil
	}
	c.DatabaseSource = SourceNone
	return nil
}

func getenv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func boolEnv(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func durationEnv(key string, fallback time.Duration) time.Duration {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func intEnv(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func nonNegIntEnv(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return fallback
	}
	return parsed
}

func loadDotEnv() {
	for _, path := range []string{".env", "../.env", "../deploy/.env"} {
		file, err := os.Open(path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			value = strings.TrimSpace(value)
			value = strings.Trim(value, `"'`)
			if key == "" {
				continue
			}
			if _, exists := os.LookupEnv(key); !exists {
				_ = os.Setenv(key, value)
			}
		}
		_ = file.Close()
		return
	}
}
