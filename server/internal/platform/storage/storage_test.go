// 本文件测试本地附件存储的类型探测、大小限制与路径安全。
package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var minimalPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89,
}

// TestSaveAndOpenImage 验证图片仍可按魔数保存与打开。
func TestSaveAndOpenImage(t *testing.T) {
	store, err := NewLocalDisk(t.TempDir())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	key, size, detected, err := store.Save(context.Background(), bytes.NewReader(minimalPNG), "shot.png", "image/png")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if size != int64(len(minimalPNG)) || !strings.HasSuffix(key, ".png") || detected != "image/png" {
		t.Fatalf("key=%s size=%d detected=%s", key, size, detected)
	}
	file, _, err := store.Open(key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = file.Close()
	seekFile, _, err := store.OpenSeekable(key)
	if err != nil {
		t.Fatalf("seek open: %v", err)
	}
	if _, err := seekFile.Stat(); err != nil {
		t.Fatalf("stat: %v", err)
	}
	_ = seekFile.Close()
	if err := store.Delete(key); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, _, err := store.Open(key); err == nil {
		t.Fatal("expected deleted file to be missing")
	}
}

// TestSavePDFDOCXAndText 验证 PDF、OOXML 与 UTF-8 文本可按真实类型入库。
func TestSavePDFDOCXAndText(t *testing.T) {
	store, err := NewLocalDisk(t.TempDir())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	pdf := []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	key, _, detected, err := store.Save(context.Background(), bytes.NewReader(pdf), "手册.pdf", "application/octet-stream")
	if err != nil {
		t.Fatalf("pdf save: %v", err)
	}
	if !strings.HasSuffix(key, ".pdf") || detected != "application/pdf" {
		t.Fatalf("pdf key=%s detected=%s", key, detected)
	}

	docx := mustOOXML(t, "word/document.xml", "<w:document/>")
	key, _, detected, err = store.Save(context.Background(), bytes.NewReader(docx), "spec.docx", "application/zip")
	if err != nil {
		t.Fatalf("docx save: %v", err)
	}
	if !strings.HasSuffix(key, ".docx") || !strings.Contains(detected, "wordprocessingml") {
		t.Fatalf("docx key=%s detected=%s", key, detected)
	}

	xlsx := mustOOXML(t, "xl/workbook.xml", "<workbook/>")
	key, _, detected, err = store.Save(context.Background(), bytes.NewReader(xlsx), "sheet.xlsx", "")
	if err != nil {
		t.Fatalf("xlsx save: %v", err)
	}
	if !strings.HasSuffix(key, ".xlsx") || !strings.Contains(detected, "spreadsheetml") {
		t.Fatalf("xlsx key=%s detected=%s", key, detected)
	}

	pptx := mustOOXML(t, "ppt/presentation.xml", "<p:presentation/>")
	key, _, detected, err = store.Save(context.Background(), bytes.NewReader(pptx), "deck.pptx", "")
	if err != nil {
		t.Fatalf("pptx save: %v", err)
	}
	if !strings.HasSuffix(key, ".pptx") || !strings.Contains(detected, "presentationml") {
		t.Fatalf("pptx key=%s detected=%s", key, detected)
	}

	key, _, detected, err = store.Save(context.Background(), bytes.NewReader([]byte("你好 SynapWiki\n")), "note.txt", "text/html")
	if err != nil {
		t.Fatalf("txt save: %v", err)
	}
	if !strings.HasSuffix(key, ".txt") || detected != "text/plain; charset=utf-8" {
		t.Fatalf("txt key=%s detected=%s", key, detected)
	}
}

// TestRejectPathTraversalAndUnknownType 验证路径穿越、伪造类型与危险附件被拒绝。
func TestRejectPathTraversalAndUnknownType(t *testing.T) {
	store, err := NewLocalDisk(t.TempDir())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, _, err := store.Open("../secret.txt"); err == nil {
		t.Fatal("expected traversal to fail")
	}
	if _, _, _, err := store.Save(context.Background(), bytes.NewReader([]byte("<html><script>alert(1)</script></html>")), "fake.png", "image/png"); err == nil {
		t.Fatal("expected spoofed png to fail")
	}
	if _, _, _, err := store.Save(context.Background(), bytes.NewReader([]byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>")), "icon.svg", "image/svg+xml"); err == nil {
		t.Fatal("expected svg to fail")
	}
	if _, _, _, err := store.Save(context.Background(), bytes.NewReader([]byte("<html>xss</html>")), "page.html", "text/html"); err == nil {
		t.Fatal("expected html to fail")
	}
	plainZip := mustOOXML(t, "readme.txt", "hello")
	if _, _, _, err := store.Save(context.Background(), bytes.NewReader(plainZip), "bundle.zip", "application/zip"); err == nil {
		t.Fatal("expected plain zip to fail")
	}
	if _, _, _, err := store.Save(context.Background(), bytes.NewReader([]byte{0x00, 0x01, 0x02}), "note.txt", "text/plain"); err == nil {
		t.Fatal("expected binary txt to fail")
	}
}

// TestRejectOversizeAndSpoofedPDF 验证超大文件与伪造 PDF 扩展名被拦截。
func TestRejectOversizeAndSpoofedPDF(t *testing.T) {
	store, err := NewLocalDisk(t.TempDir())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	store.maxBytes = 16
	if _, _, _, err := store.Save(context.Background(), bytes.NewReader(bytes.Repeat([]byte("a"), 32)), "big.txt", "text/plain"); err == nil {
		t.Fatal("expected oversize to fail")
	}
	store.maxBytes = MaxUploadBytes()
	if _, _, _, err := store.Save(context.Background(), bytes.NewReader([]byte("not a pdf")), "fake.pdf", "application/pdf"); err == nil {
		t.Fatal("expected spoofed pdf to fail")
	}
}

// TestLegacyOfficeRequiresMatchingExtension 验证 OLE2 文件必须搭配旧版 Office 扩展名。
func TestLegacyOfficeRequiresMatchingExtension(t *testing.T) {
	store, err := NewLocalDisk(t.TempDir())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	ole := append(append([]byte{}, oleMagic...), bytes.Repeat([]byte{0x00}, 32)...)
	if _, _, _, err := store.Save(context.Background(), bytes.NewReader(ole), "legacy.bin", ""); err == nil {
		t.Fatal("expected ole without office extension to fail")
	}
	key, _, detected, err := store.Save(context.Background(), bytes.NewReader(ole), "legacy.doc", "")
	if err != nil {
		t.Fatalf("doc save: %v", err)
	}
	if !strings.HasSuffix(key, ".doc") || detected != "application/msword" {
		t.Fatalf("doc key=%s detected=%s", key, detected)
	}
}

// mustOOXML 构造仅含指定条目的最小 ZIP，供 OOXML/普通 ZIP 用例复用。
func mustOOXML(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatalf("zip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// TestDetectDoesNotTrustClientMIME 验证即使客户端声明为图片，HTML 内容仍会被拒绝。
func TestDetectDoesNotTrustClientMIME(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.bin")
	if err := os.WriteFile(path, []byte("<html>nope</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := detectSavedFile(path, "photo.jpg"); err == nil {
		t.Fatal("expected html disguised as jpg to fail")
	}
}
