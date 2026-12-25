package template

import (
	"strings"
	"testing"
)

func TestRenderVariablesAndBuiltIns(t *testing.T) {
	out := Render("date={{date}} author={{author}} space={{space}} br={{branch}}", Vars{
		Date: "2026-12-25", Author: "alice", Space: "eng", Branch: "feat/x",
	})
	want := "date=2026-12-25 author=alice space=eng br=feat/x"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
	builtIns := BuiltIns()
	if len(builtIns) < 6 {
		t.Fatalf("expected >= 6 built-in templates, got %d", len(builtIns))
	}
	if !strings.Contains(builtIns[0].ContentMd, "{{date}}") {
		t.Fatal("expected {{date}} placeholder in built-in RFC")
	}
}
