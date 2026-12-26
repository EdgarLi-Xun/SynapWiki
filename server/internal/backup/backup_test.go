// 本文件测试备份与恢复。
package backup

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestValidateArchivePathAndLocalName 验证 Validate Archive Path And Local Name。
func TestValidateArchivePathAndLocalName(t *testing.T) {
	for _, bad := range []string{"", "../etc/passwd", "/etc/passwd", `data\..\secret`, "C:/windows/win.ini"} {
		if _, err := ValidateArchivePath(bad); err == nil {
			t.Fatalf("expected error for archive path %q", bad)
		}
	}
	if p, err := ValidateArchivePath("data/users.ndjson"); err != nil || p != "data/users.ndjson" {
		t.Fatalf("got %q, %v", p, err)
	}

	for _, bad := range []string{"", "../x.sw-backup.tar.gz", "a/b.sw-backup.tar.gz", "x.tar.gz"} {
		if _, err := ValidateLocalBackupName(bad); err == nil {
			t.Fatalf("expected error for local backup name %q", bad)
		}
	}
	if n, err := ValidateLocalBackupName("synapwiki-20261225.sw-backup.tar.gz"); err != nil || n == "" {
		t.Fatalf("got %q, %v", n, err)
	}
}

// TestSHA256AndExtractRejectsTraversal 验证 256 And Extract Rejects Traversal。
func TestSHA256AndExtractRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	sample := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(sample, []byte("synapwiki"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, size, err := ComputeFileSHA256(sample)
	if err != nil || size != 9 {
		t.Fatalf("ComputeFileSHA256 size=%d err=%v", size, err)
	}
	if err := VerifyFileSHA256(sample, sum); err != nil {
		t.Fatalf("VerifyFileSHA256 failed: %v", err)
	}
	if err := VerifyFileSHA256(sample, "0000"); err == nil {
		t.Fatal("expected mismatch error")
	}

	badTar := filepath.Join(dir, "bad.sw-backup.tar.gz")
	f, err := os.Create(badTar)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "../escape.txt", Mode: 0o600, Size: 3})
	_, _ = tw.Write([]byte("bad"))
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()

	if err := extractArchiveSafely(badTar, filepath.Join(dir, "out")); err == nil {
		t.Fatal("expected zip-slip style tar traversal rejection")
	}
}

// TestNormalizeLegacyAIModelRow 验证 Normalize Legacy AI Model Row。
func TestNormalizeLegacyAIModelRow(t *testing.T) {
	// 旧版默认 embedding 记录
	out, err := normalizeLegacyAIModelRow([]byte(`{"id":"1","model_type":"embedding","is_default":true}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m["model_types"], []any{"embedding"}) || !reflect.DeepEqual(m["default_for"], []any{"embedding"}) {
		t.Fatalf("unexpected converted row: %v", m)
	}
	if _, exists := m["model_type"]; exists {
		t.Fatalf("expected legacy model_type removed: %v", m)
	}

	// 旧版非默认记录及空类型兜底
	out, err = normalizeLegacyAIModelRow([]byte(`{"id":"2","model_type":"","is_default":false}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m = nil
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m["model_types"], []any{"chat"}) || !reflect.DeepEqual(m["default_for"], []any{}) {
		t.Fatalf("unexpected fallback row: %v", m)
	}

	// 新版记录原样保留，缺失 default_for 时补空数组
	modern := `{"id":"3","model_types":["chat","vlm"],"default_for":["chat"]}`
	out, err = normalizeLegacyAIModelRow([]byte(modern))
	if err != nil || string(out) != modern {
		t.Fatalf("expected modern row untouched, got %q err=%v", string(out), err)
	}
	out, err = normalizeLegacyAIModelRow([]byte(`{"id":"4","model_types":["chat","vlm"]}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m = nil
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m["default_for"], []any{}) {
		t.Fatalf("expected missing default_for filled with empty slice: %v", m)
	}

	// 非法 JSON 报错
	if _, err := normalizeLegacyAIModelRow([]byte(`{bad`)); err == nil {
		t.Fatal("expected invalid json rejected")
	}
}
