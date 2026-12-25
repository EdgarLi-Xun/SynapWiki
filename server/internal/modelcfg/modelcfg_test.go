package modelcfg

import (
	"strings"
	"testing"
)

func TestDimWarning(t *testing.T) {
	d768, d1024, d1536, d384 := 768, 1024, 1536, 384
	if DimWarning("embedding", &d768) != "" || DimWarning("embedding", &d1024) != "" || DimWarning("embedding", &d1536) != "" {
		t.Fatal("expected no warning for indexed dims")
	}
	w := DimWarning("embedding", &d384)
	if !strings.Contains(w, "384") || !strings.Contains(w, "HNSW") {
		t.Fatalf("unexpected warning: %q", w)
	}
	if DimWarning("chat", &d384) != "" {
		t.Fatal("chat models must not emit embedding dim warning")
	}
}

func TestValidateBaseURLAndPresets(t *testing.T) {
	if validateBaseURL("https://api.openai.com/v1") != nil {
		t.Fatal("expected https url valid")
	}
	if validateBaseURL("http://127.0.0.1:11434") != nil {
		t.Fatal("expected local ollama url valid")
	}
	if validateBaseURL("ftp://example.com") == nil || validateBaseURL("not-a-url") == nil {
		t.Fatal("expected invalid scheme rejected")
	}
	presets := Presets()
	if len(presets) < 6 {
		t.Fatalf("expected presets populated, got %d", len(presets))
	}
}
