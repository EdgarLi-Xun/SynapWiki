// 本文件测试文档导出。
package exporter

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
)

// TestRenderDOCXContainsStructureAndMedia 验证 Render DOCX Contains Structure And Media。
func TestRenderDOCXContainsStructureAndMedia(t *testing.T) {
	md := "# 概述\n\n正文 **加粗**\n\n```go\nfmt.Println(1)\n```\n\n| A | B |\n| - | - |\n| 1 | 2 |\n\n![img](/api/v1/assets/11111111-1111-1111-1111-111111111111)\n"
	imgs := map[string]EmbeddedImage{
		"/api/v1/assets/11111111-1111-1111-1111-111111111111": {Ext: ".png", Data: []byte{0x89, 0x50, 0x4e, 0x47}},
	}
	data, err := RenderDOCX("测试文档", md, imgs)
	if err != nil {
		t.Fatalf("render docx: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open docx zip: %v", err)
	}
	var docXML string
	var hasMedia bool
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, _ := f.Open()
			raw, _ := io.ReadAll(rc)
			_ = rc.Close()
			docXML = string(raw)
		}
		if strings.HasPrefix(f.Name, "word/media/") {
			hasMedia = true
		}
	}
	if !hasMedia || !strings.Contains(docXML, "Heading1") || !strings.Contains(docXML, "fmt.Println(1)") || !strings.Contains(docXML, "<w:tbl>") {
		t.Fatalf("docx missing expected elements: media=%v xml=%s", hasMedia, docXML)
	}
	if !strings.Contains(docXML, "<w:b/>") {
		t.Fatalf("docx missing bold inline run: %s", docXML)
	}
}

// TestRenderDOCXOrderedListAndInlineStyles 验证 Render DOCX Ordered List And Inline Styles。
func TestRenderDOCXOrderedListAndInlineStyles(t *testing.T) {
	md := "1. **第一步** 使用 `go test`\n2. 参考 *斜体* [官网](https://example.com)\n"
	data, err := RenderDOCX("列表测试", md, nil)
	if err != nil {
		t.Fatalf("render docx: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var docXML string
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, _ := f.Open()
			raw, _ := io.ReadAll(rc)
			_ = rc.Close()
			docXML = string(raw)
		}
	}
	for _, want := range []string{"1. ", "2. ", "<w:b/>", "<w:i/>", "Consolas", "go test", "https://example.com"} {
		if !strings.Contains(docXML, want) {
			t.Fatalf("docx xml missing %q: %s", want, docXML)
		}
	}
}

// TestImageAssetsOnlyFiltersNonImages 验证导出 DOCX 时不会把 PDF 等非图片附件当作图片。
func TestImageAssetsOnlyFiltersNonImages(t *testing.T) {
	imgs := map[string]EmbeddedImage{
		"/api/v1/assets/11111111-1111-1111-1111-111111111111": {Ext: ".png", Data: []byte{0x89}},
		"/api/v1/assets/22222222-2222-2222-2222-222222222222": {Ext: ".pdf", Data: []byte("%PDF")},
	}
	got := imageAssetsOnly(imgs)
	if len(got) != 1 {
		t.Fatalf("expected only image assets, got %#v", got)
	}
	if _, ok := got["/api/v1/assets/11111111-1111-1111-1111-111111111111"]; !ok {
		t.Fatal("expected png to be kept")
	}
}

// TestStripFrontmatterAndTypst 验证 Strip Frontmatter And Typst。
func TestStripFrontmatterAndTypst(t *testing.T) {
	raw := "---\ntitle: A\n---\n\n# H1\n\nprice $10"
	if strings.Contains(StripFrontmatterIfNeeded(raw, false), "title: A") {
		t.Fatal("expected frontmatter stripped")
	}
	if !strings.Contains(StripFrontmatterIfNeeded(raw, true), "title: A") {
		t.Fatal("expected frontmatter kept")
	}
	typ := MarkdownToTypst("T", raw)
	if !strings.Contains(typ, "= H1") || !strings.Contains(typ, `\$10`) {
		t.Fatalf("unexpected typst: %s", typ)
	}
}
