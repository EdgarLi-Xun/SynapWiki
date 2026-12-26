// 本文件测试文档需求与知识洞察。
package docrequest

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestToggleUpvote 验证 Toggle Upvote。
func TestToggleUpvote(t *testing.T) {
	u1, u2 := uuid.New(), uuid.New()
	list := ToggleUpvote(nil, u1)
	if len(list) != 1 || list[0] != u1 {
		t.Fatalf("add failed: %v", list)
	}
	list = ToggleUpvote(list, u2)
	if len(list) != 2 {
		t.Fatalf("second add failed: %v", list)
	}
	list = ToggleUpvote(list, u1)
	if len(list) != 1 || list[0] != u2 {
		t.Fatalf("toggle off failed: %v", list)
	}
}

// TestExtractHotTerms 验证 Extract Hot Terms。
func TestExtractHotTerms(t *testing.T) {
	terms := extractHotTerms([]string{
		"怎么解决 ERR_CONN_RESET 报错",
		"ERR_CONN_RESET 和 pgvector 索引",
		"pgvector 报错如何处理",
	}, 5)
	if len(terms) < 2 {
		t.Fatalf("got terms: %+v", terms)
	}
	if terms[0].Tag != "ERR_CONN_RESET" || terms[0].Count != 2 {
		t.Fatalf("top term got %+v", terms[0])
	}
}

// TestFormatWeeklyDigestText 验证 Format Weekly Digest Text。
func TestFormatWeeklyDigestText(t *testing.T) {
	text := FormatWeeklyDigestText(WeeklyDigest{
		SpaceName:      "Backend",
		PeriodStart:    "2026-12-19",
		PeriodEnd:      "2026-12-26",
		NewDocsCount:   3,
		UpdatedCount:   7,
		StaleCount:     2,
		OpenReqCount:   1,
		CheckinMinutes: 120,
		ActiveLearners: 2,
		BlindSpotTerms: []TagCount{{Tag: "pgvector", Count: 3}},
		StaleDocs:      []DigestDocItem{{Title: "Redis Guide"}},
	})
	for _, want := range []string{"Backend", "新增文档 3", "pgvector(3)", "Redis Guide"} {
		if !strings.Contains(text, want) {
			t.Fatalf("digest text missing %q: %s", want, text)
		}
	}
}
