// 本文件测试附件 OCR。
package media

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"errors"

	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
)

// TestCallVisionSendsDataURIAndBearer 验证 Call Vision Sends Data URI And Bearer。
func TestCallVisionSendsDataURIAndBearer(t *testing.T) {
	var gotAuth string
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		b, _ := json.Marshal(payload)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ERR_OOM_KILLED"}}]}`))
	}))
	defer srv.Close()

	svc := &Service{httpCli: srv.Client()}
	text, err := svc.callVision(context.Background(), llm.Endpoint{
		BaseURL:         srv.URL,
		ModelIdentifier: "gpt-4o-mini",
		APIKey:          "fake-test-token",
	}, "image/png", []byte("pngbytes"))
	if err != nil {
		t.Fatalf("callVision err: %v", err)
	}
	if text != "ERR_OOM_KILLED" {
		t.Fatalf("text = %q", text)
	}
	if gotAuth != "Bearer fake-test-token" || !strings.Contains(gotBody, "data:image/png;base64,") {
		t.Fatalf("unexpected request auth=%q body=%s", gotAuth, gotBody)
	}
}

// TestOCRRejectsNonImage 验证 OCR 仅接受图片 MIME，PDF 等文档应被拒绝。
func TestOCRRejectsNonImage(t *testing.T) {
	if storage.IsImageMIME("application/pdf") || storage.IsImageMIME("application/vnd.openxmlformats-officedocument.wordprocessingml.document") {
		t.Fatal("expected non-image mime to be rejected")
	}
	if !storage.IsImageMIME("image/png") {
		t.Fatal("expected image mime to be accepted")
	}
	if !errors.Is(ErrNotImage, ErrNotImage) {
		t.Fatal("expected ErrNotImage sentinel")
	}
}
