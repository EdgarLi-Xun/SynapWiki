// 本文件测试附件 Content-Disposition 生成规则。
package asset

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
)

// TestFormatDispositionInlineAndDownload 验证 PDF 默认内联、强制下载与中文文件名编码。
func TestFormatDispositionInlineAndDownload(t *testing.T) {
	inline := FormatDisposition("手册.pdf", "application/pdf", false)
	if !strings.HasPrefix(inline, "inline;") || !strings.Contains(inline, "filename*=UTF-8''") {
		t.Fatalf("inline disposition = %s", inline)
	}
	forced := FormatDisposition("手册.pdf", "application/pdf", true)
	if !strings.HasPrefix(forced, "attachment;") {
		t.Fatalf("download disposition = %s", forced)
	}
	docx := FormatDisposition("spec.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", false)
	if !strings.HasPrefix(docx, "attachment;") {
		t.Fatalf("docx disposition = %s", docx)
	}
}

// TestFormatDispositionRejectsHeaderInjection 验证文件名中的引号与换行不会进入响应头。
func TestFormatDispositionRejectsHeaderInjection(t *testing.T) {
	got := FormatDisposition("evil\r\nX-Injected: 1\".pdf", "application/pdf", true)
	if strings.Contains(got, "\r") || strings.Contains(got, "\n") || strings.Contains(got, `filename="evil"`) {
		t.Fatalf("unsafe disposition = %q", got)
	}
}

// TestServeStoredFileRangeAndCache 验证附件下载支持 Range，并按调用方写入缓存策略。
func TestServeStoredFileRangeAndCache(t *testing.T) {
	store, err := storage.NewLocalDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("%PDF-1.4\n0123456789abcdef")
	key, _, detected, err := store.Save(context.Background(), bytes.NewReader(payload), "demo.pdf", "")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/file", nil)
	req.Header.Set("Range", "bytes=0-3")
	rec := httptest.NewRecorder()
	if err := ServeStoredFile(rec, req, store, key, "demo.pdf", detected, "public, max-age=300"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "public, max-age=300" {
		t.Fatalf("cache = %q", rec.Header().Get("Cache-Control"))
	}
	if rec.Body.String() != "%PDF" {
		t.Fatalf("range body = %q", rec.Body.String())
	}
}

// TestMaxBytesErrorAndOversize 验证超限错误识别与 413 提示文案包含大小上限。
func TestMaxBytesErrorAndOversize(t *testing.T) {
	if !isMaxBytesError(&http.MaxBytesError{Limit: 10}) {
		t.Fatal("expected MaxBytesError to be detected")
	}
	if isMaxBytesError(nil) {
		t.Fatal("nil should not be treated as max bytes error")
	}
	if !strings.Contains(uploadRejectMessage(), "MB") {
		t.Fatalf("reject message = %s", uploadRejectMessage())
	}
}
