package modelcfg

import "testing"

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
