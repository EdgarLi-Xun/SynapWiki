// 本文件测试团队同步。
package teamsync

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// TestValidateTeamTarget 验证 Validate Team Target。
func TestValidateTeamTarget(t *testing.T) {
	personal := space.Space{ID: uuid.New(), SpaceType: space.TypePersonal, Visibility: space.VisPrivate, OwnerID: uuid.New()}
	if err := ValidateTeamTarget(personal, true); !errors.Is(err, ErrTargetNotTeam) {
		t.Fatalf("personal target err = %v, want ErrTargetNotTeam", err)
	}

	team := space.Space{ID: uuid.New(), SpaceType: space.TypeTeam, Visibility: space.VisInternal, OwnerID: uuid.New()}
	if err := ValidateTeamTarget(team, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("readonly team target err = %v, want ErrForbidden", err)
	}
	if err := ValidateTeamTarget(team, true); err != nil {
		t.Fatalf("writable team target unexpected err = %v", err)
	}
}

// TestValidateSourceKindAndDocType 验证 Validate Source Kind And Doc Type。
func TestValidateSourceKindAndDocType(t *testing.T) {
	for _, kind := range []string{
		SourceDocument, SourceRoadmap, SourceCheckin, SourceQuiz,
		SourceInbox, SourceSnippet, SourceTemplate, SourceQAConversation, SourceQAMessage,
	} {
		if !ValidateSourceKind(kind) {
			t.Fatalf("expected source kind %q valid", kind)
		}
	}
	for _, bad := range []string{"", "api_token", "user", "audit_log"} {
		if ValidateSourceKind(bad) {
			t.Fatalf("expected source kind %q rejected", bad)
		}
	}
	for _, dt := range []string{"rfc", "tech_doc", "faq", "blog"} {
		if !ValidateDocType(dt) {
			t.Fatalf("expected doc type %q valid", dt)
		}
	}
	if ValidateDocType("roadmap") {
		t.Fatal("roadmap must not be accepted as doc_type")
	}
}

// TestComputeSyncState 验证 Compute Sync State。
func TestComputeSyncState(t *testing.T) {
	h1 := ComputeHash("v1")
	h2 := ComputeHash("v2")
	hOther := ComputeHash("edited-on-team")

	if got := ComputeSyncState(h1, h1, h1, false); got != "synced" {
		t.Fatalf("got %q, want synced", got)
	}
	if got := ComputeSyncState(h2, h1, h1, false); got != "out_of_date" {
		t.Fatalf("got %q, want out_of_date", got)
	}
	if got := ComputeSyncState(h1, h1, hOther, false); got != "conflict" {
		t.Fatalf("got %q, want conflict", got)
	}
	if got := ComputeSyncState(h2, h1, hOther, false); got != "conflict" {
		t.Fatalf("got %q, want conflict", got)
	}
	if got := ComputeSyncState(h1, h1, "", true); got != "target_deleted" {
		t.Fatalf("got %q, want target_deleted", got)
	}
}

// TestExtractAndRewriteAssetURLs 验证 Extract And Rewrite Asset UR Ls。
func TestExtractAndRewriteAssetURLs(t *testing.T) {
	a := uuid.New()
	b := uuid.New()
	mappedA := uuid.New()
	md := "![one](/api/v1/assets/" + a.String() + ") and repeat /api/v1/assets/" + a.String() + " and ![two](/api/v1/assets/" + b.String() + ")"

	ids := ExtractAssetIDs(md)
	if len(ids) != 2 || ids[0] != a || ids[1] != b {
		t.Fatalf("unexpected extracted ids: %+v", ids)
	}
	rewritten := RewriteAssetURLs(md, map[uuid.UUID]uuid.UUID{a: mappedA})
	if strings.Contains(rewritten, a.String()) {
		t.Fatalf("expected source id %s rewritten: %s", a, rewritten)
	}
	if strings.Count(rewritten, mappedA.String()) != 2 {
		t.Fatalf("expected both occurrences replaced with %s: %s", mappedA, rewritten)
	}
	if !strings.Contains(rewritten, b.String()) {
		t.Fatalf("expected unmapped id %s kept intact: %s", b, rewritten)
	}
}

// TestMarkdownBuildersAndErrorCodes 验证 Markdown Builders And Error Codes。
func TestMarkdownBuildersAndErrorCodes(t *testing.T) {
	ct, cm := BuildCheckinMarkdown("Go 进阶", "Context", "2026-12-25", 50, []string{"https://example.com/pr/1"}, "学到了 cancelCause")
	if ct != "Context · 打卡 2026-12-25" || !strings.Contains(cm, "50 分钟") || !strings.Contains(cm, "cancelCause") {
		t.Fatalf("unexpected checkin markdown: %q / %q", ct, cm)
	}

	qt, qm := BuildQuizMarkdown("Go 进阶", "Context", "gpt", "2026-12-25 10:00", "Q1: 取消传播")
	if qt != "Context · 自测题" || !strings.Contains(qm, "生成模型：gpt") || !strings.Contains(qm, "Q1") {
		t.Fatalf("unexpected quiz markdown: %q / %q", qt, qm)
	}

	ib := BuildInboxBatchMarkdown("排错闪念", []inboxBrief{
		{id: uuid.New(), contentMd: "redis OOM", ocrText: "used_memory > maxmemory"},
		{id: uuid.New(), contentMd: "调整 maxmemory-policy"},
	})
	if !strings.Contains(ib, "redis OOM") || !strings.Contains(ib, "OCR: used_memory") || !strings.Contains(ib, "调整 maxmemory-policy") {
		t.Fatalf("unexpected inbox batch markdown: %q", ib)
	}

	conv := BuildQAConversationMarkdown("K8s 排查", []qaBrief{
		{role: "user", contentMd: "OOMKilled 怎么看？"},
		{role: "assistant", contentMd: "看 exit code 137 [1]", citations: []qaCitation{{Index: 1, Title: "K8s FAQ", HeadingPath: "OOM"}}},
	})
	if !strings.Contains(conv, "## 提问") || !strings.Contains(conv, "exit code 137") || !strings.Contains(conv, "[1] K8s FAQ (OOM)") {
		t.Fatalf("unexpected conversation markdown: %q", conv)
	}

	mt, mm := BuildQAMessageMarkdown("什么是 RRF？", "倒数排名融合", []qaCitation{{Index: 1, Title: "RAG 设计"}})
	if mt != "什么是 RRF？" || !strings.Contains(mm, "倒数排名融合") || !strings.Contains(mm, "[1] RAG 设计") {
		t.Fatalf("unexpected message markdown: %q / %q", mt, mm)
	}

	scanErr := &doc.SecretScanError{Result: security.ScanResult{State: "warning"}}
	if errorCode(scanErr) != "SECRET_DETECTED" {
		t.Fatalf("got %s, want SECRET_DETECTED", errorCode(scanErr))
	}
	if errorCode(ErrSyncConflict) != "SYNC_CONFLICT" || errorCode(ErrTargetNotTeam) != "TARGET_NOT_TEAM" {
		t.Fatal("unexpected error codes")
	}
}
