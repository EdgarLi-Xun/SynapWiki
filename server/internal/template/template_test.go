// 本文件测试文档模板渲染。
package template

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestRenderVariablesAndBuiltIns 验证 Render Variables And Built Ins。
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

// TestIsTemplateVisibleTightensNullSpace 验证 Is Template Visible Tightens Null Space。
func TestIsTemplateVisibleTightensNullSpace(t *testing.T) {
	owner := uuid.New()
	other := uuid.New()
	teamSpace := uuid.New()

	if !IsTemplateVisible(owner, owner, nil, false) {
		t.Fatal("owner should see own null-space template")
	}
	if IsTemplateVisible(other, owner, nil, true) {
		t.Fatal("other user must not see owner's null-space personal template")
	}
	if !IsTemplateVisible(other, owner, &teamSpace, true) {
		t.Fatal("team member should see template synced into accessible team space")
	}
	if IsTemplateVisible(other, owner, &teamSpace, false) {
		t.Fatal("non-member must not see template in inaccessible space")
	}
}
