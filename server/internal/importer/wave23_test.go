// 本文件测试导入器后续波次能力。
package importer

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

// TestConfluenceStorageToMarkdown 验证 Confluence Storage To Markdown。
func TestConfluenceStorageToMarkdown(t *testing.T) {
	raw := `<h1>架构说明</h1><ac:structured-macro ac:name="code"><ac:parameter ac:name="language">go</ac:parameter><ac:plain-text-body><![CDATA[fmt.Println("hi")]]></ac:plain-text-body></ac:structured-macro><p>正文内容</p>`
	title, md := ConfluenceStorageToMarkdown("fallback", raw)
	if !strings.Contains(md, "fmt.Println") || !strings.Contains(md, "```go") {
		t.Fatalf("expected converted go code block, got title=%q md=%q", title, md)
	}
	if strings.Contains(md, "ac:structured-macro") {
		t.Fatalf("expected confluence macro stripped, got %q", md)
	}
}

// TestParseConfluenceZIPWithEntities 验证 Parse Confluence ZIP With Entities。
func TestParseConfluenceZIPWithEntities(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("entities.xml")
	if err != nil {
		t.Fatal(err)
	}
	xmlData := `<hibernate-generic>
		<object class="BodyContent" id="10"><property name="body"><![CDATA[<p>Hello Confluence</p>]]></property></object>
		<object class="Page" id="20"><property name="title">运行手册</property><collection name="bodyContents"><element class="BodyContent"><id>10</id></element></collection></object>
	</hibernate-generic>`
	if _, err := f.Write([]byte(xmlData)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	docs, err := ParseConfluenceExport("space.zip", buf.Bytes())
	if err != nil || len(docs) != 1 {
		t.Fatalf("expected 1 parsed doc, got %d err=%v", len(docs), err)
	}
	if docs[0].Title != "运行手册" || !strings.Contains(docs[0].ContentMd, "Hello Confluence") {
		t.Fatalf("unexpected doc: %+v", docs[0])
	}
}

// TestParseSubtitleToMarkdown 验证 Parse Subtitle To Markdown。
func TestParseSubtitleToMarkdown(t *testing.T) {
	srt := "1\n00:00:01,000 --> 00:00:04,000\n你好世界\n\n2\n00:00:05,000 --> 00:00:08,000\n<b>第二句</b>\n"
	md, err := ParseSubtitleToMarkdown(srt)
	if err != nil {
		t.Fatalf("parse srt: %v", err)
	}
	if !strings.Contains(md, "[00:00:01]") || !strings.Contains(md, "你好世界 第二句") || strings.Contains(md, "<b>") {
		t.Fatalf("unexpected subtitle markdown: %q", md)
	}

	vtt := "WEBVTT\n\n01:02.500 --> 01:05.000\nVTT line\n"
	mdVTT, err := ParseSubtitleToMarkdown(vtt)
	if err != nil || !strings.Contains(mdVTT, "[00:01:02]") || !strings.Contains(mdVTT, "VTT line") {
		t.Fatalf("unexpected vtt markdown: %q err=%v", mdVTT, err)
	}
}
