// 本文件测试路线图笔记与同步。
package roadmap

import (
	"errors"
	"strings"
	"testing"

	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/security"
)

// TestNoteValidatorsAndTags 验证 Note Validators And Tags。
func TestNoteValidatorsAndTags(t *testing.T) {
	if !isValidNoteVisibility("private") || !isValidNoteVisibility("roadmap") {
		t.Fatal("expected private and roadmap visibilities valid")
	}
	if isValidNoteVisibility("public") || isValidNoteVisibility("") {
		t.Fatal("expected invalid note visibilities rejected")
	}

	if !isValidTargetKind("document") || !isValidTargetKind("inbox") {
		t.Fatal("expected document and inbox target kinds valid")
	}
	if isValidTargetKind("blog") || isValidTargetKind("") {
		t.Fatal("expected invalid target kinds rejected")
	}

	for _, dt := range []string{"rfc", "tech_doc", "faq", "blog"} {
		if !isValidDocType(dt) {
			t.Fatalf("expected doc type %q valid", dt)
		}
	}
	if isValidDocType("note") || isValidDocType("roadmap") || isValidDocType("") {
		t.Fatal("expected unsupported doc types rejected")
	}

	tags := normalizeNoteTags([]string{" #Go ", "go", "Go", "", "###", "#pgvector", "rag", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13", "14", "15", "16", "17", "18", "19"})
	if len(tags) != 20 {
		t.Fatalf("tags len = %d, want 20 cap", len(tags))
	}
	if tags[0] != "Go" || tags[1] != "go" || tags[2] != "pgvector" {
		t.Fatalf("unexpected normalized tags head: %+v", tags[:4])
	}
}

// TestBuildInboxPayload 验证 Build Inbox Payload。
func TestBuildInboxPayload(t *testing.T) {
	if got := BuildInboxPayload("标题", "正文内容"); got != "# 标题\n\n正文内容" {
		t.Fatalf("unexpected payload: %q", got)
	}
	if got := BuildInboxPayload("标题", "# 已有标题\n\n正文"); got != "# 已有标题\n\n正文" {
		t.Fatalf("should not duplicate heading: %q", got)
	}
	if got := BuildInboxPayload("仅标题", "   "); got != "# 仅标题" {
		t.Fatalf("unexpected title-only payload: %q", got)
	}
	if got := BuildInboxPayload("", "  纯正文  "); got != "纯正文" {
		t.Fatalf("unexpected body-only payload: %q", got)
	}
}

// TestComputeSyncState 验证 Compute Sync State。
func TestComputeSyncState(t *testing.T) {
	h1 := ComputeNoteHash("v1")
	h2 := ComputeNoteHash("v2")
	hTarget := ComputeNoteHash("edited-externally")

	if got := ComputeSyncState(h1, h1, h1, false); got != "synced" {
		t.Fatalf("got %q, want synced", got)
	}
	if got := ComputeSyncState(h2, h1, h1, false); got != "out_of_date" {
		t.Fatalf("got %q, want out_of_date", got)
	}
	if got := ComputeSyncState(h1, h1, hTarget, false); got != "conflict" {
		t.Fatalf("got %q, want conflict", got)
	}
	if got := ComputeSyncState(h2, h1, hTarget, false); got != "conflict" {
		t.Fatalf("got %q, want conflict when both diverged", got)
	}
	if got := ComputeSyncState(h1, "", hTarget, false); got != "out_of_date" {
		t.Fatalf("empty lastSyncedHash should be out_of_date, got %q", got)
	}
	if got := ComputeSyncState(h1, h1, "", true); got != "target_deleted" {
		t.Fatalf("got %q, want target_deleted", got)
	}
}

// TestBuildCheckinNoteDraft 验证 Build Checkin Note Draft。
func TestBuildCheckinNoteDraft(t *testing.T) {
	title, content := BuildCheckinNoteDraft("Go 进阶", "Context 原理", "2026-12-25", 60, []string{"https://github.com/org/repo", "  "}, "掌握取消传播")
	if title != "Context 原理 · 2026-12-25" {
		t.Fatalf("unexpected title: %q", title)
	}
	for _, want := range []string{"- 路线图：Go 进阶", "- 节点：Context 原理", "- 时长：60 分钟", "- 产出：https://github.com/org/repo", "掌握取消传播"} {
		if !strings.Contains(content, want) {
			t.Fatalf("content missing %q: %s", want, content)
		}
	}

	titleEmpty, contentEmpty := BuildCheckinNoteDraft("", "", "2026-12-25", 0, nil, "")
	if titleEmpty != "学习记录 · 2026-12-25" {
		t.Fatalf("unexpected fallback title: %q", titleEmpty)
	}
	if !strings.Contains(contentEmpty, "待补充学习笔记") {
		t.Fatalf("expected placeholder reflection, got %q", contentEmpty)
	}
}

// TestSyncErrorMapping 验证 Sync Error Mapping。
func TestSyncErrorMapping(t *testing.T) {
	scanErr := &doc.SecretScanError{Result: security.ScanResult{State: "warning"}}
	if syncErrorCode(scanErr) != "SECRET_DETECTED" || !strings.Contains(syncErrorMessage(scanErr), "敏感凭证") {
		t.Fatalf("unexpected secret error mapping: %s / %s", syncErrorCode(scanErr), syncErrorMessage(scanErr))
	}
	if syncErrorCode(ErrSyncConflict) != "SYNC_CONFLICT" {
		t.Fatalf("got %s, want SYNC_CONFLICT", syncErrorCode(ErrSyncConflict))
	}
	if syncErrorCode(ErrForbidden) != "FORBIDDEN" || syncErrorCode(doc.ErrForbidden) != "FORBIDDEN" {
		t.Fatal("expected FORBIDDEN mapping")
	}
	if syncErrorCode(ErrNotFound) != "NOT_FOUND" || syncErrorCode(doc.ErrNotFound) != "NOT_FOUND" {
		t.Fatal("expected NOT_FOUND mapping")
	}
	if syncErrorCode(errors.New("other")) != "SYNC_FAILED" {
		t.Fatal("expected fallback SYNC_FAILED")
	}
}
