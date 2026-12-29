// 本文件测试模型配置管理。
package modelcfg

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// TestDimWarning 验证 Dim Warning。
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
	if DimWarningForTypes([]string{"chat", "vlm"}, &d384) != "" {
		t.Fatal("non-embedding multi-type models must not emit dim warning")
	}
	if DimWarningForTypes([]string{"chat", "embedding"}, &d384) == "" {
		t.Fatal("multi-type model containing embedding must emit dim warning")
	}
}

// TestNormalizeModelTypesAndDefaultFor 验证 Normalize Model Types And Default For。
func TestNormalizeModelTypesAndDefaultFor(t *testing.T) {
	got, err := NormalizeModelTypes([]string{"vlm", "chat", "chat", " embedding "})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"chat", "embedding", "vlm"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("NormalizeModelTypes = %v, want %v", got, want)
	}
	if _, err := NormalizeModelTypes(nil); err == nil {
		t.Fatal("expected empty model types rejected")
	}
	if _, err := NormalizeModelTypes([]string{"chat", "audio"}); err == nil {
		t.Fatal("expected unknown model type rejected")
	}

	def, err := NormalizeDefaultFor(want, []string{"vlm", "chat", "vlm"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(def, []string{"chat", "vlm"}) {
		t.Fatalf("NormalizeDefaultFor = %v, want [chat vlm]", def)
	}
	if _, err := NormalizeDefaultFor(want, []string{"rerank"}); err == nil {
		t.Fatal("expected default_for outside model_types rejected")
	}
	emptyDef, err := NormalizeDefaultFor(want, []string{})
	if err != nil || len(emptyDef) != 0 {
		t.Fatalf("expected empty default_for allowed, got %v err=%v", emptyDef, err)
	}
}

// TestResolveCreateTypes 验证 Resolve Create Types。
func TestResolveCreateTypes(t *testing.T) {
	// 多类型显式指定 default_for
	mt, df, err := resolveCreateTypes(CreateInput{
		ModelTypes: []string{"vlm", "chat", "rerank"},
		DefaultFor: []string{"vlm"},
	})
	if err != nil || !reflect.DeepEqual(mt, []string{"chat", "rerank", "vlm"}) || !reflect.DeepEqual(df, []string{"vlm"}) {
		t.Fatalf("got mt=%v df=%v err=%v", mt, df, err)
	}
	// 显式空 default_for 不应被 is_default=true 覆盖
	mt, df, err = resolveCreateTypes(CreateInput{
		ModelTypes: []string{"chat", "vlm"},
		DefaultFor: []string{},
		IsDefault:  true,
	})
	if err != nil || len(df) != 0 {
		t.Fatalf("expected empty default_for preserved, got mt=%v df=%v err=%v", mt, df, err)
	}
	// 多类型仅传 is_default=true 时默认全部勾选类型
	mt, df, err = resolveCreateTypes(CreateInput{
		ModelTypes: []string{"chat", "embedding", "rerank", "vlm"},
		IsDefault:  true,
	})
	if err != nil || !reflect.DeepEqual(df, mt) {
		t.Fatalf("expected all selected types default, got mt=%v df=%v err=%v", mt, df, err)
	}
	// 兼容旧版单值字段
	mt, df, err = resolveCreateTypes(CreateInput{ModelType: "vlm", IsDefault: true})
	if err != nil || !reflect.DeepEqual(mt, []string{"vlm"}) || !reflect.DeepEqual(df, []string{"vlm"}) {
		t.Fatalf("legacy create got mt=%v df=%v err=%v", mt, df, err)
	}
	// 缺失类型或越界默认应拒绝
	if _, _, err := resolveCreateTypes(CreateInput{}); err == nil {
		t.Fatal("expected missing model type rejected")
	}
	if _, _, err := resolveCreateTypes(CreateInput{ModelTypes: []string{"chat"}, DefaultFor: []string{"vlm"}}); err == nil {
		t.Fatal("expected default_for outside model_types rejected")
	}
}

// TestResolveUpdateTypes 验证 Resolve Update Types。
func TestResolveUpdateTypes(t *testing.T) {
	// 取消某类型时自动剔除其默认角色
	newTypes := []string{"chat", "vlm"}
	mt, df, err := resolveUpdateTypes([]string{"chat", "embedding", "vlm"}, []string{"embedding", "vlm"}, UpdateInput{
		ModelTypes: &newTypes,
	})
	if err != nil || !reflect.DeepEqual(mt, []string{"chat", "vlm"}) || !reflect.DeepEqual(df, []string{"vlm"}) {
		t.Fatalf("got mt=%v df=%v err=%v", mt, df, err)
	}

	// 单类型原子切换不影响其他默认角色
	dtChat := "chat"
	wantTrue := true
	mt, df, err = resolveUpdateTypes([]string{"chat", "vlm"}, []string{"vlm"}, UpdateInput{
		DefaultType: &dtChat,
		IsDefault:   &wantTrue,
	})
	if err != nil || !reflect.DeepEqual(df, []string{"chat", "vlm"}) {
		t.Fatalf("expected both chat and vlm default, got mt=%v df=%v err=%v", mt, df, err)
	}
	wantFalse := false
	_, df, err = resolveUpdateTypes([]string{"chat", "vlm"}, []string{"chat", "vlm"}, UpdateInput{
		DefaultType: &dtChat,
		IsDefault:   &wantFalse,
	})
	if err != nil || !reflect.DeepEqual(df, []string{"vlm"}) {
		t.Fatalf("expected only vlm kept default, got df=%v err=%v", df, err)
	}

	// 不在 model_types 中的 default_type 必须拒绝
	dtRerank := "rerank"
	if _, _, err := resolveUpdateTypes([]string{"chat", "vlm"}, []string{"chat"}, UpdateInput{DefaultType: &dtRerank}); err == nil {
		t.Fatal("expected invalid default_type rejected")
	}

	// 显式清空 default_for
	empty := []string{}
	_, df, err = resolveUpdateTypes([]string{"chat", "vlm"}, []string{"chat", "vlm"}, UpdateInput{DefaultFor: &empty})
	if err != nil || len(df) != 0 {
		t.Fatalf("expected cleared default_for, got df=%v err=%v", df, err)
	}
}

// TestValidateBaseURLAndPresets 验证 Validate Base URL And Presets。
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
	hasVLM := false
	for _, p := range presets {
		if p.ID == "ollama" && p.DefaultVLM != "" {
			hasVLM = true
		}
	}
	if !hasVLM {
		t.Fatal("expected ollama preset to provide default_vlm")
	}
}

// TestParseEndpointExtra 验证 Parse Endpoint Extra。
func TestParseEndpointExtra(t *testing.T) {
	effort, maxTok, err := parseEndpointExtra(nil)
	if err != nil || effort != "" || maxTok != 0 {
		t.Fatalf("empty got effort=%q maxTok=%d err=%v", effort, maxTok, err)
	}

	effort, maxTok, err = parseEndpointExtra(json.RawMessage(`{"reasoning_effort":"medium","max_tokens":16384,"custom":"kept"}`))
	if err != nil || effort != "medium" || maxTok != 16384 {
		t.Fatalf("valid got effort=%q maxTok=%d err=%v", effort, maxTok, err)
	}

	effort, maxTok, err = parseEndpointExtra(json.RawMessage(`{"reasoning_effort":null,"max_tokens":null}`))
	if err != nil || effort != "" || maxTok != 0 {
		t.Fatalf("nulls got effort=%q maxTok=%d err=%v", effort, maxTok, err)
	}

	for _, bad := range []string{
		`[]`,
		`{"max_tokens":0}`,
		`{"max_tokens":-5}`,
		`{"max_tokens":12.5}`,
		`{"max_tokens":"4096"}`,
		`{"reasoning_effort":123}`,
		`{"reasoning_effort":"low high"}`,
	} {
		if _, _, err := parseEndpointExtra(json.RawMessage(bad)); err == nil {
			t.Fatalf("expected invalid extra_config rejected: %s", bad)
		}
	}
}

// TestReindexAllUnavailable 验证未注入重建回调时返回 503。
func TestReindexAllUnavailable(t *testing.T) {
	h := NewHandler(nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/models/reindex", nil)
	rec := httptest.NewRecorder()
	h.ReindexAll(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
}
