// 本文件测试个人访问令牌。
package pat

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestGenerateTokenAndScopes 验证 Generate Token And Scopes。
func TestGenerateTokenAndScopes(t *testing.T) {
	raw, prefix, hash, err := GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	if !strings.HasPrefix(raw, TokenPrefix) {
		t.Fatalf("raw token missing prefix: %s", raw)
	}
	if !strings.HasPrefix(raw, prefix) || len(prefix) > len(raw) {
		t.Fatalf("bad prefix %q for %q", prefix, raw)
	}
	if len(hash) != 64 || strings.Contains(hash, raw) {
		t.Fatalf("bad hash: %q", hash)
	}

	scopes, err := NormalizeScopes(nil)
	if err != nil || len(scopes) != 1 || scopes[0] != "read" {
		t.Fatalf("default scopes = %v, %v", scopes, err)
	}
	scopes, err = NormalizeScopes([]string{"READ", "mcp", "read"})
	if err != nil || len(scopes) != 2 {
		t.Fatalf("dedup scopes = %v, %v", scopes, err)
	}
	if _, err := NormalizeScopes([]string{"superadmin"}); err == nil {
		t.Fatal("expected error for unknown scope")
	}
}

// TestPrincipalIntersectSpaces 验证 Principal Intersect Spaces。
func TestPrincipalIntersectSpaces(t *testing.T) {
	s1 := uuid.New()
	s2 := uuid.New()
	s3 := uuid.New()

	unrestricted := Principal{UserID: uuid.New(), Scopes: []string{"read"}}
	ids, ok := unrestricted.IntersectSpaces([]uuid.UUID{s1})
	if !ok || len(ids) != 1 || ids[0] != s1 {
		t.Fatalf("unrestricted intersect = %v, %v", ids, ok)
	}

	scoped := Principal{UserID: uuid.New(), Scopes: []string{"read"}, AllowedSpaces: []uuid.UUID{s1, s2}}
	ids, ok = scoped.IntersectSpaces(nil)
	if !ok || len(ids) != 2 {
		t.Fatalf("scoped empty req = %v, %v", ids, ok)
	}
	ids, ok = scoped.IntersectSpaces([]uuid.UUID{s2, s3})
	if !ok || len(ids) != 1 || ids[0] != s2 {
		t.Fatalf("scoped partial = %v, %v", ids, ok)
	}
	if _, ok = scoped.IntersectSpaces([]uuid.UUID{s3}); ok {
		t.Fatal("expected disallowed space intersection to be false")
	}
}
