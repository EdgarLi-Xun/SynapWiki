// 本文件测试模型任务路由类型校验。
package modelcfg

import "testing"

// TestValidTaskTypes 验证 Valid Task Types。
func TestValidTaskTypes(t *testing.T) {
	for _, tt := range []string{"chat", "deep_synthesis", "assist", "ocr", "embedding", "rerank"} {
		if !validTaskTypes[tt] {
			t.Fatalf("expected valid task type %q", tt)
		}
	}
	if validTaskTypes["unknown"] {
		t.Fatal("unexpected valid unknown task type")
	}
}
