// 本文件测试OIDC 单点登录流程。
package auth

import (
	"testing"
	"time"

	"github.com/synapwiki/synapwiki/server/internal/config"
)

// TestSSOStateAndEnabled 验证 SSO State And Enabled。
func TestSSOStateAndEnabled(t *testing.T) {
	if SSOEnabled(config.Config{}) {
		t.Fatal("empty config should disable SSO")
	}
	secret := "0123456789abcdef0123456789abcdef"
	now := time.Now()
	state, err := SignSSOState(secret, now)
	if err != nil {
		t.Fatalf("sign state: %v", err)
	}
	if !VerifySSOState(secret, state, now.Add(time.Minute)) {
		t.Fatal("expected valid state")
	}
	if VerifySSOState(secret, state, now.Add(15*time.Minute)) {
		t.Fatal("expected expired state rejected")
	}
	if VerifySSOState("wrong-secret-0123456789abcdef0123", state, now) {
		t.Fatal("expected tampered secret rejected")
	}
}
