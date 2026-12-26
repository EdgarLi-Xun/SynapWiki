// 本文件测试命令片段。
package snippet

import "testing"

// TestExtractVariables 验证 Extract Variables。
func TestExtractVariables(t *testing.T) {
	vars := ExtractVariables("kubectl logs -n {{ns:default}} {{pod}} --tail={{lines:200}} {{ns:other}}")
	if len(vars) != 3 {
		t.Fatalf("len = %d, want 3: %+v", len(vars), vars)
	}
	if vars[0].Name != "ns" || vars[0].Default != "default" {
		t.Fatalf("var[0] = %+v", vars[0])
	}
	if vars[1].Name != "pod" || vars[1].Default != "" {
		t.Fatalf("var[1] = %+v", vars[1])
	}
	if vars[2].Name != "lines" || vars[2].Default != "200" {
		t.Fatalf("var[2] = %+v", vars[2])
	}
}
