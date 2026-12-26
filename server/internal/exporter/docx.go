// 本文件基于 Goldmark AST 零外部依赖原生生成标准 OOXML (.docx) 文档。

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
	// Ext 为图片文件扩展名，支持 .png | .jpg | .gif | .webp，为空时回退为 png。
	Ext string // .png | .jpg | .gif | .webp
	// Data 为图片的原始二进制字节内容。
	Data []byte
}

// xmlEsc 对 XML 文本内容中的五个特殊字符进行实体转义，防止破坏 OOXML 结构。
func xmlEsc(s string) string {
	// 构造 XML 特殊字符替换器。
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	// 执行替换并返回转义后的安全字符串。
	return r.Replace(s)
}

// RenderDOCX 遍历 Goldmark AST 原生生成标准 OOXML (.docx)，零外部依赖。
func RenderDOCX(title, markdown string, images map[string]EmbeddedImage) ([]byte, error) {
	// 将 Markdown 源字符串转换为字节切片以便 Goldmark 读取偏移片段。
	src := []byte(markdown)
	// 创建启用表格扩展的 Goldmark 实例。
	md := goldmark.New(goldmark.WithExtensions(extension.Table))
	// 解析 Markdown 生成抽象语法树（AST）根节点。
	doc := md.Parser().Parse(text.NewReader(src))

	// 使用 strings.Builder 累积 word/document.xml 的正文 XML 片段。
	var body strings.Builder
	// 若文档标题非空，则在正文开头写入 Title 样式段落。
	if t := strings.TrimSpace(title); t != "" {
		body.WriteString(docxParagraph(t, "Title", false))
	}

	// 存放需打包到 word/media/ 下的图片资源映射（路径 -> 图片）。
	mediaFiles := map[string]EmbeddedImage{}
	// 初始化文档关系列表，预置 styles.xml 关系 rId1。
	rels := []string{
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`,
	}
	// 图片递增计数器，用于生成唯一的媒体文件名、关系 ID 与图形节点 ID。
	imgCounter := 0

	// addImage 将引用的图片注册进媒体映射与关系列表，返回关系 ID 与是否成功注册。
	addImage := func(dest string) (string, bool) {
		// 查找图片地址对应的资源数据，不存在或字节为空时跳过。
		img, ok := images[dest]
		if !ok || len(img.Data) == 0 {
			return "", false
		}
		// 递增图片序号以确保唯一命名。
		imgCounter++
		// 规范化扩展名为无前导点的小写字符串。
		ext := strings.TrimPrefix(strings.ToLower(img.Ext), ".")
		// 若缺少扩展名则默认使用 png。
		if ext == "" {
			ext = "png"
		}
		// 生成媒体文件名与关系 ID。
		name := fmt.Sprintf("image%d.%s", imgCounter, ext)
		relID := fmt.Sprintf("rIdImg%d", imgCounter)
		// 将图片字节存入待打包媒体映射。
		mediaFiles["word/media/"+name] = img
		// 向 document.xml.rels 列表追加图片关系节点。
		rels = append(rels, fmt.Sprintf(`<Relationship Id="%s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/%s"/>`, relID, name))
		// 返回关系 ID 与成功标志。
		return relID, true
	}

	// 遍历 AST 顶层块节点并按节点类型生成对应的 OOXML 元素。
	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		switch n := node.(type) {
		case *ast.Heading:
			// 读取标题层级并夹逼至 Word 支持的 Heading1~Heading6 范围。
			lvl := n.Level
			if lvl < 1 {
				lvl = 1
			}
			if lvl > 6 {
				lvl = 6
			}
			// 提取标题行内纯文本并输出对应级别的标题段落。
			body.WriteString(docxParagraph(collectInlineText(n, src), fmt.Sprintf("Heading%d", lvl), false))
		case *ast.FencedCodeBlock:
			// 读取围栏代码块内的全部源码行。
			code := readNodeLines(n.Lines(), src)
			// 提取代码块语言标记。
			lang := string(n.Language(src))
			// 若声明了语言标记，则在代码块顶部输出弱化色语言标签行。
			if lang != "" {
				body.WriteString(docxCodeParagraph("["+lang+"]", true))
			}
			// 去除末尾多余换行后逐行输出代码块段落。
			for _, line := range strings.Split(strings.TrimRight(code, "\n"), "\n") {
				body.WriteString(docxCodeParagraph(line, false))
			}
		case *ast.CodeBlock:
			// 读取缩进代码块内的全部源码行。
			code := readNodeLines(n.Lines(), src)
			// 去除末尾多余换行后逐行输出代码块段落。
			for _, line := range strings.Split(strings.TrimRight(code, "\n"), "\n") {
				body.WriteString(docxCodeParagraph(line, false))
			}
		case *extast.Table:
			// 输出带边框与表头底色的 OOXML 表格。
			body.WriteString(docxTable(n, src))
		case *ast.List:
			// 读取有序列表起始编号，非法值回退为 1。
			idx := n.Start
			if idx <= 0 {
				idx = 1
			}
			// 遍历列表项并按有序/无序类型添加前缀输出富文本段落。
			for li := n.FirstChild(); li != nil; li = li.NextSibling() {
				// 无序列表默认使用圆点前缀。
				prefix := "• "
				// 有序列表使用递增编号前缀。
				if n.IsOrdered() {
					prefix = fmt.Sprintf("%d. ", idx)
					idx++
				}
				// 渲染包含加粗/斜体/行内代码/链接样式的列表项段落。
				body.WriteString(docxRichParagraph(li, src, "Normal", false, prefix))
			}
		case *ast.Blockquote:
			// 提取引用块纯文本并输出左侧竖线缩进样式段落。
			body.WriteString(docxQuoteParagraph(collectInlineText(n, src)))
		default:
			// 标记当前默认块节点内是否已输出至少一张内嵌图片。
			var emittedImg bool
			// 深度遍历当前节点子树以查找并内嵌所有图片节点。
			_ = ast.Walk(node, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
				// 仅在进入节点时处理，避免离开阶段重复插入。
				if !entering {
					return ast.WalkContinue, nil
				}
				// 若当前节点为图片节点且资源有效，则注册关系并写入 drawing XML。
				if imgNode, ok := cur.(*ast.Image); ok {
					if relID, added := addImage(string(imgNode.Destination)); added {
						body.WriteString(docxDrawing(relID, imgCounter))
						emittedImg = true
					}
				}
				// 继续遍历后续 AST 节点。
				return ast.WalkContinue, nil
			})
			// 提取当前节点去空白后的纯文本内容。
			txt := strings.TrimSpace(collectInlineText(node, src))
			// 存在非空正文时输出普通富文本段落；若无文本且未输出图片则跳过空块。
			if txt != "" {
				body.WriteString(docxRichParagraph(node, src, "Normal", false, ""))
			} else if !emittedImg {
				continue
			}
		}
	}

	// 追加 A4 纸张尺寸（11906x16838 twips）与四周 1 英寸（1440 twips）页边距的节属性。
	body.WriteString(`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/></w:sectPr>`)

	// 组装完整的主文档 XML（声明 WordprocessingML 与绘图命名空间）。
	documentXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" ` +
		`xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" ` +
		`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
		`xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture">` +
		`<w:body>` + body.String() + `</w:body></w:document>`

	// 组装 document.xml.rels 关系描述 XML。
	relsXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		strings.Join(rels, "") + `</Relationships>`

	// 初始化内存缓冲区与 ZIP 写入器以打包标准 OOXML 目录结构。
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// 汇集 DOCX 必需的核心 XML 文件映射。
	files := map[string][]byte{
		"[Content_Types].xml":          []byte(contentTypesXML),
		"_rels/.rels":                  []byte(rootRelsXML),
		"word/document.xml":            []byte(documentXML),
		"word/styles.xml":              []byte(stylesXML),
		"word/_rels/document.xml.rels": []byte(relsXML),
	}
	// 将核心 XML 文件逐一写入 ZIP 包。
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(content); err != nil {
			return nil, err
		}
	}
	// 将所有已注册的图片二进制文件写入 word/media/ 目录。
	for name, img := range mediaFiles {
		w, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(img.Data); err != nil {
			return nil, err
		}
	}
	// 关闭 ZIP 写入器以刷新压缩包目录结构。
	if err := zw.Close(); err != nil {
		return nil, err
	}
	// 返回生成的 .docx 文件二进制字节。
	return buf.Bytes(), nil
}

// docxParagraph 生成仅含单个文本 run 的简单 OOXML 段落。
func docxParagraph(textVal, style string, bold bool) string {
	// 按 bold 参数决定是否附加加粗标签。
	bTag := ""
	if bold {
		bTag = "<w:b/>"
	}
	// 拼装段落与文本运行节点 XML，并保留前后空白字符。
	return fmt.Sprintf(
		`<w:p><w:pPr><w:pStyle w:val="%s"/></w:pPr><w:r><w:rPr>%s</w:rPr><w:t xml:space="preserve">%s</w:t></w:r></w:p>`,
		style, bTag, xmlEsc(textVal),
	)
}

// runStyle 描述 OOXML 文本运行节点（w:r）的行内样式状态。
type runStyle struct {
	// bold 表示是否加粗。
	bold bool
	// italic 表示是否斜体。
	italic bool
	// code 表示是否为等宽灰底行内代码样式。
	code bool
	// color 为不含 # 前缀的六位十六进制文字颜色，为空时不显式设置。
	color string
}

// docxRun 根据给定文本与行内样式生成单个 OOXML w:r 节点；空文本返回空串。
func docxRun(textVal string, st runStyle) string {
	// 跳过空文本避免产生无意义 XML 节点。
	if textVal == "" {
		return ""
	}
	// 累积运行属性标签（w:rPr）。
	var rPr strings.Builder
	// 写入加粗属性标签。
	if st.bold {
		rPr.WriteString("<w:b/>")
	}
	// 写入斜体属性标签。
	if st.italic {
		rPr.WriteString("<w:i/>")
	}
	// 写入行内代码的 Consolas 字体、浅灰背景与 10pt 字号（20 half-points）。
	if st.code {
		rPr.WriteString(`<w:rFonts w:ascii="Consolas" w:hAnsi="Consolas" w:cs="Consolas"/><w:shd w:val="clear" w:color="auto" w:fill="F3F4F6"/><w:sz w:val="20"/>`)
	}
	// 写入指定文字颜色属性。
	if st.color != "" {
		rPr.WriteString(`<w:color w:val="` + st.color + `"/>`)
	}
	// 返回转义文本后的完整 w:r XML 字符串。
	return fmt.Sprintf(`<w:r><w:rPr>%s</w:rPr><w:t xml:space="preserve">%s</w:t></w:r>`, rPr.String(), xmlEsc(textVal))
}

// docxRichParagraph 递归渲染 AST 节点内的行内格式（粗体、斜体、行内代码、链接）为 OOXML 段落。
func docxRichParagraph(root ast.Node, src []byte, style string, baseBold bool, prefix string) string {
	// 累积段落内全部 w:r 片段。
	var runs strings.Builder
	// 若提供列表项等前缀文本，先输出前缀 run。
	if prefix != "" {
		runs.WriteString(docxRun(prefix, runStyle{bold: baseBold}))
	}
	// 声明递归行内 AST 遍历闭包，继承当前样式上下文。
	var walk func(n ast.Node, st runStyle)
	walk = func(n ast.Node, st runStyle) {
		switch cur := n.(type) {
		case *ast.Text:
			// 输出普通文本段。
			runs.WriteString(docxRun(string(cur.Segment.Value(src)), st))
			// 软换行或硬换行补充单个空格，防止相邻词句粘连。
			if cur.SoftLineBreak() || cur.HardLineBreak() {
				runs.WriteString(docxRun(" ", st))
			}
			return
		case *ast.String:
			// 输出直接字符串节点内容。
			runs.WriteString(docxRun(string(cur.Value), st))
			return
		case *ast.CodeSpan:
			// 复制当前样式并开启行内代码与深灰文字颜色。
			codeSt := st
			codeSt.code = true
			codeSt.color = "111827"
			// 拼接代码片段子节点中的所有文本。
			var buf bytes.Buffer
			for c := cur.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					buf.Write(t.Segment.Value(src))
				}
			}
			// 输出行内代码 run 并结束当前分支。
			runs.WriteString(docxRun(buf.String(), codeSt))
			return
		case *ast.Emphasis:
			// 复制样式：Level >= 2 为粗体，其余为斜体。
			next := st
			if cur.Level >= 2 {
				next.bold = true
			} else {
				next.italic = true
			}
			// 以更新后的样式递归遍历子节点。
			for c := cur.FirstChild(); c != nil; c = c.NextSibling() {
				walk(c, next)
			}
			return
		case *ast.Link:
			// 链接文字使用蓝色突出显示。
			linkSt := st
			linkSt.color = "2563EB"
			// 递归输出链接显示文本。
			for c := cur.FirstChild(); c != nil; c = c.NextSibling() {
				walk(c, linkSt)
			}
			// 提取链接目标地址；若非空且与显示文本不同，则以灰色括号追加目标 URL。
			dest := strings.TrimSpace(string(cur.Destination))
			if dest != "" && !strings.EqualFold(dest, strings.TrimSpace(collectInlineText(cur, src))) {
				runs.WriteString(docxRun(" ("+dest+")", runStyle{color: "6B7280"}))
			}
			return
		case *ast.Image:
			// 图片已由上层块遍历单独通过 docxDrawing 输出，此处跳过避免重复。
			return
		}
		// 对其他容器节点保持当前样式继续递归子节点。
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			walk(c, st)
		}
	}
	// 从根节点开始以基础加粗状态触发递归渲染。
	walk(root, runStyle{bold: baseBold})
	// 将段落样式与全部 run 包装为完整 w:p 节点返回。
	return fmt.Sprintf(`<w:p><w:pPr><w:pStyle w:val="%s"/></w:pPr>%s</w:p>`, style, runs.String())
}

// docxCodeParagraph 生成代码块中的单行灰底等宽段落；muted 为 true 时用于弱化色语言标签行。
func docxCodeParagraph(line string, muted bool) string {
	// 默认使用深灰代码文字颜色。
	color := "1F2937"
	// 语言标签等弱化信息改用中灰文字颜色。
	if muted {
		color = "6B7280"
	}
	// 空行补单个空格，避免 Word 折叠空白代码行高度。
	if line == "" {
		line = " "
	}
	// 返回带浅灰背景、紧凑行距与 Consolas 字体的代码行段落 XML。
	return fmt.Sprintf(
		`<w:p><w:pPr><w:shd w:val="clear" w:color="auto" w:fill="F3F4F6"/><w:spacing w:before="0" w:after="0" w:line="260" w:lineRule="auto"/></w:pPr>`+
			`<w:r><w:rPr><w:rFonts w:ascii="Consolas" w:hAnsi="Consolas" w:cs="Consolas"/><w:color w:val="%s"/><w:sz w:val="18"/></w:rPr>`+
			`<w:t xml:space="preserve">%s</w:t></w:r></w:p>`,
		color, xmlEsc(line),
	)
}

// docxQuoteParagraph 生成带蓝色左边框与左侧缩进的引用块段落。
func docxQuoteParagraph(textVal string) string {
	// 拼装引用样式边框、缩进与深灰正文文本 run。
	return fmt.Sprintf(
		`<w:p><w:pPr><w:pBdr><w:left w:val="single" w:sz="18" w:space="8" w:color="3B82F6"/></w:pBdr><w:ind w:left="360"/></w:pPr>`+
			`<w:r><w:rPr><w:color w:val="4B5563"/></w:rPr><w:t xml:space="preserve">%s</w:t></w:r></w:p>`,
		xmlEsc(textVal),
	)
}

// docxTable 将 Goldmark 表格扩展 AST 节点转换为带边框和表头底色的 OOXML 表格。
func docxTable(tbl *extast.Table, src []byte) string {
	// 累积表格 XML 字符串。
	var b strings.Builder
	// 写入表格起始标签与统一的浅灰内外边框定义。
	b.WriteString(`<w:tbl><w:tblPr><w:tblBorders>` +
		`<w:top w:val="single" w:sz="4" w:color="CBD5E1"/><w:bottom w:val="single" w:sz="4" w:color="CBD5E1"/>` +
		`<w:left w:val="single" w:sz="4" w:color="CBD5E1"/><w:right w:val="single" w:sz="4" w:color="CBD5E1"/>` +
		`<w:insideH w:val="single" w:sz="4" w:color="CBD5E1"/><w:insideV w:val="single" w:sz="4" w:color="CBD5E1"/>` +
		`</w:tblBorders></w:tblPr>`)
	// 逐行遍历表头与表体行节点。
	for row := tbl.FirstChild(); row != nil; row = row.NextSibling() {
		// 判断当前行是否为表头行。
		_, isHead := row.(*extast.TableHeader)
		// 写入表格行起始标签。
		b.WriteString(`<w:tr>`)
		// 逐个遍历行内单元格并输出文本段落。
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			// 表头单元格填充浅灰背景色，普通数据单元格保持透明。
			shd := ""
			if isHead {
				shd = `<w:tcPr><w:shd w:val="clear" w:color="auto" w:fill="F1F5F9"/></w:tcPr>`
			}
			// 输出单元格 XML，表头文字默认加粗。
			b.WriteString(`<w:tc>` + shd + docxParagraph(collectInlineText(cell, src), "Normal", isHead) + `</w:tc>`)
		}
		// 闭合当前表格行标签。
		b.WriteString(`</w:tr>`)
	}
	// 闭合表格根标签并返回结果字符串。
	b.WriteString(`</w:tbl>`)
	return b.String()
}

// docxDrawing 生成引用指定关系 ID 的内嵌图片 OOXML 绘图段落。
func docxDrawing(relID string, idx int) string {
	// cx、cy 为默认图片显示宽高（单位 EMU，约 4.8in x 2.9in）。
	const cx, cy = 4572000, 2743200 // ~4.8in x 2.9in
	// 拼装包含 wp:inline、pic:pic 与 r:embed 绑定的绘图 XML 段落。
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

// readNodeLines 读取代码块等 AST 节点记录的所有文本片段（lines 提供 Len 与 At 接口）并拼接为字符串。
func readNodeLines(lines interface {
	Len() int
	At(i int) text.Segment
}, src []byte) string {
	// 初始化字节缓冲区拼接各行原文。
	var buf bytes.Buffer
	// 按行索引依次读取片段并写入缓冲区。
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		buf.Write(seg.Value(src))
	}
	// 返回拼接后的完整代码文本。
	return buf.String()
}

// collectInlineText 深度遍历 AST 节点并收集其中的纯文本内容（保留换行对应的空格分隔）。
func collectInlineText(n ast.Node, src []byte) string {
	// 初始化字节缓冲区存储累积的纯文本。
	var buf bytes.Buffer
	// 遍历节点子树，仅在进入节点阶段提取文本。
	_ = ast.Walk(n, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
		// 跳过离开节点阶段避免重复读取。
		if !entering {
			return ast.WalkContinue, nil
		}
		// 提取 ast.Text 或 ast.String 的字节内容，并在软/硬换行处补充空格。
		if t, ok := cur.(*ast.Text); ok {
			buf.Write(t.Segment.Value(src))
			if t.SoftLineBreak() || t.HardLineBreak() {
				buf.WriteByte(' ')
			}
		} else if s, ok := cur.(*ast.String); ok {
			buf.Write(s.Value)
		}
		// 继续遍历后续节点。
		return ast.WalkContinue, nil
	})
	// 返回收集到的纯文本字符串。
	return buf.String()
}

// contentTypesXML 定义 DOCX 包内各文件扩展名与 XML 部件的 MIME 类型清单（[Content_Types].xml）。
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

// rootRelsXML 定义 DOCX 根级包关系，将 rId1 指向主文档 word/document.xml（_rels/.rels）。
const rootRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`

// stylesXML 定义 DOCX 段落基础样式集（Normal、Title 及 Heading1~Heading6）。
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
