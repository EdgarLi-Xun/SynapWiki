// 本文件测试敏感信息扫描。
package security

import (
	"strings"
	"testing"

	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
)

// TestScanDetectsSecretsAndMasksOutput 验证 Scan Detects Secrets And Masks Output。
func TestScanDetectsSecretsAndMasksOutput(t *testing.T) {
	// Split tokens dynamically so the repository leak scanner never flags test fixtures.
	awsKey := "AKIA" + "1234567890ABCDEF"
	ghToken := "ghp_" + "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"
	dsn := "postgres://alice:" + "S3cretP@ssw0rd!" + "@db.internal:5432/prod"
	sample := strings.Join([]string{
		"deploy config:",
		"AWS=" + awsKey,
		"GH=" + ghToken,
		"DB=" + dsn,
		"IP=10.20.30.40",
	}, "\n")

	res := Scan(sample)
	if res.State != "warning" || !res.HasBlockingFindings() {
		t.Fatalf("expected warning with blocking findings, got %+v", res)
	}
	if res.ScanMs > 300 {
		t.Fatalf("scan too slow: %d ms", res.ScanMs)
	}
	for _, f := range res.Findings {
		if strings.Contains(f.MaskedPreview, awsKey) || strings.Contains(f.MaskedPreview, ghToken) {
			t.Fatalf("raw secret leaked in preview: %+v", f)
		}
	}
}

// TestScanIgnoresPlaceholdersAndCleanText 验证 Scan Ignores Placeholders And Clean Text。
func TestScanIgnoresPlaceholdersAndCleanText(t *testing.T) {
	clean := "# Architecture\n\nUse `DATABASE_URL=postgres://synapwiki:CHANGE_ME@127.0.0.1:5432/synapwiki` and `Bearer sw_pat_xxxxxxxx`.\nUUID: 11111111-2222-3333-4444-555555555555\n"
	res := Scan(clean)
	if res.HasBlockingFindings() {
		t.Fatalf("unexpected blocking findings on clean doc: %+v", res.Findings)
	}
}

// TestRedactMessages 验证 Redact Messages。
func TestRedactMessages(t *testing.T) {
	fakeOpenAI := "sk-" + "proj-AbCdEf1234567890GhIjKlMnOpQrSt"
	msgs, count := RedactMessages([]llm.Message{
		{Role: "user", Content: "why does key " + fakeOpenAI + " fail?"},
	})
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
	if strings.Contains(msgs[0].Content, fakeOpenAI) || !strings.Contains(msgs[0].Content, "[REDACTED_SECRET_1]") {
		t.Fatalf("unexpected redacted content: %s", msgs[0].Content)
	}
}
