package backup

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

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
