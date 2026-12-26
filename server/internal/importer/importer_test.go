// 本文件测试文档导入解析。
package importer

import (
	"archive/zip"
	"bytes"
	"context"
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
