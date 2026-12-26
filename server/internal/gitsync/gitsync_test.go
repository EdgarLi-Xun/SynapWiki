// 本文件测试Git 自动同步。
package gitsync

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
)

// TestWebhookVerification 验证 Webhook Verification。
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
	if !VerifyWebhookRequest(hash, secret, body, sig, "") {
		t.Fatal("expected GitHub signature accepted via VerifyWebhookRequest")
	}
	if VerifyWebhookRequest(hash, secret, body, "sha256=bad", secret) {
		t.Fatal("expected bad GitHub signature rejected even when token header matches")
	}
	if !VerifyWebhookRequest(hash, "", body, "", secret) {
		t.Fatal("expected legacy hash fallback when GitHub signature header absent")
	}
	if VerifyWebhookRequest("", secret, body, "", secret) {
		t.Fatal("expected missing stored hash rejected when GitHub signature header absent")
	}
}
