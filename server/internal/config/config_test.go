package config

import (
	"os"
	"path/filepath"
	"testing"
)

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
