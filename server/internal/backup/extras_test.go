// 本文件测试备份扩展能力。
package backup

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestEncryptAndDecryptBackup 验证 Encrypt And Decrypt Backup。
func TestEncryptAndDecryptBackup(t *testing.T) {
	plain := []byte("synapwiki-backup-payload-123456")
	enc, err := EncryptBackupBytes(plain, "strong-passphrase")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if bytes.Contains(enc, plain) {
		t.Fatal("plaintext leaked in encrypted bytes")
	}
	dec, err := DecryptBackupBytes(enc, "strong-passphrase")
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if !bytes.Equal(dec, plain) {
		t.Fatalf("got %q, want %q", dec, plain)
	}
	if _, err := DecryptBackupBytes(enc, "wrong-pass"); err == nil {
		t.Fatal("expected error with wrong passphrase")
	}
}

// TestUploadS3SigV4AndWebDAV 验证 Upload 3 Sig 4 And Web DAV。
func TestUploadS3SigV4AndWebDAV(t *testing.T) {
	var authHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if err := UploadS3SigV4(context.Background(), srv.URL, "bk", "us-east-1", "AKTEST", "SKTEST", "test.tar.gz", []byte("hi")); err != nil {
		t.Fatalf("s3 upload: %v", err)
	}
	if !strings.HasPrefix(authHeader, "AWS4-HMAC-SHA256 ") {
		t.Fatalf("missing SigV4 header: %q", authHeader)
	}
	if err := UploadWebDAV(context.Background(), srv.URL, "u", "p", "test.tar.gz", []byte("hi")); err != nil {
		t.Fatalf("webdav upload: %v", err)
	}
	if !strings.HasPrefix(authHeader, "Basic ") {
		t.Fatalf("missing Basic header: %q", authHeader)
	}
}

// TestDecryptBackupFileIfNeeded 验证 Decrypt Backup File If Needed。
func TestDecryptBackupFileIfNeeded(t *testing.T) {
	dir := t.TempDir()
	plain := []byte("fake-tar-gz-bytes")
	plainPath := filepath.Join(dir, "plain.sw-backup.tar.gz")
	if err := os.WriteFile(plainPath, plain, 0o600); err != nil {
		t.Fatal(err)
	}
	gotPath, cleanup, err := DecryptBackupFileIfNeeded(plainPath, "")
	if err != nil || cleanup || gotPath != plainPath {
		t.Fatalf("plain path got=(%q,%v,%v)", gotPath, cleanup, err)
	}

	enc, err := EncryptBackupBytes(plain, "pass-1234")
	if err != nil {
		t.Fatal(err)
	}
	encPath := filepath.Join(dir, "enc.sw-backup.tar.gz.enc")
	if err := os.WriteFile(encPath, enc, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecryptBackupFileIfNeeded(encPath, ""); !errors.Is(err, ErrPassphraseRequired) {
		t.Fatalf("empty pass err=%v, want ErrPassphraseRequired", err)
	}
	if _, _, err := DecryptBackupFileIfNeeded(encPath, "bad-pass"); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("bad pass err=%v, want ErrDecryptFailed", err)
	}
	decPath, decCleanup, err := DecryptBackupFileIfNeeded(encPath, "pass-1234")
	if err != nil || !decCleanup {
		t.Fatalf("decrypt got=(%q,%v,%v)", decPath, decCleanup, err)
	}
	defer os.Remove(decPath)
	decBytes, err := os.ReadFile(decPath)
	if err != nil || !bytes.Equal(decBytes, plain) {
		t.Fatalf("decrypted mismatch: %q err=%v", decBytes, err)
	}
}

// TestShouldRunScheduledAndSanitizeErr 验证 Should Run Scheduled And Sanitize Err。
func TestShouldRunScheduledAndSanitizeErr(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	if shouldRunScheduled(now, time.Time{}, BackupPolicy{Enabled: false, IntervalHours: 24}) {
		t.Fatal("disabled policy should not run")
	}
	if !shouldRunScheduled(now, time.Time{}, BackupPolicy{Enabled: true, IntervalHours: 24}) {
		t.Fatal("enabled policy with zero lastRun should run")
	}
	if shouldRunScheduled(now, now.Add(-2*time.Hour), BackupPolicy{Enabled: true, IntervalHours: 24}) {
		t.Fatal("recent run should not re-trigger")
	}
	if !shouldRunScheduled(now, now.Add(-25*time.Hour), BackupPolicy{Enabled: true, IntervalHours: 24}) {
		t.Fatal("elapsed run should trigger")
	}
	sanitized := sanitizeBackupErr(errors.New("upload failed key=my-secret-value\nretry"), "my-secret-value")
	if strings.Contains(sanitized, "my-secret-value") || strings.Contains(sanitized, "\n") {
		t.Fatalf("unsanitized error: %q", sanitized)
	}
}

// TestSpaceBackupScopingAndNormalizeType 验证 Space Backup Scoping And Normalize Type。
func TestSpaceBackupScopingAndNormalizeType(t *testing.T) {
	sid := uuid.New()
	if bt, sp, err := normalizeBackupType(CreateOptions{}); err != nil || bt != "full" || sp != nil {
		t.Fatalf("default got=(%q,%v,%v)", bt, sp, err)
	}
	if bt, sp, err := normalizeBackupType(CreateOptions{ScopeSpaceID: &sid}); err != nil || bt != "space" || sp == nil {
		t.Fatalf("space got=(%q,%v,%v)", bt, sp, err)
	}
	if _, _, err := normalizeBackupType(CreateOptions{BackupType: "space"}); err == nil {
		t.Fatal("space backup without scope_space_id should fail")
	}
	if bt, _, err := normalizeBackupType(CreateOptions{BackupType: "pre_restore_snapshot"}); err != nil || bt != "pre_restore_snapshot" {
		t.Fatalf("pre_restore_snapshot got=(%q,%v)", bt, err)
	}
	if w, skip := spaceTableQuery("documents", &sid); skip || !strings.Contains(w, "space_id = $1") {
		t.Fatalf("documents scope=(%q,%v)", w, skip)
	}
	if _, skip := spaceTableQuery("api_tokens", &sid); !skip {
		t.Fatal("api_tokens should be skipped in space backup")
	}
	if w, skip := spaceTableQuery("api_tokens", nil); skip || w != "" {
		t.Fatalf("full backup api_tokens=(%q,%v)", w, skip)
	}
}

// TestStreamEncryptDecryptSWENC2 验证 Stream Encrypt Decrypt 2。
func TestStreamEncryptDecryptSWENC2(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "in.tar.gz")
	enc := filepath.Join(dir, "out.tar.gz.enc")
	dec := filepath.Join(dir, "dec.tar.gz")
	// 超过 1 MiB 任意内容验证 SWENC2 魔数、完整性与防篡改
	payload := bytes.Repeat([]byte("SynapWiki-Stream-Backup-Block!"), 40000)
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EncryptBackupFileStream(src, enc, "stream-pass-2026"); err != nil {
		t.Fatalf("stream encrypt: %v", err)
	}
	isEnc, err := IsEncryptedBackup(enc)
	if err != nil || !isEnc {
		t.Fatalf("expected encrypted flag, got (%v, %v)", isEnc, err)
	}
	if err := DecryptBackupFileStream(enc, dec, "wrong"); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("wrong pass err=%v, want ErrDecryptFailed", err)
	}
	decPath, cleanup, err := DecryptBackupFileIfNeeded(enc, "stream-pass-2026")
	if err != nil || !cleanup {
		t.Fatalf("DecryptBackupFileIfNeeded got (%q, %v, %v)", decPath, cleanup, err)
	}
	defer os.Remove(decPath)
	got, err := os.ReadFile(decPath)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("round-trip mismatch len=%d want=%d err=%v", len(got), len(payload), err)
	}
	// 模拟末尾尾随脏字节应被拒绝
	encBytes, _ := os.ReadFile(enc)
	tampered := filepath.Join(dir, "tampered.enc")
	_ = os.WriteFile(tampered, append(encBytes, 0x00), 0o600)
	if err := DecryptBackupFileStream(tampered, dec, "stream-pass-2026"); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("trailing garbage err=%v, want ErrDecryptFailed", err)
	}
	// 模拟截断文件应被拒绝
	trunc := filepath.Join(dir, "trunc.enc")
	_ = os.WriteFile(trunc, encBytes[:len(encBytes)-10], 0o600)
	if err := DecryptBackupFileStream(trunc, dec, "stream-pass-2026"); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("truncated err=%v, want ErrDecryptFailed", err)
	}
}
