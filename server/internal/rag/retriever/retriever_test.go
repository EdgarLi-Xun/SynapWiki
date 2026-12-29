// 本文件测试混合检索。
package retriever

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestPermissionIsolationMatrix 验证 Permission Isolation Matrix。
func TestPermissionIsolationMatrix(t *testing.T) {
	admin := uuid.New()
	memberA := uuid.New()
	memberB := uuid.New()
	viewer := uuid.New()

	cases := []struct {
		name      string
		actor     uuid.UUID
		spaceType string
		spaceVis  string
		spOwner   uuid.UUID
		isMember  bool
		docVis    string
		docOwner  uuid.UUID
		want      bool
	}{
		{"owner reads own personal", memberA, "personal", "private", memberA, false, "private", memberA, true},
		{"admin blocked from memberA personal", admin, "personal", "private", memberA, false, "private", memberA, false},
		{"admin blocked even if personal marked public", admin, "personal", "public", memberA, false, "public", memberA, false},
		{"memberB blocked from memberA personal", memberB, "personal", "private", memberA, false, "private", memberA, false},
		{"viewer blocked from restricted private team", viewer, "team", "private", memberA, false, "private", memberA, false},
		{"non-member blocked from private team internal doc", memberB, "team", "private", memberA, false, "internal", memberA, false},
		{"memberA reads private team doc", memberA, "team", "private", memberA, true, "internal", memberB, true},
		{"memberA blocked from memberB private doc in team", memberA, "team", "internal", memberA, true, "private", memberB, false},
		{"memberB reads own private doc in team", memberB, "team", "internal", memberA, true, "private", memberB, true},
		{"viewer reads internal team doc", viewer, "team", "internal", memberA, false, "internal", memberA, true},
		{"viewer reads public team doc", viewer, "team", "public", memberA, false, "public", memberA, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := IsChunkAllowed(tc.actor, tc.spaceType, tc.spaceVis, tc.spOwner, tc.isMember, tc.docVis, tc.docOwner)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestFilterCandidatesAndStale 验证 Filter Candidates And Stale。
func TestFilterCandidatesAndStale(t *testing.T) {
	low := 0.2
	high := 0.72
	items := []ChunkHit{
		{Title: "low", RerankScore: &low},
		{Title: "high", RerankScore: &high},
	}
	filtered := FilterCandidates(items, true, DefaultMinConfidence)
	if len(filtered) != 1 || filtered[0].Title != "high" {
		t.Fatalf("rerank filter = %+v", filtered)
	}

	lexItems := []ChunkHit{
		{Title: "exact", ExactTSVMatch: true, LexScore: 0.05},
		{Title: "noise", ExactTSVMatch: false, LexScore: 0.02, VecScore: 0.1},
	}
	lexFiltered := FilterCandidates(lexItems, false, DefaultMinConfidence)
	if len(lexFiltered) != 1 || lexFiltered[0].Title != "exact" {
		t.Fatalf("lex filter = %+v", lexFiltered)
	}

	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(time.Hour)
	if !IsStale("deprecated", &future, time.Now()) || !IsStale("published", &past, time.Now()) || IsStale("published", &future, time.Now()) {
		t.Fatal("stale detection mismatch")
	}

	snip := BuildSnippet(strings.Repeat("a", 80)+" ERR_CONN_RESET "+strings.Repeat("b", 200), "ERR_CONN_RESET", 60)
	if !strings.Contains(snip, "ERR_CONN_RESET") {
		t.Fatalf("snippet lost keyword: %q", snip)
	}
}

// TestStripBreadcrumbPrefix 验证 Strip Breadcrumb Prefix 仅剥离匹配的分块顶部面包屑行。
func TestStripBreadcrumbPrefix(t *testing.T) {
	hp := "个人空间 > 运维 > Redis > Linux 下安装"
	cases := []struct {
		name    string
		content string
		hp      string
		want    string
	}{
		{"lf prefix", "[" + hp + "]\n正文内容", hp, "正文内容"},
		{"crlf prefix", "[" + hp + "]\r\n\r\n正文内容", hp, "正文内容"},
		{"empty hp", "[" + hp + "]\n正文内容", "", "[" + hp + "]\n正文内容"},
		{"mismatch hp", "[其他路径]\n正文内容", hp, "[其他路径]\n正文内容"},
		{"inline bracket no newline", "[" + hp + "] 正文内容", hp, "[" + hp + "] 正文内容"},
		{"empty body fallback", "[" + hp + "]\n   ", hp, "[" + hp + "]\n   "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripBreadcrumbPrefix(tc.content, tc.hp); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
