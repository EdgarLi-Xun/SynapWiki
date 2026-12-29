// Package chunker 提供基于 Goldmark AST 的 Markdown 语义分块能力，
// 支持解析 YAML Frontmatter、注入标题面包屑，并保护代码块、表格与块级公式不被截断。
package chunker

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"gopkg.in/yaml.v3"
)

// 分块 Token 容量与重叠窗口的默认参数常量（单位：估算 Token）。
const (
	// DefaultTargetTokens 单个分块的目标 Token 上限。
	DefaultTargetTokens = 600
	// DefaultMaxTokens 单个分块允许的最大 Token 上限（用于代码块/表格放宽及长文本拆分阈值）。
	DefaultMaxTokens = 800
	// DefaultOverlapTokens 相邻普通文本分块之间默认保留的重叠 Token 上限。
	DefaultOverlapTokens = 80
)

// Options 控制 AST 分块行为与面包屑注入。
type Options struct {
	// SpaceName 所属知识库空间名称，用于拼接标题面包屑首段（为空则省略）。
	SpaceName string
	// DirPath 文档所在目录路径，用于拼接标题面包屑（为空或仅含斜杠则省略）。
	DirPath string
	// TargetTokens 普通文本分块目标 Token 上限（<=0 时回退为 DefaultTargetTokens）。
	TargetTokens int
	// MaxTokens 分块最大 Token 上限（<=0 时回退为 DefaultMaxTokens）。
	MaxTokens int
	// OverlapTokens 相邻分块重叠保留的 Token 上限（<0 时回退为 DefaultOverlapTokens；0 表示关闭重叠）。
	OverlapTokens int
}

// Chunk 表示一个可用于向量化的语义分块。
type Chunk struct {
	// Index 分块在结果切片中的从 0 开始序号。
	Index int
	// HeadingPath 由空间名、目录路径与 H1~H3 标题拼接的面包屑路径（为空表示无路径前缀）。
	HeadingPath string
	// Content 分块最终文本内容（若 HeadingPath 非空，则首行注入 "[HeadingPath]\n"）。
	Content string
	// ChunkKind 分块主类型：text（普通文本）、code（代码块）或 table（表格）。
	ChunkKind string // text | code | table
	// CodeLang 分块主类型为 code 时首个代码块的语言标识（无语言或非代码块时为空）。
	CodeLang string
	// TokenCount 分块最终 Content 的估算 Token 数。
	TokenCount int
}

// Result 保存 Frontmatter 提取结果与分块序列。
type Result struct {
	// Frontmatter 解析出的 YAML Frontmatter 键值对映射（无有效 Frontmatter 时为空 map）。
	Frontmatter map[string]any
	// Tags 从 Frontmatter 的 tags 字段提取并去重前的非空标签切片（无标签时为空切片）。
	Tags []string
	// Chunks 按原文顺序切分并装配后的语义分块列表（正文为空时为空切片）。
	Chunks []Chunk
}

// ParseFrontmatter 剥离并解析文档头部 YAML Frontmatter，返回元数据映射、标签列表及剥离后的正文。
func ParseFrontmatter(markdown string) (map[string]any, []string, string) {
	// 统一 Windows CRLF 换行符为 LF，保证分隔符匹配稳定。
	normalized := strings.ReplaceAll(markdown, "\r\n", "\n")
	// 不以 Frontmatter 起始分隔符开头时直接返回空元数据与原正文。
	if !strings.HasPrefix(normalized, "---\n") {
		return map[string]any{}, []string{}, normalized
	}
	// 在起始 "---\n" 之后查找结束分隔符 "\n---"。
	end := strings.Index(normalized[4:], "\n---")
	// 未找到闭合分隔符则视为普通正文，不做剥离。
	if end < 0 {
		return map[string]any{}, []string{}, normalized
	}
	// 截取两个分隔符之间的原始 YAML 文本。
	raw := normalized[4 : 4+end]
	// 跳过结束分隔符 "\n---"（4 字节），获取剩余正文。
	rest := normalized[4+end+4:]
	// 若结束分隔符后紧跟换行符，则剥离该单个前导换行。
	if strings.HasPrefix(rest, "\n") {
		rest = rest[1:]
	}
	// 准备用于接收 YAML 解析结果的元数据映射。
	meta := map[string]any{}
	// 解析 YAML 失败或结果为空映射（如 null）时回退为无 Frontmatter。
	if err := yaml.Unmarshal([]byte(raw), &meta); err != nil || meta == nil {
		return map[string]any{}, []string{}, normalized
	}
	// 返回解析出的元数据、提取的标签切片及剥离后的正文。
	return meta, extractTags(meta), rest
}

// extractTags 从 Frontmatter 元数据的 tags 字段中提取非空字符串标签列表。
func extractTags(meta map[string]any) []string {
	// 读取 tags 键，不存在或为 nil 时返回空切片。
	raw, ok := meta["tags"]
	if !ok || raw == nil {
		return []string{}
	}
	// 按 YAML 反序列化可能产生的实际类型分别提取标签。
	switch v := raw.(type) {
	case []any:
		// 预分配容量以减少切片扩容。
		out := make([]string, 0, len(v))
		// 遍历元素并转为去除首尾空白的字符串。
		for _, item := range v {
			// 仅收集非空标签项。
			if s := strings.TrimSpace(asString(item)); s != "" {
				out = append(out, s)
			}
		}
		// 返回提取的标签切片。
		return out
	case []string:
		// 预分配容量以减少切片扩容。
		out := make([]string, 0, len(v))
		// 遍历字符串切片并去除首尾空白。
		for _, item := range v {
			// 仅收集非空标签项。
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		// 返回提取的标签切片。
		return out
	case string:
		// 单个字符串形式支持逗号分隔多个标签。
		parts := strings.Split(v, ",")
		// 预分配容量。
		out := make([]string, 0, len(parts))
		// 遍历逗号分隔片段并去除首尾空白。
		for _, p := range parts {
			// 仅收集非空标签片段。
			if s := strings.TrimSpace(p); s != "" {
				out = append(out, s)
			}
		}
		// 返回提取的标签切片。
		return out
	default:
		// 其他不支持的类型（如数字、映射等）直接返回空切片。
		return []string{}
	}
}

// asString 将任意 YAML 值转换为字符串（字符串直返，其他类型经 YAML 序列化后去空白）。
func asString(v any) string {
	// 判断是否为字符串类型。
	switch s := v.(type) {
	case string:
		// 字符串值直接返回。
		return s
	default:
		// 非字符串值使用 yaml.Marshal 转为文本表示。
		raw, err := yaml.Marshal(v)
		// 序列化失败时返回空串，避免污染标签。
		if err != nil {
			return ""
		}
		// 去除序列化末尾换行及首尾空白后返回。
		return strings.TrimSpace(string(raw))
	}
}

// EstimateTokens 近似估算中英文混合文本的 Token 数（ASCII 约 4 字符/Token，非 ASCII 约 1.2 Token/字符）。
func EstimateTokens(s string) int {
	// 空字符串直接返回 0。
	if s == "" {
		return 0
	}
	// 分别统计 ASCII 与非 ASCII 的 Unicode 码点数量。
	var asciiChars, nonASCII int
	// 按 rune 遍历文本，准确区分多字节字符。
	for _, r := range s {
		// 小于 utf8.RuneSelf（128）计入 ASCII 字符。
		if r < utf8.RuneSelf {
			asciiChars++
		} else {
			// 其余字符（如中文等）计入非 ASCII 字符。
			nonASCII++
		}
	}
	// 近似折算：ASCII 按 1/4，非 ASCII 按 6/5（加 4 做整数向上取整）。
	tokens := asciiChars/4 + (nonASCII*6+4)/5
	// 非空短文本（如 1~3 个 ASCII 字符）至少记为 1 Token。
	if tokens == 0 {
		return 1
	}
	// 返回估算的 Token 总数。
	return tokens
}

// block 表示 AST 解析出的中间语义块，用于后续超长拆分与分块装配。
type block struct {
	// text 块的标准化文本内容（代码块已包裹围栏，表格已渲染为 Markdown）。
	text string
	// kind 块类型：text（普通文本）、code（代码块）或 table（表格）。
	kind string
	// lang 代码块的语言标识（仅围栏代码块可能有值，其余为空）。
	lang string
	// headingPath 该块所属的标题面包屑路径。
	headingPath string
	// tokens 该块 text 的估算 Token 数。
	tokens int
}

// ChunkMarkdown 基于 Goldmark AST 解析 Markdown 文档，并执行代码块、表格与块级公式保护分块。
func ChunkMarkdown(opts Options, markdown string) Result {
	// 目标 Token 参数非法时回退默认值。
	if opts.TargetTokens <= 0 {
		opts.TargetTokens = DefaultTargetTokens
	}
	// 最大 Token 参数非法时回退默认值。
	if opts.MaxTokens <= 0 {
		opts.MaxTokens = DefaultMaxTokens
	}
	// 重叠 Token 参数为负时回退默认值（允许显式传 0 关闭重叠）。
	if opts.OverlapTokens < 0 {
		opts.OverlapTokens = DefaultOverlapTokens
	}

	// 先解析并剥离文档头部 Frontmatter。
	meta, tags, body := ParseFrontmatter(markdown)
	// 正文仅含空白字符时直接返回空分块列表。
	if strings.TrimSpace(body) == "" {
		return Result{Frontmatter: meta, Tags: tags, Chunks: []Chunk{}}
	}

	// 若正文整体为独立流程图 JSON，提取节点与连线可读文本参与检索。
	if extracted, ok := extractFlowchartText(body); ok {
		body = extracted
	}

	// 将正文转为字节切片供 Goldmark 读取器切片访问。
	src := []byte(body)
	// 创建启用 GFM 表格扩展的 Goldmark 解析器。
	md := goldmark.New(goldmark.WithExtensions(extension.Table))
	// 解析生成文档 AST 根节点。
	doc := md.Parser().Parse(text.NewReader(src))

	// 维护当前上下文中的 H1~H3 三级标题栈。
	var headings [3]string
	// 存储按文档顺序提取出的语义块。
	blocks := make([]block, 0)

	// 遍历 AST 顶层兄弟节点。
	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		// 遇到标题节点时更新标题栈并跳过正文块生成。
		if heading, ok := node.(*ast.Heading); ok {
			// 提取标题纯文本并去除首尾空白。
			title := strings.TrimSpace(collectNodeText(heading, src))
			// 仅追踪 H1~H3 级别标题以控制面包屑层级深度。
			if heading.Level >= 1 && heading.Level <= 3 {
				// 写入当前级别标题文本。
				headings[heading.Level-1] = title
				// 清空所有更深层级标题，防止旧子标题残留。
				for i := heading.Level; i < 3; i++ {
					headings[i] = ""
				}
			}
			// 标题本身通过面包屑注入分块内容，不单独成块。
			continue
		}

		// 基于空间名、目录路径与当前标题栈构建面包屑路径。
		hp := buildHeadingPath(opts.SpaceName, opts.DirPath, headings)
		// 按节点类型转换为对应的中间语义块。
		switch n := node.(type) {
		case *ast.FencedCodeBlock:
			// 读取围栏代码块声明的语言标识。
			lang := string(n.Language(src))
			// 拼接代码块的全部文本行。
			code := readLines(n.Lines(), src)
			// 跳过空白围栏代码块。
			if strings.TrimSpace(code) == "" {
				continue
			}
			// 嵌入式流程图代码块提取节点与连线可读文本参与检索。
			if strings.EqualFold(strings.TrimSpace(lang), "flowchart") {
				if extracted, ok := extractFlowchartText(code); ok {
					blocks = append(blocks, block{
						text:        extracted,
						kind:        "text",
						headingPath: hp,
						tokens:      EstimateTokens(extracted),
					})
					continue
				}
			}
			// 重新包裹标准 Markdown 代码围栏并去掉尾部多余换行。
			fenced := "```" + lang + "\n" + strings.TrimRight(code, "\n") + "\n```"
			// 追加代码块语义块并估算 Token 数。
			blocks = append(blocks, block{
				text:        fenced,
				kind:        "code",
				lang:        lang,
				headingPath: hp,
				tokens:      EstimateTokens(fenced),
			})
		case *ast.CodeBlock:
			// 读取缩进式代码块的全部文本行。
			code := readLines(n.Lines(), src)
			// 跳过空白缩进代码块。
			if strings.TrimSpace(code) == "" {
				continue
			}
			// 统一包裹为无语言标识的围栏代码块格式。
			fenced := "```\n" + strings.TrimRight(code, "\n") + "\n```"
			// 追加代码块语义块并估算 Token 数。
			blocks = append(blocks, block{
				text:        fenced,
				kind:        "code",
				lang:        "",
				headingPath: hp,
				tokens:      EstimateTokens(fenced),
			})
		case *extast.Table:
			// 将表格 AST 节点重新渲染为 Markdown 管道表格文本。
			tbl := renderTableMarkdown(n, src)
			// 跳过无有效内容的空表格。
			if strings.TrimSpace(tbl) == "" {
				continue
			}
			// 追加表格语义块并估算 Token 数。
			blocks = append(blocks, block{
				text:        tbl,
				kind:        "table",
				headingPath: hp,
				tokens:      EstimateTokens(tbl),
			})
		default:
			// 其他块级节点（段落、列表、引用等）统一抽取纯文本。
			raw := strings.TrimSpace(collectBlockText(node, src))
			// 跳过空白节点。
			if raw == "" {
				continue
			}
			// 追加普通文本语义块并估算 Token 数。
			blocks = append(blocks, block{
				text:        raw,
				kind:        "text",
				headingPath: hp,
				tokens:      EstimateTokens(raw),
			})
		}
	}

	// 若未提取出任何有效语义块，返回空分块结果。
	if len(blocks) == 0 {
		return Result{Frontmatter: meta, Tags: tags, Chunks: []Chunk{}}
	}

	// 对超长普通文本块按段落/行拆开，但严禁切断 code / table / 含 $$ 的公式块。
	normalized := make([]block, 0, len(blocks))
	// 遍历全部语义块执行长度归一化。
	for _, b := range blocks {
		// 非普通文本块、包含块级公式分隔符 $$ 或未超过 MaxTokens 的块原样保留。
		if b.kind != "text" || strings.Contains(b.text, "$$") || b.tokens <= opts.MaxTokens {
			normalized = append(normalized, b)
			continue
		}
		// 仅对超长普通文本块按 TargetTokens 逐行拆分。
		normalized = append(normalized, splitLongText(b, opts.TargetTokens)...)
	}

	// 将归一化后的语义块装配为带面包屑和重叠窗口的最终分块列表。
	chunks := assembleChunks(normalized, opts)
	// 返回完整分块结果。
	return Result{Frontmatter: meta, Tags: tags, Chunks: chunks}
}

// assembleChunks 将语义块按标题面包屑、Token 上限与重叠策略装配为最终分块切片。
func assembleChunks(blocks []block, opts Options) []Chunk {
	// 初始化最终分块列表。
	chunks := make([]Chunk, 0)
	// curBlocks 暂存当前分块正在累积的语义块。
	var curBlocks []block
	// curTokens 记录 curBlocks 的估算 Token 累加值。
	curTokens := 0
	// curHP 记录当前分块绑定的标题面包屑路径。
	curHP := ""

	// flush 将当前累积的语义块落盘为一个 Chunk，并按需保留尾部文本作为下一分块重叠。
	flush := func(withOverlap bool) {
		// 无待落盘块时直接返回。
		if len(curBlocks) == 0 {
			return
		}
		// 收集各块文本并推导分块主类型与代码语言。
		parts := make([]string, 0, len(curBlocks))
		// 默认分块类型为普通文本。
		kind := "text"
		// 默认无代码语言标识。
		lang := ""
		// 优先级：code > table > text；首个 code 块决定 CodeLang。
		for _, b := range curBlocks {
			// 收集块文本。
			parts = append(parts, b.text)
			// 遇到首个代码块时将分块主类型提升为 code 并记录语言。
			if b.kind == "code" && kind != "code" {
				kind = "code"
				lang = b.lang
			} else if b.kind == "table" && kind == "text" {
				// 仅在尚未出现代码块时将分块主类型提升为 table。
				kind = "table"
			}
		}
		// 用双换行连接同一分块内的各个语义块。
		joined := strings.Join(parts, "\n\n")
		// 初始化最终内容为拼接正文。
		content := joined
		// 存在面包屑路径时在正文顶部注入 "[HeadingPath]\n" 上下文前缀。
		if curHP != "" {
			content = "[" + curHP + "]\n" + joined
		}
		// 追加已装配完成的 Chunk 并计算含面包屑的最终 Token 数。
		chunks = append(chunks, Chunk{
			Index:       len(chunks),
			HeadingPath: curHP,
			Content:     content,
			ChunkKind:   kind,
			CodeLang:    lang,
			TokenCount:  EstimateTokens(content),
		})

		// 若要求重叠且配置了正的 OverlapTokens，则从末尾回溯保留普通文本块。
		if withOverlap && opts.OverlapTokens > 0 {
			// keep 按原文顺序保存要结转到下一分块的尾部块。
			var keep []block
			// sum 累计保留块的 Token 数。
			sum := 0
			// 从后向前遍历当前分块中的语义块。
			for i := len(curBlocks) - 1; i >= 0; i-- {
				// 不把整个巨型代码块当作 overlap 重复粘贴到下一分块。
				if curBlocks[i].kind != "text" {
					break
				}
				// 超出重叠预算且已保留至少一块时停止继续回溯。
				if sum+curBlocks[i].tokens > opts.OverlapTokens && len(keep) > 0 {
					break
				}
				// 头插以维持原始块顺序。
				keep = append([]block{curBlocks[i]}, keep...)
				// 累加已保留块的 Token 数。
				sum += curBlocks[i].tokens
			}
			// 以重叠块集合作为下一分块的初始状态。
			curBlocks = keep
			curTokens = sum
		} else {
			// 不启用重叠时清空缓冲区与 Token 计数。
			curBlocks = nil
			curTokens = 0
		}
	}

	// 逐块执行分组装配。
	for _, b := range blocks {
		// 缓冲区为空时直接放入首个块并绑定其面包屑。
		if len(curBlocks) == 0 {
			curHP = b.headingPath
			curBlocks = append(curBlocks, b)
			curTokens = b.tokens
			continue
		}
		// 标题面包屑切换：先落盘旧分块（不带重叠），不跨标题混叠。
		if b.headingPath != curHP {
			flush(false)
			curHP = b.headingPath
			curBlocks = append(curBlocks, b)
			curTokens = b.tokens
			continue
		}
		// 默认按 TargetTokens 控量；代码块或表格放宽至 MaxTokens 以尽量与紧邻上文短说明合并。
		limit := opts.TargetTokens
		if b.kind == "code" || b.kind == "table" {
			limit = opts.MaxTokens
		}
		// 累加当前块后会超出上限时，先落盘已有内容（仅后续为普通文本块时保留重叠）。
		if curTokens+b.tokens > limit {
			flush(b.kind == "text")
			// 若重叠保留块的标题路径与当前块不一致（防御性检查），则清空重来。
			if len(curBlocks) > 0 && curBlocks[0].headingPath != b.headingPath {
				curBlocks = nil
				curTokens = 0
			}
			// 同步当前分块面包屑路径。
			curHP = b.headingPath
		}
		// 将当前块加入缓冲区并累加 Token 数。
		curBlocks = append(curBlocks, b)
		curTokens += b.tokens
	}
	// 落盘最后一个未输出的分块（末尾不再保留重叠）。
	flush(false)
	// 返回最终分块列表。
	return chunks
}

// splitLongText 将超长普通文本块按换行逐行切分为接近 targetTokens 大小的多个文本块。
func splitLongText(b block, targetTokens int) []block {
	// 存放切分后的子文本块。
	var out []block
	// 按换行符拆分成行序列。
	lines := strings.Split(b.text, "\n")
	// buf 暂存当前子块累积的行。
	var buf []string
	// bufTokens 记录 buf 中各行估算 Token 的累加和。
	bufTokens := 0
	// 遍历每一行并按目标 Token 数贪心装箱。
	for _, line := range lines {
		// 估算当前行的 Token 数。
		t := EstimateTokens(line)
		// 当前子块非空且加入该行会超出 targetTokens 时，先封包输出。
		if bufTokens > 0 && bufTokens+t > targetTokens {
			// 用换行重新拼接已累积的行。
			joined := strings.Join(buf, "\n")
			// 生成新的 text 类型子块并沿用原面包屑。
			out = append(out, block{text: joined, kind: "text", headingPath: b.headingPath, tokens: bufTokens})
			// 重置行缓冲区与 Token 计数。
			buf = nil
			bufTokens = 0
		}
		// 将当前行加入缓冲区并累加估算 Token。
		buf = append(buf, line)
		bufTokens += t
	}
	// 若缓冲区仍有剩余行，拼接后作为最后一块输出并重新估算精确 Token。
	if len(buf) > 0 {
		joined := strings.Join(buf, "\n")
		out = append(out, block{text: joined, kind: "text", headingPath: b.headingPath, tokens: EstimateTokens(joined)})
	}
	// 返回切分后的子块列表。
	return out
}

// buildHeadingPath 将空间名、目录路径与 H1~H3 标题栈拼接为以 " > " 分隔的面包屑字符串。
func buildHeadingPath(spaceName, dirPath string, headings [3]string) string {
	// 预分配最多 5 段（空间名 + 目录路径 + 3 级标题）。
	parts := make([]string, 0, 5)
	// 追加非空空间名称。
	if s := strings.TrimSpace(spaceName); s != "" {
		parts = append(parts, s)
	}
	// 去除空白及首尾斜杠后追加非空目录路径。
	if s := strings.Trim(strings.TrimSpace(dirPath), "/"); s != "" {
		parts = append(parts, s)
	}
	// 按 H1->H2->H3 顺序追加非空标题。
	for _, h := range headings {
		if h != "" {
			parts = append(parts, h)
		}
	}
	// 使用统一分隔符连接各段并返回。
	return strings.Join(parts, " > ")
}

// readLines 依次读取 Goldmark 行片段集合在源字节切片中的内容并拼接为字符串。
func readLines(lines interface {
	// Len 返回片段总数。
	Len() int
	// At 返回指定下标对应的文本片段。
	At(i int) text.Segment
}, src []byte) string {
	// 创建字节缓冲用于高效拼接多行文本。
	var buf bytes.Buffer
	// 按下标顺序写出每一行片段对应字节。
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		buf.Write(seg.Value(src))
	}
	// 转为字符串返回。
	return buf.String()
}

// collectNodeText 遍历 AST 节点收集行内纯文本，软/硬换行以空格替代（适用于标题与表格单元格）。
func collectNodeText(n ast.Node, src []byte) string {
	// 创建字节缓冲累计文本内容。
	var buf bytes.Buffer
	// 深度优先遍历节点树（回调永不返回错误，忽略 Walk 返回值）。
	_ = ast.Walk(n, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
		// 仅在进入节点阶段读取文本，避免重复写入。
		if !entering {
			return ast.WalkContinue, nil
		}
		// 仅收集 *ast.Text 节点的内容。
		if t, ok := cur.(*ast.Text); ok {
			// 写入文本片段原始字节。
			buf.Write(t.Segment.Value(src))
			// 行内软/硬换行转换为单个空格，保证单行紧凑可读。
			if t.SoftLineBreak() || t.HardLineBreak() {
				buf.WriteByte(' ')
			}
		}
		// 继续遍历后续节点。
		return ast.WalkContinue, nil
	})
	// 返回汇总后的纯文本。
	return buf.String()
}

// collectBlockText 提取块级 AST 节点的纯文本，列表项渲染为 "- " 开头的多行文本，其余保留换行。
func collectBlockText(n ast.Node, src []byte) string {
	// 列表节点按项展开，每项前缀 "- " 并以换行分隔。
	if list, ok := n.(*ast.List); ok {
		// 存放提取出的非空列表项。
		var items []string
		// 遍历列表的每个子项节点。
		for li := list.FirstChild(); li != nil; li = li.NextSibling() {
			// 提取列表项纯文本并去除首尾空白。
			textVal := strings.TrimSpace(collectNodeText(li, src))
			// 仅保留非空列表项。
			if textVal != "" {
				items = append(items, "- "+textVal)
			}
		}
		// 用换行符拼接所有列表项并返回。
		return strings.Join(items, "\n")
	}
	// 非列表节点创建字节缓冲累计文本。
	var buf bytes.Buffer
	// 深度优先遍历节点树（回调永不返回错误，忽略 Walk 返回值）。
	_ = ast.Walk(n, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
		// 仅在进入节点阶段处理文本内容。
		if !entering {
			return ast.WalkContinue, nil
		}
		// 收集 Text 片段与 String 字面节点。
		switch t := cur.(type) {
		case *ast.Text:
			// 写入原始文本字节。
			buf.Write(t.Segment.Value(src))
			// 保留软/硬换行为换行符，便于后续超长文本按行拆分。
			if t.SoftLineBreak() || t.HardLineBreak() {
				buf.WriteByte('\n')
			}
		case *ast.String:
			// 写入解析器直接存储的字符串字面值。
			buf.Write(t.Value)
		}
		// 继续遍历剩余子节点。
		return ast.WalkContinue, nil
	})
	// 返回拼接后的块级文本。
	return buf.String()
}

// renderTableMarkdown 将 Goldmark 表格 AST 节点渲染为标准 Markdown 管道表格文本。
func renderTableMarkdown(tbl *extast.Table, src []byte) string {
	// 存放渲染后的每一行表格文本。
	var lines []string
	// 逐行遍历表格子节点（表头行与数据行）。
	for row := tbl.FirstChild(); row != nil; row = row.NextSibling() {
		// 收集当前行的所有单元格文本。
		var cells []string
		// 遍历行内各单元格并抽取单行纯文本。
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			cells = append(cells, strings.TrimSpace(collectNodeText(cell, src)))
		}
		// 跳过不含任何单元格的空行。
		if len(cells) == 0 {
			continue
		}
		// 按 Markdown 表格语法拼接当前行。
		lines = append(lines, "| "+strings.Join(cells, " | ")+" |")
		// 表头行之后紧跟对齐分隔行 "| --- | --- |"。
		if _, isHeader := row.(*extast.TableHeader); isHeader {
			// 为每列生成 "---" 分隔符。
			sep := make([]string, len(cells))
			for i := range sep {
				sep[i] = "---"
			}
			// 追加表头分隔行。
			lines = append(lines, "| "+strings.Join(sep, " | ")+" |")
		}
	}
	// 用换行符拼接所有表格行并返回。
	return strings.Join(lines, "\n")
}

type flowchartNodePayload struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Data  struct {
		Label string `json:"label"`
	} `json:"data"`
}

type flowchartEdgePayload struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Label  string `json:"label"`
}

type flowchartPayload struct {
	Nodes []flowchartNodePayload `json:"nodes"`
	Edges []flowchartEdgePayload `json:"edges"`
}

// extractFlowchartText 尝试将流程图 JSON 解析为可供检索的自然语言摘要（节点列表与连线关系）。
func extractFlowchartText(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return "", false
	}
	var payload flowchartPayload
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return "", false
	}
	if len(payload.Nodes) == 0 && len(payload.Edges) == 0 {
		return "", false
	}
	labels := make(map[string]string, len(payload.Nodes))
	var lines []string
	for _, node := range payload.Nodes {
		lbl := strings.TrimSpace(node.Data.Label)
		if lbl == "" {
			lbl = strings.TrimSpace(node.Label)
		}
		if node.ID != "" && lbl != "" {
			labels[node.ID] = lbl
		}
		if lbl != "" {
			lines = append(lines, "- "+lbl)
		}
	}
	for _, edge := range payload.Edges {
		src := labels[edge.Source]
		if src == "" {
			src = edge.Source
		}
		dst := labels[edge.Target]
		if dst == "" {
			dst = edge.Target
		}
		if src == "" && dst == "" {
			continue
		}
		edgeLabel := strings.TrimSpace(edge.Label)
		if edgeLabel != "" {
			lines = append(lines, src+" --("+edgeLabel+")--> "+dst)
		} else {
			lines = append(lines, src+" --> "+dst)
		}
	}
	if len(lines) == 0 {
		return "", false
	}
	return strings.Join(lines, "\n"), true
}
