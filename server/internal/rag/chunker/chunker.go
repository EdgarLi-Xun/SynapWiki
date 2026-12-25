package chunker

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"gopkg.in/yaml.v3"
)

const (
	DefaultTargetTokens  = 600
	DefaultMaxTokens     = 800
	DefaultOverlapTokens = 80
)

// Options 控制 AST 分块行为与面包屑注入。
type Options struct {
	SpaceName     string
	DirPath       string
	TargetTokens  int
	MaxTokens     int
	OverlapTokens int
}

// Chunk 表示一个可用于向量化的语义分块。
type Chunk struct {
	Index       int
	HeadingPath string
	Content     string
	ChunkKind   string // text | code | table
	CodeLang    string
	TokenCount  int
}

// Result 保存 Frontmatter 提取结果与分块序列。
type Result struct {
	Frontmatter map[string]any
	Tags        []string
	Chunks      []Chunk
}

// ParseFrontmatter 剥离并解析文档头部 YAML Frontmatter。
func ParseFrontmatter(markdown string) (map[string]any, []string, string) {
	normalized := strings.ReplaceAll(markdown, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return map[string]any{}, []string{}, normalized
	}
	end := strings.Index(normalized[4:], "\n---")
	if end < 0 {
		return map[string]any{}, []string{}, normalized
	}
	raw := normalized[4 : 4+end]
	rest := normalized[4+end+4:]
	if strings.HasPrefix(rest, "\n") {
		rest = rest[1:]
	}
	meta := map[string]any{}
	if err := yaml.Unmarshal([]byte(raw), &meta); err != nil || meta == nil {
		return map[string]any{}, []string{}, normalized
	}
	return meta, extractTags(meta), rest
}

func extractTags(meta map[string]any) []string {
	raw, ok := meta["tags"]
	if !ok || raw == nil {
		return []string{}
	}
	switch v := raw.(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(asString(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return []string{}
	}
}

func asString(v any) string {
	switch s := v.(type) {
	case string:
		return s
	default:
		raw, err := yaml.Marshal(v)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(raw))
	}
}

// EstimateTokens 近似估算中英文混合文本的 Token 数。
func EstimateTokens(s string) int {
	if s == "" {
		return 0
	}
	var asciiChars, nonASCII int
	for _, r := range s {
		if r < utf8.RuneSelf {
			asciiChars++
		} else {
			nonASCII++
		}
	}
	tokens := asciiChars/4 + (nonASCII*6+4)/5
	if tokens == 0 {
		return 1
	}
	return tokens
}

type block struct {
	text        string
	kind        string
	lang        string
	headingPath string
	tokens      int
}

// ChunkMarkdown 基于 Goldmark AST 解析并执行代码块/表格/公式保护分块。
func ChunkMarkdown(opts Options, markdown string) Result {
	if opts.TargetTokens <= 0 {
		opts.TargetTokens = DefaultTargetTokens
	}
	if opts.MaxTokens <= 0 {
		opts.MaxTokens = DefaultMaxTokens
	}
	if opts.OverlapTokens < 0 {
		opts.OverlapTokens = DefaultOverlapTokens
	}

	meta, tags, body := ParseFrontmatter(markdown)
	if strings.TrimSpace(body) == "" {
		return Result{Frontmatter: meta, Tags: tags, Chunks: []Chunk{}}
	}

	src := []byte(body)
	md := goldmark.New(goldmark.WithExtensions(extension.Table))
	doc := md.Parser().Parse(text.NewReader(src))

	var headings [3]string
	blocks := make([]block, 0)

	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		if heading, ok := node.(*ast.Heading); ok {
			title := strings.TrimSpace(collectNodeText(heading, src))
			if heading.Level >= 1 && heading.Level <= 3 {
				headings[heading.Level-1] = title
				for i := heading.Level; i < 3; i++ {
					headings[i] = ""
				}
			}
			continue
		}

		hp := buildHeadingPath(opts.SpaceName, opts.DirPath, headings)
		switch n := node.(type) {
		case *ast.FencedCodeBlock:
			lang := string(n.Language(src))
			code := readLines(n.Lines(), src)
			if strings.TrimSpace(code) == "" {
				continue
			}
			fenced := "```" + lang + "\n" + strings.TrimRight(code, "\n") + "\n```"
			blocks = append(blocks, block{
				text:        fenced,
				kind:        "code",
				lang:        lang,
				headingPath: hp,
				tokens:      EstimateTokens(fenced),
			})
		case *ast.CodeBlock:
			code := readLines(n.Lines(), src)
			if strings.TrimSpace(code) == "" {
				continue
			}
			fenced := "```\n" + strings.TrimRight(code, "\n") + "\n```"
			blocks = append(blocks, block{
				text:        fenced,
				kind:        "code",
				lang:        "",
				headingPath: hp,
				tokens:      EstimateTokens(fenced),
			})
		case *extast.Table:
			tbl := renderTableMarkdown(n, src)
			if strings.TrimSpace(tbl) == "" {
				continue
			}
			blocks = append(blocks, block{
				text:        tbl,
				kind:        "table",
				headingPath: hp,
				tokens:      EstimateTokens(tbl),
			})
		default:
			raw := strings.TrimSpace(collectBlockText(node, src))
			if raw == "" {
				continue
			}
			blocks = append(blocks, block{
				text:        raw,
				kind:        "text",
				headingPath: hp,
				tokens:      EstimateTokens(raw),
			})
		}
	}

	if len(blocks) == 0 {
		return Result{Frontmatter: meta, Tags: tags, Chunks: []Chunk{}}
	}

	// 对超长普通文本块按段落/行拆开，但严禁切断 code / table / 含 $$ 的公式块。
	normalized := make([]block, 0, len(blocks))
	for _, b := range blocks {
		if b.kind != "text" || strings.Contains(b.text, "$$") || b.tokens <= opts.MaxTokens {
			normalized = append(normalized, b)
			continue
		}
		normalized = append(normalized, splitLongText(b, opts.TargetTokens)...)
	}

	chunks := assembleChunks(normalized, opts)
	return Result{Frontmatter: meta, Tags: tags, Chunks: chunks}
}

func assembleChunks(blocks []block, opts Options) []Chunk {
	chunks := make([]Chunk, 0)
	var curBlocks []block
	curTokens := 0
	curHP := ""

	flush := func(withOverlap bool) {
		if len(curBlocks) == 0 {
			return
		}
		parts := make([]string, 0, len(curBlocks))
		kind := "text"
		lang := ""
		for _, b := range curBlocks {
			parts = append(parts, b.text)
			if b.kind == "code" && kind != "code" {
				kind = "code"
				lang = b.lang
			} else if b.kind == "table" && kind == "text" {
				kind = "table"
			}
		}
		joined := strings.Join(parts, "\n\n")
		content := joined
		if curHP != "" {
			content = "[" + curHP + "]\n" + joined
		}
		chunks = append(chunks, Chunk{
			Index:       len(chunks),
			HeadingPath: curHP,
			Content:     content,
			ChunkKind:   kind,
			CodeLang:    lang,
			TokenCount:  EstimateTokens(content),
		})

		if withOverlap && opts.OverlapTokens > 0 {
			var keep []block
			sum := 0
			for i := len(curBlocks) - 1; i >= 0; i-- {
				// 不把整个巨型代码块当作 overlap 重复粘贴到下一分块。
				if curBlocks[i].kind != "text" {
					break
				}
				if sum+curBlocks[i].tokens > opts.OverlapTokens && len(keep) > 0 {
					break
				}
				keep = append([]block{curBlocks[i]}, keep...)
				sum += curBlocks[i].tokens
			}
			curBlocks = keep
			curTokens = sum
		} else {
			curBlocks = nil
			curTokens = 0
		}
	}

	for _, b := range blocks {
		if len(curBlocks) == 0 {
			curHP = b.headingPath
			curBlocks = append(curBlocks, b)
			curTokens = b.tokens
			continue
		}
		// 标题面包屑切换：先落盘旧分块，不跨标题混叠。
		if b.headingPath != curHP {
			flush(false)
			curHP = b.headingPath
			curBlocks = append(curBlocks, b)
			curTokens = b.tokens
			continue
		}
		// 若当前是代码块或表格，优先与紧邻的上文短说明合并（放宽至 1.25 * MaxTokens 以保护完整上下文）。
		limit := opts.TargetTokens
		if b.kind == "code" || b.kind == "table" {
			limit = opts.MaxTokens
		}
		if curTokens+b.tokens > limit {
			flush(b.kind == "text")
			if len(curBlocks) > 0 && curBlocks[0].headingPath != b.headingPath {
				curBlocks = nil
				curTokens = 0
			}
			curHP = b.headingPath
		}
		curBlocks = append(curBlocks, b)
		curTokens += b.tokens
	}
	flush(false)
	return chunks
}

func splitLongText(b block, targetTokens int) []block {
	var out []block
	lines := strings.Split(b.text, "\n")
	var buf []string
	bufTokens := 0
	for _, line := range lines {
		t := EstimateTokens(line)
		if bufTokens > 0 && bufTokens+t > targetTokens {
			joined := strings.Join(buf, "\n")
			out = append(out, block{text: joined, kind: "text", headingPath: b.headingPath, tokens: bufTokens})
			buf = nil
			bufTokens = 0
		}
		buf = append(buf, line)
		bufTokens += t
	}
	if len(buf) > 0 {
		joined := strings.Join(buf, "\n")
		out = append(out, block{text: joined, kind: "text", headingPath: b.headingPath, tokens: EstimateTokens(joined)})
	}
	return out
}

func buildHeadingPath(spaceName, dirPath string, headings [3]string) string {
	parts := make([]string, 0, 5)
	if s := strings.TrimSpace(spaceName); s != "" {
		parts = append(parts, s)
	}
	if s := strings.Trim(strings.TrimSpace(dirPath), "/"); s != "" {
		parts = append(parts, s)
	}
	for _, h := range headings {
		if h != "" {
			parts = append(parts, h)
		}
	}
	return strings.Join(parts, " > ")
}

func readLines(lines interface {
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

func collectNodeText(n ast.Node, src []byte) string {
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
		}
		return ast.WalkContinue, nil
	})
	return buf.String()
}

func collectBlockText(n ast.Node, src []byte) string {
	if list, ok := n.(*ast.List); ok {
		var items []string
		for li := list.FirstChild(); li != nil; li = li.NextSibling() {
			textVal := strings.TrimSpace(collectNodeText(li, src))
			if textVal != "" {
				items = append(items, "- "+textVal)
			}
		}
		return strings.Join(items, "\n")
	}
	var buf bytes.Buffer
	_ = ast.Walk(n, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := cur.(type) {
		case *ast.Text:
			buf.Write(t.Segment.Value(src))
			if t.SoftLineBreak() || t.HardLineBreak() {
				buf.WriteByte('\n')
			}
		case *ast.String:
			buf.Write(t.Value)
		}
		return ast.WalkContinue, nil
	})
	return buf.String()
}

func renderTableMarkdown(tbl *extast.Table, src []byte) string {
	var lines []string
	for row := tbl.FirstChild(); row != nil; row = row.NextSibling() {
		var cells []string
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			cells = append(cells, strings.TrimSpace(collectNodeText(cell, src)))
		}
		if len(cells) == 0 {
			continue
		}
		lines = append(lines, "| "+strings.Join(cells, " | ")+" |")
		if _, isHeader := row.(*extast.TableHeader); isHeader {
			sep := make([]string, len(cells))
			for i := range sep {
				sep[i] = "---"
			}
			lines = append(lines, "| "+strings.Join(sep, " | ")+" |")
		}
	}
	return strings.Join(lines, "\n")
}
