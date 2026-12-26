// 本文件测试分享链接。
package share

import (
	"testing"
	"time"
)

// TestShareSessionSignAndVerify 验证 Share Session Sign And Verify。
func TestShareSessionSignAndVerify(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	tok := "abcdef1234567890"
	sig := SignShareSession(secret, tok, time.Now().Add(time.Minute))
	if !VerifyShareSession(secret, tok, sig) {
		t.Fatal("expected valid share session")
	}
	if VerifyShareSession(secret, "other-token", sig) {
		t.Fatal("session must bind to share token")
	}
	expired := SignShareSession(secret, tok, time.Now().Add(-time.Minute))
	if VerifyShareSession(secret, tok, expired) {
		t.Fatal("expired session must fail")
	}
}
