// 本文件测试JWT 签发与解析。
package auth

import (
	"testing"
	"time"
)

// TestIssueAndParseToken 验证 Issue And Parse Token。
func TestIssueAndParseToken(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	raw, err := IssueToken(secret, "user-1", "admin", TokenTypeAccess, time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	claims, err := ParseToken(secret, raw, TokenTypeAccess)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if claims.Subject != "user-1" || claims.Role != "admin" {
		t.Fatalf("claims = %#v", claims)
	}
	if _, err := ParseToken(secret, raw, TokenTypeRefresh); err == nil {
		t.Fatal("expected token type mismatch")
	}
}

// TestParseExpiredToken 验证 Parse Expired Token。
func TestParseExpiredToken(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	raw, err := IssueToken(secret, "user-1", "member", TokenTypeAccess, -time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := ParseToken(secret, raw, TokenTypeAccess); err == nil {
		t.Fatal("expected expired token to fail")
	}
}
