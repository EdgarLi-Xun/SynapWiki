// 本文件测试审计日志。
package audit

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestParseFilterFromQuery 验证 Parse Filter From Query。
func TestParseFilterFromQuery(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/v1/audit-logs?page=2&page_size=20&category=auth&outcome=denied&from=2026-01-01&to=2026-01-31&q=alice", nil)
	f, err := ParseFilterFromQuery(req)
	if err != nil {
		t.Fatalf("ParseFilterFromQuery: %v", err)
	}
	if f.Page != 2 || f.PageSize != 20 || f.Category != "auth" || f.Outcome != OutcomeDenied || f.Query != "alice" {
		t.Fatalf("unexpected filter: %+v", f)
	}
	if f.From == nil || f.To == nil || !f.To.After(*f.From) {
		t.Fatalf("expected valid date range, got from=%v to=%v", f.From, f.To)
	}

	invalidCases := []string{
		"/api/v1/audit-logs?page=0",
		"/api/v1/audit-logs?page_size=101",
		"/api/v1/audit-logs?outcome=unknown",
		"/api/v1/audit-logs?actor_id=not-uuid",
		"/api/v1/audit-logs?from=bad-date",
		"/api/v1/audit-logs?to=bad-date",
	}
	for _, url := range invalidCases {
		if _, err := ParseFilterFromQuery(httptest.NewRequest("GET", url, nil)); err == nil {
			t.Errorf("expected error for %s", url)
		}
	}
}

// TestBuildWhereClause 验证 Build Where Clause。
func TestBuildWhereClause(t *testing.T) {
	from := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	where, args := buildWhereClause(ListFilter{
		Category: "security",
		Action:   "pat.create",
		Outcome:  OutcomeSuccess,
		From:     &from,
		Query:    `100%_done\x`,
	})
	if !strings.Contains(where, "category = $1") || !strings.Contains(where, "action = $2") ||
		!strings.Contains(where, "outcome = $3") || !strings.Contains(where, "created_at >= $4") ||
		!strings.Contains(where, "ESCAPE '\\'") {
		t.Fatalf("unexpected where clause: %s", where)
	}
	if len(args) != 5 {
		t.Fatalf("args len = %d, want 5", len(args))
	}
	if args[4] != `%100\%\_done\\x%` {
		t.Fatalf("escaped LIKE pattern = %v", args[4])
	}
}

// TestSanitizeDetailsAndCSVCell 验证 Sanitize Details And CSV Cell。
func TestSanitizeDetailsAndCSVCell(t *testing.T) {
	details := sanitizeDetails(map[string]any{
		"password":      "top-secret",
		"api_key":       "sk-123",
		"token":         "pat-123",
		"provider":      "openai",
		"nested":        map[string]any{"secret_key": "abc", "note": "Bearer mytok"},
		"finding_count": 2,
	})
	if details["password"] != "[REDACTED]" || details["api_key"] != "[REDACTED]" || details["token"] != "[REDACTED]" {
		t.Fatalf("sensitive keys not redacted: %+v", details)
	}
	nested := details["nested"].(map[string]any)
	if nested["secret_key"] != "[REDACTED]" || strings.Contains(nested["note"].(string), "mytok") {
		t.Fatalf("nested sensitive values not redacted: %+v", nested)
	}
	if details["provider"] != "openai" || details["finding_count"] != 2 {
		t.Fatalf("non-sensitive fields altered: %+v", details)
	}

	for _, in := range []string{"=CMD()", "+1", "-2", "@sum", "\tx", "\rx", " =1"} {
		if !strings.HasPrefix(sanitizeCSVCell(in), "'") {
			t.Errorf("expected CSV cell %q to be prefixed with quote", in)
		}
	}
	if got := sanitizeCSVCell("normal text"); got != "normal text" {
		t.Errorf("unexpected sanitizeCSVCell result: %q", got)
	}
}

// TestRecordNilSafe 验证 Record Nil Safe。
func TestRecordNilSafe(t *testing.T) {
	var svc *Service
	svc.RecordFromRequest(nil, Entry{Category: "auth", Action: "auth.logout"})
}
