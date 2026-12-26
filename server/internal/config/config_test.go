// 本文件测试配置加载与校验。
package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestResolveDatabasePriority 验证 Resolve Database Priority。
func TestResolveDatabasePriority(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	t.Setenv("DATA_DIR", dir)
	t.Setenv("DATABASE_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load none: %v", err)
	}
	if cfg.HasDatabaseConfig() || cfg.DatabaseSource != SourceNone {
		t.Fatalf("expected none, got %#v", cfg)
	}

	if err := WriteDatabaseURL(filepath.Join(dir, "config.json"), "postgres://file-user:file-pass@127.0.0.1:5432/filedb", nil); err != nil {
		t.Fatalf("write file: %v", err)
	}
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load file: %v", err)
	}
	if cfg.DatabaseSource != SourceFile || cfg.DatabaseURL != "postgres://file-user:file-pass@127.0.0.1:5432/filedb" {
		t.Fatalf("expected file source, got %#v", cfg)
	}

	t.Setenv("DATABASE_URL", "postgres://env-user:env-pass@127.0.0.1:5432/envdb")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load env: %v", err)
	}
	if cfg.DatabaseSource != SourceEnv || cfg.DatabaseURL != "postgres://env-user:env-pass@127.0.0.1:5432/envdb" {
		t.Fatalf("expected env to win, got %#v", cfg)
	}
}

// TestWriteDatabaseURLPermissions 验证 Write Database URL Permissions。
func TestWriteDatabaseURLPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := WriteDatabaseURL(path, "postgres://u:p@localhost:5432/db", nil); err != nil {
		t.Fatalf("write: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm()&0o077 != 0 && os.PathSeparator != '\\' {
		t.Fatalf("perm = %o, want 0600", info.Mode().Perm())
	}
}

// TestDisableRegistrationEnv 验证 Disable Registration Env。
func TestDisableRegistrationEnv(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	t.Setenv("DATA_DIR", dir)
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DISABLE_REGISTRATION", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load default: %v", err)
	}
	if cfg.DisableRegistration {
		t.Fatal("expected DisableRegistration false by default")
	}

	t.Setenv("DISABLE_REGISTRATION", "true")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load locked: %v", err)
	}
	if !cfg.DisableRegistration {
		t.Fatal("expected DisableRegistration true when env is true")
	}
}

// TestLoggingAndAuditEnvDefaultsAndOverrides 验证 Logging And Audit Env Defaults And Overrides。
func TestLoggingAndAuditEnvDefaultsAndOverrides(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	t.Setenv("DATA_DIR", dir)
	t.Setenv("DATABASE_URL", "")
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("LOG_FORMAT", "")
	t.Setenv("LOG_FILE", "")
	t.Setenv("LOG_MAX_SIZE_MB", "")
	t.Setenv("LOG_MAX_BACKUPS", "")
	t.Setenv("AUDIT_RETENTION_DAYS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load default: %v", err)
	}
	if cfg.LogLevel != "info" || cfg.LogFormat != "json" || cfg.LogFile != "" ||
		cfg.LogMaxSizeMB != 50 || cfg.LogMaxBackups != 5 || cfg.AuditRetentionDays != 180 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	t.Setenv("LOG_LEVEL", "DEBUG")
	t.Setenv("LOG_FORMAT", "TEXT")
	t.Setenv("LOG_FILE", "logs/app.log")
	t.Setenv("LOG_MAX_SIZE_MB", "10")
	t.Setenv("LOG_MAX_BACKUPS", "3")
	t.Setenv("AUDIT_RETENTION_DAYS", "0")

	cfg, err = Load()
	if err != nil {
		t.Fatalf("load overrides: %v", err)
	}
	if cfg.LogLevel != "debug" || cfg.LogFormat != "text" || cfg.LogFile != "logs/app.log" ||
		cfg.LogMaxSizeMB != 10 || cfg.LogMaxBackups != 3 || cfg.AuditRetentionDays != 0 {
		t.Fatalf("unexpected overrides: %+v", cfg)
	}
}
