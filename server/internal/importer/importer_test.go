// 本文件测试文档导入解析。
package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
)

// TestSSRFBlocksNonPublicTargets 验证 SSRF Blocks Non Public Targets。
func TestSSRFBlocksNonPublicTargets(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1:8080/secret",
		"http://10.0.0.1/admin",
		"http://169.254.169.254/latest/meta-data",
		"http://192.168.1.1/",
		"http://[::1]/",
		"file:///etc/passwd",
		"http://localhost:5432/",
	} {
		if _, err := ValidatePublicURL(context.Background(), raw); err == nil {
			t.Fatalf("expected SSRF block for %s", raw)
		}
	}
	if !IsPublicIP(net.ParseIP("93.184.216.34")) {
		t.Fatal("expected public ip allowed")
	}
}

// TestHTMLToMarkdownPreservesCodeLang 验证 HTML To Markdown Preserves Code Lang。
func TestHTMLToMarkdownPreservesCodeLang(t *testing.T) {
	raw := `<html><head><title>排障手册</title><script>alert(1)</script></head><body><h1>连接池</h1><pre><code class="language-go">fmt.Println("ok")</code></pre></body></html>`
	title, md := HTMLToMarkdown(raw, "fallback")
	if title != "排障手册" {
		t.Fatalf("title = %q", title)
	}
	if strings.Contains(md, "alert(1)") {
		t.Fatalf("script leaked: %q", md)
	}
	if !strings.Contains(md, "```go\nfmt.Println(\"ok\")\n```") {
		t.Fatalf("code fence lost: %q", md)
	}
}

// TestParseDOCXAndRejectZipSlip 验证 Parse DOCX And Reject Zip Slip。
func TestParseDOCXAndRejectZipSlip(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	_, _ = w.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>架构概述</w:t></w:r></w:p><w:p><w:r><w:t>正文内容</w:t></w:r></w:p></w:body></w:document>`))
	_ = zw.Close()

	md, err := ParseDOCX(buf.Bytes())
	if err != nil || !strings.Contains(md, "# 架构概述") || !strings.Contains(md, "正文内容") {
		t.Fatalf("docx parse: %q err=%v", md, err)
	}

	var slip bytes.Buffer
	sw := zip.NewWriter(&slip)
	ew, _ := sw.Create("../../evil.md")
	_, _ = ew.Write([]byte("evil"))
	_ = sw.Close()
	if _, err := ParseZIP(slip.Bytes()); err == nil {
		t.Fatal("expected zip slip rejection")
	}
}

// TestParseXLSXAndPPTXText 验证表格与幻灯片导入可提取文本大纲。
func TestParseXLSXAndPPTXText(t *testing.T) {
	var xbuf bytes.Buffer
	xw := zip.NewWriter(&xbuf)
	sw, _ := xw.Create("xl/sharedStrings.xml")
	_, _ = sw.Write([]byte(`<sst><si><t>销售额</t></si></sst>`))
	_ = xw.Close()
	docs, err := ParseFile("report.xlsx", xbuf.Bytes())
	if err != nil || len(docs) != 1 || !strings.Contains(docs[0].ContentMd, "销售额") {
		t.Fatalf("xlsx parse: %+v err=%v", docs, err)
	}

	var pbuf bytes.Buffer
	pw := zip.NewWriter(&pbuf)
	sl, _ := pw.Create("ppt/slides/slide1.xml")
	_, _ = sl.Write([]byte(`<p:sld><a:t>封面标题</a:t></p:sld>`))
	_ = pw.Close()
	docs, err = ParseFile("deck.pptx", pbuf.Bytes())
	if err != nil || len(docs) != 1 || !strings.Contains(docs[0].ContentMd, "封面标题") {
		t.Fatalf("pptx parse: %+v err=%v", docs, err)
	}
}

// TestOfficeZipBombLimits 验证 XLSX/PPTX 解析会拒绝条目数或解压总体积超限的压缩包。
func TestOfficeZipBombLimits(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < maxOfficeZipFiles+1; i++ {
		w, _ := zw.Create(fmt.Sprintf("xl/worksheets/sheet%d.xml", i))
		_, _ = w.Write([]byte("<xml/>"))
	}
	_ = zw.Close()
	if _, err := ParseXLSXText(buf.Bytes()); err == nil {
		t.Fatal("expected xlsx entry count limit to fail")
	}

	var big bytes.Buffer
	bw := zip.NewWriter(&big)
	sw, _ := bw.Create("xl/sharedStrings.xml")
	chunk := bytes.Repeat([]byte("a"), 1<<20)
	for i := 0; i < (maxZipTotalBytes>>20)+1; i++ {
		_, _ = sw.Write(chunk)
	}
	_ = bw.Close()
	if _, err := ParseXLSXText(big.Bytes()); err == nil {
		t.Fatal("expected xlsx extracted size limit to fail")
	}
}

// TestKeepOriginalExt 验证仅 PDF/Office 新格式会保留原文件。
func TestKeepOriginalExt(t *testing.T) {
	if !keepOriginalExt("a.PDF") || keepOriginalExt("a.md") || keepOriginalExt("a.zip") {
		t.Fatal("unexpected keepOriginalExt result")
	}
}
