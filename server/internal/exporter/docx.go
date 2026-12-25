package exporter

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// EmbeddedImage 描述需要内嵌进 DOCX word/media/ 的图片资源。
type EmbeddedImage struct {
	Ext  string // .png | .jpg | .gif | .webp
	Data []byte
}

func xmlEsc(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}

// RenderDOCX 遍历 Goldmark AST 原生生成标准 OOXML (.docx)，零外部依赖。
func RenderDOCX(title, markdown string, images map[string]EmbeddedImage) ([]byte, error) {
	src := []byte(markdown)
	md := goldmark.New(goldmark.WithExtensions(extension.Table))
	doc := md.Parser().Parse(text.NewReader(src))

	var body strings.Builder
	if t := strings.TrimSpace(title); t != "" {
		body.WriteString(docxParagraph(t, "Title", false))
	}

	mediaFiles := map[string]EmbeddedImage{}
	rels := []string{
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`,
	}
	imgCounter := 0

	addImage := func(dest string) (string, bool) {
		img, ok := images[dest]
		if !ok || len(img.Data) == 0 {
			return "", false
		}
		imgCounter++
		ext := strings.TrimPrefix(strings.ToLower(img.Ext), ".")
		if ext == "" {
			ext = "png"
		}
		name := fmt.Sprintf("image%d.%s", imgCounter, ext)
		relID := fmt.Sprintf("rIdImg%d", imgCounter)
		mediaFiles["word/media/"+name] = img
		rels = append(rels, fmt.Sprintf(`<Relationship Id="%s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/%s"/>`, relID, name))
		return relID, true
	}

	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		switch n := node.(type) {
		case *ast.Heading:
			lvl := n.Level
			if lvl < 1 {
				lvl = 1
			}
			if lvl > 6 {
				lvl = 6
			}
			body.WriteString(docxParagraph(collectInlineText(n, src), fmt.Sprintf("Heading%d", lvl), false))
		case *ast.FencedCodeBlock:
			code := readNodeLines(n.Lines(), src)
			lang := string(n.Language(src))
			if lang != "" {
				body.WriteString(docxCodeParagraph("["+lang+"]", true))
			}
			for _, line := range strings.Split(strings.TrimRight(code, "\n"), "\n") {
				body.WriteString(docxCodeParagraph(line, false))
			}
		case *ast.CodeBlock:
			code := readNodeLines(n.Lines(), src)
			for _, line := range strings.Split(strings.TrimRight(code, "\n"), "\n") {
				body.WriteString(docxCodeParagraph(line, false))
			}
		case *extast.Table:
			body.WriteString(docxTable(n, src))
		case *ast.List:
			for li := n.FirstChild(); li != nil; li = li.NextSibling() {
				prefix := "• "
				if n.IsOrdered() {
					prefix = "- "
				}
				body.WriteString(docxParagraph(prefix+collectInlineText(li, src), "Normal", false))
			}
		case *ast.Blockquote:
			body.WriteString(docxQuoteParagraph(collectInlineText(n, src)))
		default:
			var emittedImg bool
			_ = ast.Walk(node, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
				if !entering {
					return ast.WalkContinue, nil
				}
				if imgNode, ok := cur.(*ast.Image); ok {
					if relID, added := addImage(string(imgNode.Destination)); added {
						body.WriteString(docxDrawing(relID, imgCounter))
						emittedImg = true
					}
				}
				return ast.WalkContinue, nil
			})
			txt := strings.TrimSpace(collectInlineText(node, src))
			if txt != "" {
				body.WriteString(docxParagraph(txt, "Normal", false))
			} else if !emittedImg {
				continue
			}
		}
	}

	body.WriteString(`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/></w:sectPr>`)

	documentXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" ` +
		`xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" ` +
		`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
		`xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture">` +
		`<w:body>` + body.String() + `</w:body></w:document>`

	relsXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		strings.Join(rels, "") + `</Relationships>`

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string][]byte{
		"[Content_Types].xml":          []byte(contentTypesXML),
		"_rels/.rels":                  []byte(rootRelsXML),
		"word/document.xml":            []byte(documentXML),
		"word/styles.xml":              []byte(stylesXML),
		"word/_rels/document.xml.rels": []byte(relsXML),
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(content); err != nil {
			return nil, err
		}
	}
	for name, img := range mediaFiles {
		w, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(img.Data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func docxParagraph(textVal, style string, bold bool) string {
	bTag := ""
	if bold {
		bTag = "<w:b/>"
	}
	return fmt.Sprintf(
		`<w:p><w:pPr><w:pStyle w:val="%s"/></w:pPr><w:r><w:rPr>%s</w:rPr><w:t xml:space="preserve">%s</w:t></w:r></w:p>`,
		style, bTag, xmlEsc(textVal),
	)
}

func docxCodeParagraph(line string, muted bool) string {
	color := "1F2937"
	if muted {
		color = "6B7280"
	}
	if line == "" {
		line = " "
	}
	return fmt.Sprintf(
		`<w:p><w:pPr><w:shd w:val="clear" w:color="auto" w:fill="F3F4F6"/><w:spacing w:before="0" w:after="0" w:line="260" w:lineRule="auto"/></w:pPr>`+
			`<w:r><w:rPr><w:rFonts w:ascii="Consolas" w:hAnsi="Consolas" w:cs="Consolas"/><w:color w:val="%s"/><w:sz w:val="18"/></w:rPr>`+
			`<w:t xml:space="preserve">%s</w:t></w:r></w:p>`,
		color, xmlEsc(line),
	)
}

func docxQuoteParagraph(textVal string) string {
	return fmt.Sprintf(
		`<w:p><w:pPr><w:pBdr><w:left w:val="single" w:sz="18" w:space="8" w:color="3B82F6"/></w:pBdr><w:ind w:left="360"/></w:pPr>`+
			`<w:r><w:rPr><w:color w:val="4B5563"/></w:rPr><w:t xml:space="preserve">%s</w:t></w:r></w:p>`,
		xmlEsc(textVal),
	)
}

func docxTable(tbl *extast.Table, src []byte) string {
	var b strings.Builder
	b.WriteString(`<w:tbl><w:tblPr><w:tblBorders>` +
		`<w:top w:val="single" w:sz="4" w:color="CBD5E1"/><w:bottom w:val="single" w:sz="4" w:color="CBD5E1"/>` +
		`<w:left w:val="single" w:sz="4" w:color="CBD5E1"/><w:right w:val="single" w:sz="4" w:color="CBD5E1"/>` +
		`<w:insideH w:val="single" w:sz="4" w:color="CBD5E1"/><w:insideV w:val="single" w:sz="4" w:color="CBD5E1"/>` +
		`</w:tblBorders></w:tblPr>`)
	for row := tbl.FirstChild(); row != nil; row = row.NextSibling() {
		_, isHead := row.(*extast.TableHeader)
		b.WriteString(`<w:tr>`)
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			shd := ""
			if isHead {
				shd = `<w:tcPr><w:shd w:val="clear" w:color="auto" w:fill="F1F5F9"/></w:tcPr>`
			}
			b.WriteString(`<w:tc>` + shd + docxParagraph(collectInlineText(cell, src), "Normal", isHead) + `</w:tc>`)
		}
		b.WriteString(`</w:tr>`)
	}
	b.WriteString(`</w:tbl>`)
	return b.String()
}

func docxDrawing(relID string, idx int) string {
	const cx, cy = 4572000, 2743200 // ~4.8in x 2.9in
	return fmt.Sprintf(
		`<w:p><w:r><w:drawing><wp:inline><wp:extent cx="%d" cy="%d"/><wp:docPr id="%d" name="Image %d"/>`+
			`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture">`+
			`<pic:pic><pic:nvPicPr><pic:cNvPr id="%d" name="img%d"/><pic:cNvPicPr/></pic:nvPicPr>`+
			`<pic:blipFill><a:blip r:embed="%s"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill>`+
			`<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="%d" cy="%d"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr>`+
			`</pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`,
		cx, cy, idx, idx, idx, idx, relID, cx, cy,
	)
}

func readNodeLines(lines interface {
	Len() int
	At(i int) text.Segment
}, src []byte) string {
	var buf bytes.Buffer
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		buf.Write(seg.Value(src))
	}
	return buf.String()
}

func collectInlineText(n ast.Node, src []byte) string {
	var buf bytes.Buffer
	_ = ast.Walk(n, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if t, ok := cur.(*ast.Text); ok {
			buf.Write(t.Segment.Value(src))
			if t.SoftLineBreak() || t.HardLineBreak() {
				buf.WriteByte(' ')
			}
		} else if s, ok := cur.(*ast.String); ok {
			buf.Write(s.Value)
		}
		return ast.WalkContinue, nil
	})
	return buf.String()
}

const contentTypesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Default Extension="png" ContentType="image/png"/>
  <Default Extension="jpg" ContentType="image/jpeg"/>
  <Default Extension="jpeg" ContentType="image/jpeg"/>
  <Default Extension="gif" ContentType="image/gif"/>
  <Default Extension="webp" ContentType="image/webp"/>
  <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
  <Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
</Types>`

const rootRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`

const stylesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:style w:type="paragraph" w:styleId="Normal"><w:name w:val="Normal"/><w:rPr><w:sz w:val="22"/></w:rPr></w:style>
  <w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:rPr><w:b/><w:sz w:val="40"/></w:rPr></w:style>
  <w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:rPr><w:b/><w:sz w:val="34"/></w:rPr></w:style>
  <w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="heading 2"/><w:rPr><w:b/><w:sz w:val="28"/></w:rPr></w:style>
  <w:style w:type="paragraph" w:styleId="Heading3"><w:name w:val="heading 3"/><w:rPr><w:b/><w:sz w:val="24"/></w:rPr></w:style>
  <w:style w:type="paragraph" w:styleId="Heading4"><w:name w:val="heading 4"/><w:rPr><w:b/><w:sz w:val="22"/></w:rPr></w:style>
  <w:style w:type="paragraph" w:styleId="Heading5"><w:name w:val="heading 5"/><w:rPr><w:b/><w:sz w:val="20"/></w:rPr></w:style>
  <w:style w:type="paragraph" w:styleId="Heading6"><w:name w:val="heading 6"/><w:rPr><w:b/><w:sz w:val="20"/></w:rPr></w:style>
</w:styles>`
