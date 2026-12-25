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

const (
	maxZipFiles      = 200
	maxZipTotalBytes = 32 << 20
	maxSingleBytes   = 8 << 20
)

// ParsedDoc 是各导入格式统一产出的文档结构。
type ParsedDoc struct {
	Title     string
	ContentMd string
}

// Parser 抽象文档解析器，后续可外挂轻量 Python Sidecar（MinerU / Docling / MarkItDown）。
type Parser interface {
	Parse(filename string, data []byte) ([]ParsedDoc, error)
}

var (
	reScriptStyle = regexp.MustCompile(`(?is)<(script|style|noscript)[^>]*>.*?</(script|style|noscript)>`)
	rePreCode     = regexp.MustCompile(`(?is)<pre[^>]*>\s*<code(?:[^>]*class=["'][^"']*?(?:language-|lang-)([a-z0-9_+-]+)[^"']*["'][^>]*)?>(.*?)</code>\s*</pre>`)
	reHeading     = regexp.MustCompile(`(?is)<h([1-6])[^>]*>(.*?)</h[1-6]>`)
	reTitleTag    = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reBlockBreak  = regexp.MustCompile(`(?is)</?(?:p|div|li|tr|br|section|article|header|footer|blockquote)[^>]*>`)
	reTags        = regexp.MustCompile(`(?s)<[^>]+>`)
	reMultiBlank  = regexp.MustCompile(`\n{3,}`)
	rePDFText     = regexp.MustCompile(`\(([^()\\]*(?:\\.[^()\\]*)*)\)\s*Tj`)
	rePDFStream   = regexp.MustCompile(`(?s)stream\r?\n(.*?)\r?\nendstream`)
)

// ParseFile 按扩展名解析上传文件为一组 Markdown 文档。
func ParseFile(filename string, data []byte) ([]ParsedDoc, error) {
	if len(data) > maxSingleBytes {
		return nil, fmt.Errorf("file too large")
	}
	ext := strings.ToLower(filepath.Ext(filename))
	baseTitle := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	if baseTitle == "" {
		baseTitle = "导入文档"
	}
	switch ext {
	case ".md", ".markdown", ".txt":
		content := string(data)
		return []ParsedDoc{{Title: extractTitleFromMD(content, baseTitle), ContentMd: content}}, nil
	case ".html", ".htm":
		title, md := HTMLToMarkdown(string(data), baseTitle)
		return []ParsedDoc{{Title: title, ContentMd: md}}, nil
	case ".docx":
		md, err := ParseDOCX(data)
		if err != nil {
			return nil, err
		}
		return []ParsedDoc{{Title: baseTitle, ContentMd: md}}, nil
	case ".pdf":
		md, err := ParsePDFText(data)
		if err != nil {
			return nil, err
		}
		return []ParsedDoc{{Title: baseTitle, ContentMd: md}}, nil
	case ".zip":
		return ParseZIP(data)
	default:
		return nil, fmt.Errorf("unsupported import format: %s", ext)
	}
}

func extractTitleFromMD(md, fallback string) string {
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") {
			if t := strings.TrimSpace(strings.TrimPrefix(trimmed, "# ")); t != "" {
				return t
			}
		}
	}
	return fallback
}

// HTMLToMarkdown 将 HTML 正文转换为保留代码块语言标注的干净 Markdown。
func HTMLToMarkdown(raw, fallbackTitle string) (string, string) {
	title := fallbackTitle
	if m := reTitleTag.FindStringSubmatch(raw); len(m) == 2 {
		if t := strings.TrimSpace(html.UnescapeString(reTags.ReplaceAllString(m[1], ""))); t != "" {
			title = t
		}
	}
	cleaned := reScriptStyle.ReplaceAllString(raw, "")

	codeBlocks := []string{}
	cleaned = rePreCode.ReplaceAllStringFunc(cleaned, func(match string) string {
		m := rePreCode.FindStringSubmatch(match)
		lang := strings.TrimSpace(m[1])
		code := html.UnescapeString(reTags.ReplaceAllString(m[2], ""))
		token := fmt.Sprintf("@@SW_CODE_%d@@", len(codeBlocks))
		codeBlocks = append(codeBlocks, "```"+lang+"\n"+strings.TrimRight(code, "\n")+"\n```")
		return "\n\n" + token + "\n\n"
	})

	cleaned = reHeading.ReplaceAllStringFunc(cleaned, func(match string) string {
		m := reHeading.FindStringSubmatch(match)
		level := int(m[1][0] - '0')
		text := strings.TrimSpace(html.UnescapeString(reTags.ReplaceAllString(m[2], "")))
		return "\n\n" + strings.Repeat("#", level) + " " + text + "\n\n"
	})

	cleaned = reBlockBreak.ReplaceAllString(cleaned, "\n")
	cleaned = reTags.ReplaceAllString(cleaned, "")
	cleaned = html.UnescapeString(cleaned)
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = reMultiBlank.ReplaceAllString(cleaned, "\n\n")
	cleaned = strings.TrimSpace(cleaned)

	for i, cb := range codeBlocks {
		cleaned = strings.ReplaceAll(cleaned, fmt.Sprintf("@@SW_CODE_%d@@", i), cb)
	}
	return title, cleaned
}

// ParseDOCX 使用标准库解包 OOXML word/document.xml 并保留标题与段落。
func ParseDOCX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("invalid docx archive: %w", err)
	}
	var docXML []byte
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			docXML, err = io.ReadAll(io.LimitReader(rc, maxSingleBytes))
			_ = rc.Close()
			if err != nil {
				return "", err
			}
			break
		}
	}
	if len(docXML) == 0 {
		return "", fmt.Errorf("docx missing word/document.xml")
	}

	decoder := xml.NewDecoder(bytes.NewReader(docXML))
	var out []string
	var inP bool
	var pText strings.Builder
	var pStyle string
	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("parse docx xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				inP = true
				pText.Reset()
				pStyle = ""
			case "pStyle":
				for _, a := range t.Attr {
					if a.Name.Local == "val" {
						pStyle = a.Value
					}
				}
			}
		case xml.CharData:
			if inP {
				pText.Write(t)
			}
		case xml.EndElement:
			if t.Name.Local == "p" && inP {
				line := strings.TrimSpace(pText.String())
				if line != "" {
					out = append(out, applyDOCXHeading(pStyle, line))
				}
				inP = false
			}
		}
	}
	return strings.Join(out, "\n\n"), nil
}

func applyDOCXHeading(style, line string) string {
	lower := strings.ToLower(style)
	if strings.HasPrefix(lower, "heading") {
		last := lower[len(lower)-1]
		if last >= '1' && last <= '6' {
			return strings.Repeat("#", int(last-'0')) + " " + line
		}
	}
	if lower == "title" {
		return "# " + line
	}
	return line
}

// ParsePDFText 提供轻量纯文本 PDF 提取；复杂排版/扫描件建议 v0.5 外挂 Python Sidecar。
func ParsePDFText(data []byte) (string, error) {
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return "", fmt.Errorf("invalid pdf header")
	}
	var parts []string
	for _, match := range rePDFStream.FindAllSubmatch(data, -1) {
		rawStream := match[1]
		content := rawStream
		if zr, err := zlib.NewReader(bytes.NewReader(rawStream)); err == nil {
			if decoded, readErr := io.ReadAll(io.LimitReader(zr, maxSingleBytes)); readErr == nil {
				content = decoded
			}
			_ = zr.Close()
		}
		for _, tm := range rePDFText.FindAllSubmatch(content, -1) {
			txt := unescapePDFString(string(tm[1]))
			if utf8.ValidString(txt) && strings.TrimSpace(txt) != "" {
				parts = append(parts, txt)
			}
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("未能从 PDF 提取纯文本（可能为扫描件或复杂编码，请转换为 Markdown 或等待 OCR Sidecar 支持）")
	}
	return strings.Join(parts, "\n"), nil
}

func unescapePDFString(s string) string {
	r := strings.NewReplacer(`\(`, "(", `\)`, ")", `\\`, `\`, `\n`, "\n", `\r`, "")
	return r.Replace(s)
}

// ParseZIP 批量解包 .md / .markdown / .txt / .html，严格防范 zip slip 与解压炸弹。
func ParseZIP(data []byte) ([]ParsedDoc, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("invalid zip archive: %w", err)
	}
	if len(zr.File) > maxZipFiles {
		return nil, fmt.Errorf("zip contains too many files")
	}
	var total int64
	out := []ParsedDoc{}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean := filepath.ToSlash(filepath.Clean(f.Name))
		if strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") || strings.HasPrefix(clean, "/") {
			return nil, fmt.Errorf("unsafe zip entry path")
		}
		ext := strings.ToLower(filepath.Ext(clean))
		if ext != ".md" && ext != ".markdown" && ext != ".txt" && ext != ".html" && ext != ".htm" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		content, err := io.ReadAll(io.LimitReader(rc, maxSingleBytes+1))
		_ = rc.Close()
		if err != nil || int64(len(content)) > maxSingleBytes {
			return nil, fmt.Errorf("zip entry too large")
		}
		total += int64(len(content))
		if total > maxZipTotalBytes {
			return nil, fmt.Errorf("zip extracted size exceeds limit")
		}
		docs, err := ParseFile(clean, content)
		if err != nil {
			continue
		}
		out = append(out, docs...)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("zip archive contains no supported markdown/html/txt files")
	}
	return out, nil
}
