// 本文件测试本地附件存储。
package storage

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

var minimalPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89,
}

// TestSaveAndOpenImage 验证 Save And Open Image。
func TestSaveAndOpenImage(t *testing.T) {
	store, err := NewLocalDisk(t.TempDir())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	key, size, detected, err := store.Save(context.Background(), bytes.NewReader(minimalPNG), "shot.png", "image/png")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if size != int64(len(minimalPNG)) || !strings.HasSuffix(key, ".png") || detected != "image/png" {
		t.Fatalf("key=%s size=%d detected=%s", key, size, detected)
	}
	file, _, err := store.Open(key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = file.Close()
	if err := store.Delete(key); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, _, err := store.Open(key); err == nil {
		t.Fatal("expected deleted file to be missing")
	}
}

// TestRejectPathTraversalAndUnknownType 验证 Reject Path Traversal And Unknown Type。
func TestRejectPathTraversalAndUnknownType(t *testing.T) {
	store, err := NewLocalDisk(t.TempDir())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, _, err := store.Open("../secret.txt"); err == nil {
		t.Fatal("expected traversal to fail")
	}
	if _, _, _, err := store.Save(context.Background(), bytes.NewReader([]byte("<html><script>alert(1)</script></html>")), "fake.png", "image/png"); err == nil {
		t.Fatal("expected spoofed png to fail")
	}
	if _, _, _, err := store.Save(context.Background(), bytes.NewReader([]byte("x")), "note.txt", "text/plain"); err == nil {
		t.Fatal("expected unsupported type")
	}
}
