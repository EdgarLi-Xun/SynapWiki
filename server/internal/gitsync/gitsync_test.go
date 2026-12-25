package gitsync

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
)

func TestWebhookVerification(t *testing.T) {
	secret := "test-webhook-secret"
	body := []byte(`{"ref":"refs/heads/main"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !VerifyGitHubSignature(secret, body, sig) {
		t.Fatal("expected valid GitHub HMAC signature")
	}
	if VerifyGitHubSignature(secret, body, "sha256=deadbeef") {
		t.Fatal("expected invalid GitHub HMAC signature rejection")
	}

	hash := crypto.SHA256Hex(secret)
	if !VerifyWebhookTokenHash(hash, secret) {
		t.Fatal("expected valid token hash match")
	}
	if VerifyWebhookTokenHash(hash, "wrong") {
		t.Fatal("expected wrong token rejection")
	}
}
