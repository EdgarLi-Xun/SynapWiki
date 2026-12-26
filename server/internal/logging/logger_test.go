// 本文件测试日志初始化与脱敏。
package logging

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestParseLevel 验证 Parse Level。
func TestParseLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"debug":   slog.LevelDebug,
		"INFO":    slog.LevelInfo,
		"warn":    slog.LevelWarn,
		"warning": slog.LevelWarn,
		"error":   slog.LevelError,
		"unknown": slog.LevelInfo,
		"":        slog.LevelInfo,
	}
	for input, want := range cases {
		if got := ParseLevel(input); got != want {
			t.Errorf("ParseLevel(%q) = %v, want %v", input, got, want)
		}
	}
}

// TestRedactAndTruncate 验证 Redact And Truncate。
func TestRedactAndTruncate(t *testing.T) {
	raw := "Authorization: Bearer sk-secret-123 postgres://admin:p@ss123@db:5432/sw api_key=abc999 token: xyz"
	got := Redact(raw)
	for _, secret := range []string{"sk-secret-123", "p@ss123", "abc999", "xyz"} {
		if strings.Contains(got, secret) {
			t.Errorf("expected %q to be redacted in %q", secret, got)
		}
	}
	if tr := Truncate("你好世界abc", 4); tr != "你好世界" {
		t.Errorf("Truncate = %q, want %q", tr, "你好世界")
	}
}

// TestRotatingFileWriterRotationAndPrune 验证 Rotating File Writer Rotation And Prune。
func TestRotatingFileWriterRotationAndPrune(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "server.log")
	rw, err := newRotatingFileWriter(logPath, 1, 2)
	if err != nil {
		t.Fatalf("newRotatingFileWriter: %v", err)
	}
	rw.maxBytes = 32
	defer rw.Close()

	for i := 0; i < 6; i++ {
		if _, err := rw.Write([]byte("0123456789abcdef0123456789\n")); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	var rotatedCount int
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "server-") && strings.HasSuffix(e.Name(), ".log") {
			rotatedCount++
		}
	}
	if rotatedCount != 2 {
		t.Fatalf("rotated backups = %d, want 2", rotatedCount)
	}
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("active log file missing: %v", err)
	}
}

// TestSetupFileAndCleanup 验证 Setup File And Cleanup。
func TestSetupFileAndCleanup(t *testing.T) {
	prev := slog.Default()
	defer slog.SetDefault(prev)

	logPath := filepath.Join(t.TempDir(), "nested", "app.log")
	cleanup, err := Setup(Options{
		Level:    "warn",
		Format:   "text",
		FilePath: logPath,
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	slog.Info("should-be-filtered")
	slog.Warn("should-be-written", "k", "v")
	cleanup()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	text := string(data)
	if strings.Contains(text, "should-be-filtered") {
		t.Fatalf("expected info log filtered at warn level, got %q", text)
	}
	if !strings.Contains(text, "should-be-written") {
		t.Fatalf("expected warn log written, got %q", text)
	}
}
