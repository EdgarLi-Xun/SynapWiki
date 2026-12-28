// 本文件属于 importer 包，定义通用文档解析接口与 Markdown、HTML、DOCX、PDF、字幕及 ZIP 格式解析器。
package importer

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// 文档解析与 ZIP 解包的大小和数量限制常量。
const (
	// maxZipFiles 普通 ZIP 导入包允许包含的最大文件条目数。
	maxZipFiles = 200
	// maxOfficeZipFiles OOXML（XLSX/PPTX）导入允许的最大条目数，与附件探测上限对齐。
	maxOfficeZipFiles = 2048
	// maxZipTotalBytes 单个 ZIP 导入包允许解压读取的最大总字节数（32 MiB）。
	maxZipTotalBytes = 32 << 20
	// maxSingleBytes 单个导入文件允许读取的最大字节数（50 MiB，与默认附件上限对齐）。
	maxSingleBytes = 50 << 20
)

// ParsedDoc 是各导入格式统一产出的文档结构。
type ParsedDoc struct {
	// Title 解析出的文档标题（通常来自一级标题、<title> 或文件名）。
	Title string
	// ContentMd 转换或提取后的 Markdown 正文内容。
	ContentMd string
}

// Parser 抽象文档解析器，后续可外挂轻量 Python Sidecar（MinerU / Docling / MarkItDown）。
type Parser interface {
	// Parse 按文件名与原始字节内容解析出一个或多个 Markdown 文档。
	Parse(filename string, data []byte) ([]ParsedDoc, error)
}

// 预编译的 HTML 清洗转换与 PDF 文本流提取正则。
var (
	// reScriptStyle 匹配 script、style、noscript 标签及其内部内容。
	reScriptStyle = regexp.MustCompile(`(?is)<(script|style|noscript)[^>]*>.*?</(script|style|noscript)>`)
	// rePreCode 匹配 <pre><code> 代码块并可选捕获 language-/lang- 语言类名与正文。
	rePreCode = regexp.MustCompile(`(?is)<pre[^>]*>\s*<code(?:[^>]*class=["'][^"']*?(?:language-|lang-)([a-z0-9_+-]+)[^"']*["'][^>]*)?>(.*?)</code>\s*</pre>`)
	// reHeading 匹配 HTML 标题标签 h1-h6 并捕获级别与标题内容。
	reHeading = regexp.MustCompile(`(?is)<h([1-6])[^>]*>(.*?)</h[1-6]>`)
	// reTitleTag 匹配 HTML <title> 标签正文。
	reTitleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	// reBlockBreak 匹配常见块级或换行 HTML 标签起止符，用于转换为换行。
	reBlockBreak = regexp.MustCompile(`(?is)</?(?:p|div|li|tr|br|section|article|header|footer|blockquote)[^>]*>`)
	// reTags 匹配任意剩余 HTML 标签。
	reTags = regexp.MustCompile(`(?s)<[^>]+>`)
	// reMultiBlank 匹配连续 3 个及以上的换行符。
	reMultiBlank = regexp.MustCompile(`\n{3,}`)
	// rePDFText 匹配 PDF 内容流中的 (...) Tj 文本绘制指令。
	rePDFText = regexp.MustCompile(`\(([^()\\]*(?:\\.[^()\\]*)*)\)\s*Tj`)
	// rePDFStream 匹配 PDF stream 与 endstream 之间的数据流片段。
	rePDFStream = regexp.MustCompile(`(?s)stream\r?\n(.*?)\r?\nendstream`)
)

// ParseFile 按扩展名解析上传文件为一组 Markdown 文档。
func ParseFile(filename string, data []byte) ([]ParsedDoc, error) {
	// 拒绝超过单文件字节上限的输入。
	if len(data) > maxSingleBytes {
		return nil, fmt.Errorf("file too large")
	}
	// 提取并小写化文件扩展名以统一分发。
	ext := strings.ToLower(filepath.Ext(filename))
	// 去掉路径与扩展名后的文件名作为默认回退标题。
	baseTitle := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	// 文件名为空时使用默认中文标题。
	if baseTitle == "" {
		baseTitle = "导入文档"
	}
	// 根据文件扩展名选择对应的解析逻辑。
	switch ext {
	case ".md", ".markdown", ".txt":
		// 纯文本与 Markdown 原样保留正文，仅尝试从首个一级标题提取标题。
		content := string(data)
		return []ParsedDoc{{Title: extractTitleFromMD(content, baseTitle), ContentMd: content}}, nil
	case ".html", ".htm":
		// 将 HTML 转换为 Markdown 并提取 <title> 作为标题。
		title, md := HTMLToMarkdown(string(data), baseTitle)
		return []ParsedDoc{{Title: title, ContentMd: md}}, nil
	case ".docx":
		// 解包 OOXML DOCX 提取段落与标题级次。
		md, err := ParseDOCX(data)
		if err != nil {
			return nil, err
		}
		return []ParsedDoc{{Title: baseTitle, ContentMd: md}}, nil
	case ".pdf":
		// 提取 PDF 内嵌纯文本流内容。
		md, err := ParsePDFText(data)
		if err != nil {
			return nil, err
		}
		return []ParsedDoc{{Title: baseTitle, ContentMd: md}}, nil
	case ".xlsx":
		md, err := ParseXLSXText(data)
		if err != nil {
			return nil, err
		}
		return []ParsedDoc{{Title: baseTitle, ContentMd: md}}, nil
	case ".pptx":
		md, err := ParsePPTXText(data)
		if err != nil {
			return nil, err
		}
		return []ParsedDoc{{Title: baseTitle, ContentMd: md}}, nil
	case ".srt", ".vtt":
		// 将 SRT/VTT 字幕文件转换为 Markdown 文本。
		md, err := ParseSubtitleToMarkdown(string(data))
		if err != nil {
			return nil, err
		}
		return []ParsedDoc{{Title: baseTitle, ContentMd: md}}, nil
	case ".zip":
		// 批量解包并递归解析 ZIP 内受支持的文档文件。
		return ParseZIP(data)
	default:
		// 未支持的格式返回明确错误。
		return nil, fmt.Errorf("unsupported import format: %s", ext)
	}
}

// extractTitleFromMD 从 Markdown 文本中提取首个 "# " 一级标题，未找到时返回回退标题。
func extractTitleFromMD(md, fallback string) string {
	// 按换行符逐行扫描。
	for _, line := range strings.Split(md, "\n") {
		// 去除当前行首尾空白。
		trimmed := strings.TrimSpace(line)
		// 识别标准一级标题前缀 "# "。
		if strings.HasPrefix(trimmed, "# ") {
			// 提取标题文本并确认非空后立即返回。
			if t := strings.TrimSpace(strings.TrimPrefix(trimmed, "# ")); t != "" {
				return t
			}
		}
	}
	// 全文无有效一级标题时使用回退标题。
	return fallback
}

// HTMLToMarkdown 将 HTML 正文转换为保留代码块语言标注的干净 Markdown。
func HTMLToMarkdown(raw, fallbackTitle string) (string, string) {
	// 默认采用调用方传入的回退标题。
	title := fallbackTitle
	// 优先从 <title> 标签提取并清洗 HTML 实体与内联标签。
	if m := reTitleTag.FindStringSubmatch(raw); len(m) == 2 {
		if t := strings.TrimSpace(html.UnescapeString(reTags.ReplaceAllString(m[1], ""))); t != "" {
			title = t
		}
	}
	// 移除脚本、样式与 noscript 节点避免污染正文。
	cleaned := reScriptStyle.ReplaceAllString(raw, "")

	// 暂存提取出的 fenced 代码块，使用占位符保护其免受后续去标签逻辑破坏。
	codeBlocks := []string{}
	// 先将 <pre><code> 代码块提取并替换为唯一占位符。
	cleaned = rePreCode.ReplaceAllStringFunc(cleaned, func(match string) string {
		// 再次匹配获取语言名与代码正文捕获组。
		m := rePreCode.FindStringSubmatch(match)
		// 提取并清理代码语言标识。
		lang := strings.TrimSpace(m[1])
		// 去掉代码内部标签并反转义 HTML 实体。
		code := html.UnescapeString(reTags.ReplaceAllString(m[2], ""))
		// 构造当前代码块对应的唯一占位符。
		token := fmt.Sprintf("@@SW_CODE_%d@@", len(codeBlocks))
		// 组装 Markdown 围栏代码块并存入切片。
		codeBlocks = append(codeBlocks, "```"+lang+"\n"+strings.TrimRight(code, "\n")+"\n```")
		// 在原文位置前后保留空行放置占位符。
		return "\n\n" + token + "\n\n"
	})

	// 将 <h1>-<h6> 标题标签转换为对应数量的 # Markdown 标题。
	cleaned = reHeading.ReplaceAllStringFunc(cleaned, func(match string) string {
		// 提取标题级别数字与内部文本。
		m := reHeading.FindStringSubmatch(match)
		// 将字符 '1'-'6' 转换为整数级别。
		level := int(m[1][0] - '0')
		// 去除内部标签并反转义 HTML 实体。
		text := strings.TrimSpace(html.UnescapeString(reTags.ReplaceAllString(m[2], "")))
		// 生成对应级别的 Markdown 标题行并前后留空行。
		return "\n\n" + strings.Repeat("#", level) + " " + text + "\n\n"
	})

	// 将块级起止标签统一替换为换行。
	cleaned = reBlockBreak.ReplaceAllString(cleaned, "\n")
	// 删除其余所有 HTML 标签。
	cleaned = reTags.ReplaceAllString(cleaned, "")
	// 反转义正文中的 HTML 实体字符。
	cleaned = html.UnescapeString(cleaned)
	// 将 Windows CRLF 统一归一化为 LF。
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	// 折叠连续 3 个及以上换行为双换行（单个空行）。
	cleaned = reMultiBlank.ReplaceAllString(cleaned, "\n\n")
	// 去除正文首尾空白字符。
	cleaned = strings.TrimSpace(cleaned)

	// 按顺序将占位符还原为对应的 Markdown 代码块。
	for i, cb := range codeBlocks {
		cleaned = strings.ReplaceAll(cleaned, fmt.Sprintf("@@SW_CODE_%d@@", i), cb)
	}
	// 返回最终标题与转换后的 Markdown 正文。
	return title, cleaned
}

// ParseDOCX 使用标准库解包 OOXML word/document.xml 并保留标题与段落。
func ParseDOCX(data []byte) (string, error) {
	// 将 DOCX 当作 ZIP 压缩包打开。
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	// 无法作为 ZIP 读取时返回格式错误。
	if err != nil {
		return "", fmt.Errorf("invalid docx archive: %w", err)
	}
	// 存放解压出的主文档 XML 内容。
	var docXML []byte
	// 查找 OOXML 正文文件 word/document.xml。
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			// 打开正文 XML 条目流。
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			// 按单文件大小上限读取 XML 内容。
			docXML, err = io.ReadAll(io.LimitReader(rc, maxSingleBytes))
			// 立即关闭条目读取流。
			_ = rc.Close()
			if err != nil {
				return "", err
			}
			break
		}
	}
	// 未找到正文 XML 或内容为空时返回错误。
	if len(docXML) == 0 {
		return "", fmt.Errorf("docx missing word/document.xml")
	}

	// 使用流式 XML 解码器逐个遍历 OOXML 节点。
	decoder := xml.NewDecoder(bytes.NewReader(docXML))
	// 收集解析出的各段落文本。
	var out []string
	// 标记当前解码游标是否位于段落节点 <w:p> 内。
	var inP bool
	// 累计当前段落的纯文本内容。
	var pText strings.Builder
	// 记录当前段落样式名称（如 Heading1、Title）。
	var pStyle string
	// 循环消费 XML token 直至文档结束。
	for {
		// 读取下一个 XML 令牌。
		tok, err := decoder.Token()
		// 到达文件末尾时结束解析循环。
		if err == io.EOF {
			break
		}
		// XML 语法损坏时返回包装后的错误。
		if err != nil {
			return "", fmt.Errorf("parse docx xml: %w", err)
		}
		// 根据令牌类型维护段落状态机。
		switch t := tok.(type) {
		case xml.StartElement:
			// 仅关心段落节点 p 与段落样式节点 pStyle。
			switch t.Name.Local {
			case "p":
				// 进入新段落，重置文本缓冲与样式。
				inP = true
				pText.Reset()
				pStyle = ""
			case "pStyle":
				// 读取 val 属性作为当前段落的样式名。
				for _, a := range t.Attr {
					if a.Name.Local == "val" {
						pStyle = a.Value
					}
				}
			}
		case xml.CharData:
			// 仅在段落内部累计字符文本。
			if inP {
				pText.Write(t)
			}
		case xml.EndElement:
			// 离开段落节点时去除空白并按样式附加为 Markdown 行。
			if t.Name.Local == "p" && inP {
				line := strings.TrimSpace(pText.String())
				// 跳过空段落。
				if line != "" {
					out = append(out, applyDOCXHeading(pStyle, line))
				}
				inP = false
			}
		}
	}
	// 用空行拼接所有段落作为最终 Markdown。
	return strings.Join(out, "\n\n"), nil
}

// applyDOCXHeading 根据 DOCX 段落样式名（Heading1~Heading6、Title）添加对应 Markdown 标题前缀。
func applyDOCXHeading(style, line string) string {
	// 统一转为小写以兼容大小写差异。
	lower := strings.ToLower(style)
	// 识别 heading1~heading6 样式。
	if strings.HasPrefix(lower, "heading") {
		// 取样式末尾字符作为标题层级数字。
		last := lower[len(lower)-1]
		if last >= '1' && last <= '6' {
			return strings.Repeat("#", int(last-'0')) + " " + line
		}
	}
	// 将 title 样式映射为一级标题。
	if lower == "title" {
		return "# " + line
	}
	// 普通段落原样返回。
	return line
}

// ParsePDFText 提供轻量纯文本 PDF 提取；复杂排版/扫描件建议 v0.5 外挂 Python Sidecar。
func ParsePDFText(data []byte) (string, error) {
	// 校验 PDF 文件魔数头。
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return "", fmt.Errorf("invalid pdf header")
	}
	// 收集提取出的有效文本片段。
	var parts []string
	// 逐个扫描 PDF 中的 stream...endstream 数据块。
	for _, match := range rePDFStream.FindAllSubmatch(data, -1) {
		// 取出原始流字节。
		rawStream := match[1]
		// 默认直接按未压缩流解析。
		content := rawStream
		// 尝试使用 zlib 解压 FlateDecode 流；失败时保持原始字节。
		if zr, err := zlib.NewReader(bytes.NewReader(rawStream)); err == nil {
			// 按单文件大小上限读取解压结果。
			if decoded, readErr := io.ReadAll(io.LimitReader(zr, maxSingleBytes)); readErr == nil {
				content = decoded
			}
			// 立即关闭 zlib 读取器。
			_ = zr.Close()
		}
		// 从流内容中匹配 (...) Tj 文本绘制指令。
		for _, tm := range rePDFText.FindAllSubmatch(content, -1) {
			// 反转义 PDF 字符串字面量中的转义序列。
			txt := unescapePDFString(string(tm[1]))
			// 仅保留合法 UTF-8 且非纯空白的文本片段。
			if utf8.ValidString(txt) && strings.TrimSpace(txt) != "" {
				parts = append(parts, txt)
			}
		}
	}
	// 未提取到任何纯文本时提示可能为扫描件或复杂编码。
	if len(parts) == 0 {
		return "", fmt.Errorf("未能从 PDF 提取纯文本（可能为扫描件或复杂编码，请转换为 Markdown 或等待 OCR Sidecar 支持）")
	}
	// 使用换行符拼接所有提取出的文本片段。
	return strings.Join(parts, "\n"), nil
}

// unescapePDFString 还原 PDF 字符串字面量中的常见转义字符。
func unescapePDFString(s string) string {
	// 替换转义括号、反斜杠、换行符与回车符。
	r := strings.NewReplacer(`\(`, "(", `\)`, ")", `\\`, `\`, `\n`, "\n", `\r`, "")
	// 执行字符替换并返回结果。
	return r.Replace(s)
}

// ParseZIP 批量解包 .md / .markdown / .txt / .html，严格防范 zip slip 与解压炸弹。
func ParseZIP(data []byte) ([]ParsedDoc, error) {
	// 基于内存字节创建 ZIP 读取器。
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	// 压缩包格式无效时返回包装错误。
	if err != nil {
		return nil, fmt.Errorf("invalid zip archive: %w", err)
	}
	// 条目总数超过上限时拒绝解包。
	if len(zr.File) > maxZipFiles {
		return nil, fmt.Errorf("zip contains too many files")
	}
	// 累计解压总字节数，用于防范解压炸弹。
	var total int64
	// 收集所有成功解析的文档结果。
	out := []ParsedDoc{}
	// 遍历 ZIP 中的全部条目。
	for _, f := range zr.File {
		// 跳过目录条目。
		if f.FileInfo().IsDir() {
			continue
		}
		// 清理并统一路径分隔符为正斜杠。
		clean := filepath.ToSlash(filepath.Clean(f.Name))
		// 拒绝包含上级目录穿越或绝对路径的条目，防范 zip slip 漏洞。
		if strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") || strings.HasPrefix(clean, "/") {
			return nil, fmt.Errorf("unsafe zip entry path")
		}
		// 提取并小写化文件扩展名。
		ext := strings.ToLower(filepath.Ext(clean))
		// 仅处理受支持的文本、Markdown 与 HTML 文件。
		if ext != ".md" && ext != ".markdown" && ext != ".txt" && ext != ".html" && ext != ".htm" {
			continue
		}
		// 打开当前压缩包条目流。
		rc, err := f.Open()
		// 打开失败时跳过该条目继续处理。
		if err != nil {
			continue
		}
		// 多读 1 字节用于检测单文件是否超过 maxSingleBytes 上限。
		content, err := io.ReadAll(io.LimitReader(rc, maxSingleBytes+1))
		// 读取完毕立即关闭流。
		_ = rc.Close()
		// 读取出错或单文件超限时中止解包并返回错误。
		if err != nil || int64(len(content)) > maxSingleBytes {
			return nil, fmt.Errorf("zip entry too large")
		}
		// 累加解压总字节数。
		total += int64(len(content))
		// 总量超过 maxZipTotalBytes（32 MiB）时中止解包以防范炸弹包。
		if total > maxZipTotalBytes {
			return nil, fmt.Errorf("zip extracted size exceeds limit")
		}
		// 复用 ParseFile 解析当前条目。
		docs, err := ParseFile(clean, content)
		// 单个条目解析失败时跳过而不阻断整个 ZIP 导入。
		if err != nil {
			continue
		}
		// 追加解析出的文档到结果集。
		out = append(out, docs...)
	}
	// 压缩包内无任何有效受支持文档时返回错误。
	if len(out) == 0 {
		return nil, fmt.Errorf("zip archive contains no supported markdown/html/txt files")
	}
	// 返回批量解析出的文档列表。
	return out, nil
}

// ParseXLSXText 从 XLSX 共享字符串中提取纯文本，供导入后的 RAG 索引使用。
func ParseXLSXText(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("invalid xlsx archive: %w", err)
	}
	if err := guardOfficeZip(zr); err != nil {
		return "", err
	}
	var texts []string
	var total int64
	for _, f := range zr.File {
		name := strings.ToLower(strings.ReplaceAll(f.Name, "\\", "/"))
		if name != "xl/sharedstrings.xml" && (!strings.HasPrefix(name, "xl/worksheets/") || !strings.HasSuffix(name, ".xml")) {
			continue
		}
		remaining := int64(maxZipTotalBytes) - total
		if remaining <= 0 {
			return "", fmt.Errorf("xlsx extracted size exceeds limit")
		}
		raw, n, err := readZipEntryLimited(f, remaining)
		if err != nil {
			return "", err
		}
		total += n
		if total > maxZipTotalBytes {
			return "", fmt.Errorf("xlsx extracted size exceeds limit")
		}
		texts = append(texts, extractXMLText(raw)...)
	}
	if len(texts) == 0 {
		return "（Excel 原文件已保留，可在附件区预览或下载。）", nil
	}
	return strings.Join(texts, "\n"), nil
}

// ParsePPTXText 从 PPTX 幻灯片 XML 中提取纯文本大纲。
func ParsePPTXText(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("invalid pptx archive: %w", err)
	}
	if err := guardOfficeZip(zr); err != nil {
		return "", err
	}
	var slides []string
	var total int64
	for _, f := range zr.File {
		name := strings.ToLower(strings.ReplaceAll(f.Name, "\\", "/"))
		if !strings.HasPrefix(name, "ppt/slides/slide") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		remaining := int64(maxZipTotalBytes) - total
		if remaining <= 0 {
			return "", fmt.Errorf("pptx extracted size exceeds limit")
		}
		raw, n, err := readZipEntryLimited(f, remaining)
		if err != nil {
			return "", err
		}
		total += n
		if total > maxZipTotalBytes {
			return "", fmt.Errorf("pptx extracted size exceeds limit")
		}
		parts := extractXMLText(raw)
		if len(parts) > 0 {
			slides = append(slides, "## "+filepath.Base(name)+"\n\n"+strings.Join(parts, "\n"))
		}
	}
	if len(slides) == 0 {
		return "（PPT 原文件已保留，可下载查看。）", nil
	}
	return strings.Join(slides, "\n\n"), nil
}

// guardOfficeZip 限制 OOXML 压缩包条目数，防止 zip bomb 耗尽内存。
func guardOfficeZip(zr *zip.Reader) error {
	if len(zr.File) == 0 || len(zr.File) > maxOfficeZipFiles {
		return fmt.Errorf("office archive entry count exceeds limit")
	}
	return nil
}

// readZipEntryLimited 按上限读取单个压缩条目，超限时返回错误。
func readZipEntryLimited(f *zip.File, limit int64) ([]byte, int64, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, 0, err
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, 0, err
	}
	if int64(len(raw)) > limit {
		return nil, 0, fmt.Errorf("office archive entry too large")
	}
	return raw, int64(len(raw)), nil
}

// extractXMLText 提取 XML 文本节点中的可见字符串。
func extractXMLText(raw []byte) []string {
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	var out []string
	for {
		tok, err := decoder.Token()
		if err != nil {
			break
		}
		if cd, ok := tok.(xml.CharData); ok {
			text := strings.TrimSpace(string(cd))
			if text != "" {
				out = append(out, text)
			}
		}
	}
	return out
}
