// 本文件测试RAG 索引后台任务。
package worker

import "testing"

// TestEffectiveVisibility 验证 Effective Visibility。
func TestEffectiveVisibility(t *testing.T) {
	pub := "public"
	priv := "private"
	if got := EffectiveVisibility("personal", "public", &pub); got != "private" {
		t.Fatalf("personal space must always be private, got %s", got)
	}
	if got := EffectiveVisibility("team", "internal", &priv); got != "private" {
		t.Fatalf("doc override must win, got %s", got)
	}
	if got := EffectiveVisibility("team", "internal", nil); got != "internal" {
		t.Fatalf("expected inherit space visibility, got %s", got)
	}
}

// TestShouldSkipIndex 验证 Should Skip Index。
func TestShouldSkipIndex(t *testing.T) {
	hash := "abc123"
	if !ShouldSkipIndex(false, "ready", &hash, "abc123", 3) {
		t.Fatal("expected skip when ready, hash unchanged, and chunks exist")
	}
	if ShouldSkipIndex(true, "ready", &hash, "abc123", 3) {
		t.Fatal("force reindex must not skip")
	}
	if ShouldSkipIndex(false, "ready", &hash, "different", 3) {
		t.Fatal("changed hash must not skip")
	}
	if ShouldSkipIndex(false, "ready", &hash, "abc123", 0) {
		t.Fatal("zero chunks must not skip")
	}
	if ShouldSkipIndex(false, "failed", &hash, "abc123", 3) {
		t.Fatal("failed status must not skip")
	}
}
