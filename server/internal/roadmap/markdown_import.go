// Package roadmap 实现学习路线图领域模型、服务与 HTTP 处理器。
// 本文件负责将 Markdown 学习清单解析、校验并事务化导入为路线图结构。
package roadmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 路线图 Markdown 导入体积与规模上限常量。
const (
	// MaxImportMarkdownBytes 限制单次导入 Markdown 文本体积（2 MB）。
	MaxImportMarkdownBytes = 2 << 20
	// maxImportStages 限制单次导入允许的最大阶段数量。
	maxImportStages        = 50
	// maxImportNodes 限制单次导入允许的最大节点总数。
	maxImportNodes         = 500
)

// Markdown 导入哨兵错误与解析阶段使用的预编译正则表达式。
var (
	// ErrImportTooLarge 表示 Markdown 文本体积、阶段数或节点数超出导入上限。
	ErrImportTooLarge  = errors.New("markdown roadmap exceeds limit")
	// ErrInvalidMarkdown 表示 Markdown 内容为空或未能解析出任何有效学习节点。
	ErrInvalidMarkdown = errors.New("invalid markdown roadmap")

	// reFence 匹配围栏代码块起止行（三个反引号或波浪线）。
	reFence       = regexp.MustCompile(`^\s*(?:` + "```" + `|~~~)`)
	// reH1 匹配一级标题行，用于提取路线图主标题。
	reH1          = regexp.MustCompile(`^#\s+(.+?)\s*$`)
	// reH2 匹配二级标题行，用于划分学习阶段。
	reH2          = regexp.MustCompile(`^##\s+(.+?)\s*$`)
	// reH3Plus 匹配三级至六级标题行，用于结束当前节点上下文。
	reH3Plus      = regexp.MustCompile(`^#{3,6}\s+`)
	// reHR 匹配水平分隔线（至少三个连续的 -、* 或 _）。
	reHR          = regexp.MustCompile(`^\s*(?:[-*_]\s*){3,}$`)
	// reTaskBullet 匹配无序列表项及可选任务复选框，捕获勾选状态与正文。
	reTaskBullet  = regexp.MustCompile(`^[-*+]\s+(?:\[([ xX])\]\s+)?(.+?)\s*$`)
	// reSubBullet 匹配节点下方缩进子列表项前缀，提取子项正文。
	reSubBullet   = regexp.MustCompile(`^(?:[-*+]\s+)(.+?)\s*$`)
	// reMDLink 匹配行内 Markdown 链接，捕获显示文本与目标 URL。
	reMDLink      = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	// reBareURL 匹配裸露的 http/https 链接地址。
	reBareURL     = regexp.MustCompile(`https?://[^\s<>|)]+`)
	// reHours 匹配预计学时及区间表达（如 2-4 小时、预计耗时：3h），捕获原文与上下界数值。
	reHours       = regexp.MustCompile(`(?i)((?:预计耗时[:：]\s*|预计\s*|耗时[:：]\s*)?(\d+(?:\.\d+)?)(?:\s*[-~–—到至]\s*(\d+(?:\.\d+)?))?\s*(?:小时|hrs?|h))(?:$|[^a-zA-Z0-9])`)
	// reMetaSuffix 匹配节点行末尾以分隔符引导的预计耗时元信息后缀。
	reMetaSuffix  = regexp.MustCompile(`\s*[·•|｜]\s*(?:⏱️?\s*)?(?:预计耗时|耗时).*$`)
	// reStageHours 匹配阶段标题末尾括号包裹的耗时说明，用于清洗阶段标题。
	reStageHours  = regexp.MustCompile(`\s*[（(]\s*(?:预计\s*|耗时[:：]?\s*)?\d+(?:\.\d+)?(?:\s*[-~–—到至]\s*\d+(?:\.\d+)?)?\s*(?:小时|hrs?|h)\s*[）)]\s*$`)
	// reSubField 匹配节点详情行中带可选加粗标记的中文字段标签及内容。
	reSubField    = regexp.MustCompile(`^\*{0,2}(简介|说明|描述|目标|仓库|链接|资源|参考)\*{0,2}\s*[:：]\s*(.*)$`)
	// reBoldWrap 匹配整段被 **...** 包裹的文本。
	reBoldWrap    = regexp.MustCompile(`^\*\*(.+?)\*\*$`)
	// reUnderWrap 匹配整段被 __...__ 包裹的文本。
	reUnderWrap   = regexp.MustCompile(`^__(.+?)__$`)
	// reRangeSuffix 匹配元信息后缀中的「预计耗时：...」或「耗时：...」内容。
	reRangeSuffix = regexp.MustCompile(`(?:⏱️?\s*)?(?:预计耗时|耗时)[:：]\s*(.+)$`)
)

// ExternalResource 描述节点关联的外部学习资源。
type ExternalResource struct {
	// Title 资源显示标题。
	Title string `json:"title"`
	// URL 经过协议校验的外部 http/https 链接地址。
	URL   string `json:"url"`
}

// ParsedNode 描述从 Markdown 解析出的单个学习节点。
type ParsedNode struct {
	// Title 清洗后的节点标题。
	Title             string             `json:"title"`
	// GoalMd 节点学习目标或补充说明的 Markdown 文本，为空时省略序列化。
	GoalMd            string             `json:"goal_md,omitempty"`
	// Difficulty 节点难度分类（required/advanced/project/source_code）。
	Difficulty        string             `json:"difficulty"`
	// EstimatedHours 节点预计学时（单位：小时），未提取到时为 nil。
	EstimatedHours    *float64           `json:"estimated_hours,omitempty"`
	// SortOrder 节点在所属阶段或未分组列表中的排序值（按 10 递增）。
	SortOrder         int                `json:"sort_order"`
	// ExternalResources 节点关联的去重外部资源列表。
	ExternalResources []ExternalResource `json:"external_resources"`
	// InitialStatus 节点初始学习状态（todo 或 mastered，勾选 [x]/[X] 时为 mastered）。
	InitialStatus     string             `json:"initial_status"`
}

// ParsedStage 描述从 Markdown 解析出的单个阶段。
type ParsedStage struct {
	// Title 清洗后的阶段标题。
	Title          string       `json:"title"`
	// Description 阶段补充描述（如耗时区间原文），为空时省略序列化。
	Description    string       `json:"description,omitempty"`
	// SortOrder 阶段在路线图中的排序值（按 10 递增）。
	SortOrder      int          `json:"sort_order"`
	// EstimatedHours 阶段预计学时（单位：小时），未提取到时为 nil。
	EstimatedHours *float64     `json:"estimated_hours,omitempty"`
	// Nodes 阶段下属的学习节点列表。
	Nodes          []ParsedNode `json:"nodes"`
}

// ParsedRoadmap 描述从 Markdown 解析出的完整路线图结构。
type ParsedRoadmap struct {
	// Title 路线图主标题（优先取 H1，其次回退参数或默认值）。
	Title         string        `json:"title"`
	// Description 首个二级标题之前收集的导语或说明文本，为空时省略序列化。
	Description   string        `json:"description,omitempty"`
	// Stages 含至少一个节点的有效阶段列表。
	Stages        []ParsedStage `json:"stages"`
	// UnstagedNodes 未归入任何二级标题阶段的顶层节点列表。
	UnstagedNodes []ParsedNode  `json:"unstaged_nodes"`
	// ExtraSections 未包含任何节点而被单独记录的空阶段标题列表。
	ExtraSections []string      `json:"extra_sections"`
	// TotalStages 有效阶段总数。
	TotalStages   int           `json:"total_stages"`
	// TotalNodes 阶段内节点与未分组节点的总数。
	TotalNodes    int           `json:"total_nodes"`
	// RangeMode 实际采用的学时区间取值策略（min/mid/max）。
	RangeMode     string        `json:"range_mode"`
}

// ImportMarkdownInput 描述路线图 Markdown 导入参数。
type ImportMarkdownInput struct {
	// ContentMd 待解析的 Markdown 原文内容。
	ContentMd     string `json:"content_md"`
	// FallbackTitle Markdown 缺失一级标题时使用的回退标题。
	FallbackTitle string `json:"title"`
	// RangeMode 学时区间取值策略（min/mid/max，空值或未知值回退为 mid）。
	RangeMode     string `json:"range_mode"`
}

// NormalizeRangeMode 规范化学时区间策略（min / mid / max），默认 mid。
func NormalizeRangeMode(mode string) string {
	// 去除首尾空白并转小写后匹配策略枚举，未知取值统一回退为 mid。
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "min":
		return "min"
	case "max":
		return "max"
	default:
		return "mid"
	}
}

// ParseMarkdown 将 Markdown 学习路线清单解析为阶段、节点、难度、预计学时与外部资源。
func ParseMarkdown(content, fallbackTitle, rangeMode string) (ParsedRoadmap, error) {
	// 先校验原始字节长度，防止超大文本消耗过多内存或正则计算资源。
	if len(content) > MaxImportMarkdownBytes {
		return ParsedRoadmap{}, ErrImportTooLarge
	}
	// 剔除 UTF-8 BOM 并统一换行符为 LF，便于后续逐行匹配。
	content = strings.TrimPrefix(content, "\uFEFF")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	// 全空白文本视为非法输入。
	if strings.TrimSpace(content) == "" {
		return ParsedRoadmap{}, ErrInvalidMarkdown
	}

	// 规范化学时区间取值策略并按行切分正文。
	mode := NormalizeRangeMode(rangeMode)
	lines := strings.Split(content, "\n")

	// 初始化返回结构体及空切片，避免 JSON 序列化输出 null。
	result := ParsedRoadmap{
		Stages:        []ParsedStage{},
		UnstagedNodes: []ParsedNode{},
		ExtraSections: []string{},
		RangeMode:     mode,
	}

	// 维护解析状态机变量：导语行、当前阶段指针、当前节点指针、是否遇过二级标题、是否处于代码块内。
	var preambleLines []string
	var curStage *ParsedStage
	var curNode *ParsedNode
	seenH2 := false
	inFence := false

	// flushNode 将当前正在收集的节点收尾并追加至当前阶段或未分组列表。
	flushNode := func() {
		// 没有待提交节点时直接返回。
		if curNode == nil {
			return
		}
		// 清理节点目标说明的首尾空白。
		curNode.GoalMd = strings.TrimSpace(curNode.GoalMd)
		// 按是否存在当前阶段分别归档并按 10 递增赋值 sort_order。
		if curStage != nil {
			curNode.SortOrder = len(curStage.Nodes) * 10
			curStage.Nodes = append(curStage.Nodes, *curNode)
		} else {
			curNode.SortOrder = len(result.UnstagedNodes) * 10
			result.UnstagedNodes = append(result.UnstagedNodes, *curNode)
		}
		// 清空当前节点上下文。
		curNode = nil
	}

	// flushStage 先收尾当前节点，再将当前阶段归档为有效阶段或空章节标题。
	flushStage := func() {
		// 优先落入尚未提交的最后一个节点。
		flushNode()
		// 没有待提交阶段时直接返回。
		if curStage == nil {
			return
		}
		// 无节点的二级标题记入 ExtraSections，有节点的阶段按 10 递增赋值 sort_order 并加入 Stages。
		if len(curStage.Nodes) == 0 {
			result.ExtraSections = append(result.ExtraSections, curStage.Title)
		} else {
			curStage.SortOrder = len(result.Stages) * 10
			result.Stages = append(result.Stages, *curStage)
		}
		// 清空当前阶段上下文。
		curStage = nil
	}

	// 逐行扫描 Markdown 内容并驱动状态机。
	for _, rawLine := range lines {
		// 遇到围栏代码块标记时翻转代码块状态并跳过该行。
		if reFence.MatchString(rawLine) {
			inFence = !inFence
			continue
		}
		// 代码块内部内容不参与路线图结构解析。
		if inFence {
			continue
		}

		// 忽略空行与水平分隔线。
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || reHR.MatchString(trimmed) {
			continue
		}

		// 首个二级标题前的第一个一级标题作为路线图主标题。
		if m := reH1.FindStringSubmatch(rawLine); m != nil {
			if result.Title == "" && !seenH2 {
				result.Title = cleanInlineTitle(m[1])
				continue
			}
		}

		// 二级标题标志新阶段开始：先归档上一阶段，再解析新阶段标题与学时。
		if m := reH2.FindStringSubmatch(rawLine); m != nil {
			seenH2 = true
			flushStage()
			title, desc, est := parseStageHeading(m[1], mode)
			curStage = &ParsedStage{
				Title:          title,
				Description:    desc,
				EstimatedHours: est,
				Nodes:          []ParsedNode{},
			}
			continue
		}

		// 三级及以下标题结束当前节点上下文，避免后续内容误归入上一节点。
		if reH3Plus.MatchString(rawLine) {
			flushNode()
			continue
		}

		// 检查是否为缩进子项（归属当前节点）。
		indent := leadingIndentWidth(rawLine)
		if indent >= 2 && curNode != nil {
			parseNodeDetailLine(curNode, trimmed)
			continue
		}

		// 检查是否为顶级任务/列表项。
		if m := reTaskBullet.FindStringSubmatch(trimmed); m != nil && indent < 2 {
			// 先提交上一个节点，再解析当前行创建新节点。
			flushNode()
			node := parseNodeLine(m[2], m[1], mode)
			// 仅保留标题非空的节点。
			if node.Title != "" {
				curNode = &node
			}
			continue
		}

		// 首个 ## 之前的引用或说明段落归入路线图 description。
		if !seenH2 && curNode == nil {
			line := trimmed
			// 去掉 Markdown 引用符号前缀。
			if strings.HasPrefix(line, ">") {
				line = strings.TrimSpace(strings.TrimPrefix(line, ">"))
			}
			// 仅收集非空导语行。
			if line != "" {
				preambleLines = append(preambleLines, line)
			}
			continue
		}

		// 节点下方非缩进的普通续行忽略表格/引用，若为明确字段标签仍归入节点。
		if curNode != nil && reSubField.MatchString(trimmed) {
			parseNodeDetailLine(curNode, trimmed)
		}
	}

	// 扫描结束后收尾最后一个阶段及其节点。
	flushStage()

	// 标题依次取解析结果、调用方回退标题与默认标题「导入路线图」。
	result.Title = strings.TrimSpace(result.Title)
	if result.Title == "" {
		result.Title = strings.TrimSpace(fallbackTitle)
	}
	if result.Title == "" {
		result.Title = "导入路线图"
	}
	// 将收集到的导语行按换行拼接为路线图描述。
	result.Description = strings.Join(preambleLines, "\n")

	// 汇总有效阶段数与总节点数（含未分组节点）。
	for _, st := range result.Stages {
		result.TotalNodes += len(st.Nodes)
	}
	result.TotalNodes += len(result.UnstagedNodes)
	result.TotalStages = len(result.Stages)

	// 未提取到任何节点视为无效清单。
	if result.TotalNodes == 0 {
		return ParsedRoadmap{}, ErrInvalidMarkdown
	}
	// 阶段数或节点数超限时拒绝导入。
	if result.TotalStages > maxImportStages || result.TotalNodes > maxImportNodes {
		return ParsedRoadmap{}, ErrImportTooLarge
	}

	// 返回完整解析结果。
	return result, nil
}

// leadingIndentWidth 计算行首空白缩进宽度（单个空格计 1，单个制表符计 2）。
func leadingIndentWidth(line string) int {
	// 累计行首空白字符折算宽度。
	width := 0
	for _, r := range line {
		if r == ' ' {
			width++
		} else if r == '\t' {
			width += 2
		} else {
			// 遇到首个非空白字符即停止统计。
			break
		}
	}
	return width
}

// parseStageHeading 从二级标题文本中提取阶段标题、区间耗时描述与预计学时。
func parseStageHeading(raw, rangeMode string) (title, desc string, est *float64) {
	// 去除标题首尾空白。
	full := strings.TrimSpace(raw)
	// 若能匹配出有效学时，记录数值并在其为区间表达时生成中文说明。
	if val, rawMatch := extractHours(full, rangeMode); val != nil {
		est = val
		if strings.ContainsAny(rawMatch, "-–—~到至") {
			normalized := strings.TrimSpace(rawMatch)
			// 剥离可能重复的「预计耗时」类前缀以统一输出格式。
			for _, prefix := range []string{"预计耗时：", "预计耗时:", "耗时：", "耗时:", "预计"} {
				if strings.HasPrefix(normalized, prefix) {
					normalized = strings.TrimSpace(strings.TrimPrefix(normalized, prefix))
					break
				}
			}
			desc = "预计耗时：" + normalized
		}
	}
	// 移除标题末尾括号包裹的耗时文本；若清洗后为空则回退保留原标题。
	cleaned := strings.TrimSpace(reStageHours.ReplaceAllString(full, ""))
	if cleaned == "" {
		cleaned = full
	}
	return cleaned, desc, est
}

// parseNodeLine 解析单条顶层任务/列表行，提取标题、初始状态、预计学时、难度与行内链接资源。
func parseNodeLine(rawBody, checkMark, rangeMode string) ParsedNode {
	// 初始化节点结构体，默认状态为待学习（todo）。
	node := ParsedNode{
		ExternalResources: []ExternalResource{},
		InitialStatus:     "todo",
	}
	// 复选框为 x/X 时将初始进度标记为已掌握（mastered）。
	if strings.EqualFold(strings.TrimSpace(checkMark), "x") {
		node.InitialStatus = "mastered"
	}

	// 先提取行内 Markdown 链接，再清理文本。
	body := extractMarkdownLinks(rawBody, &node.ExternalResources)
	body = strings.TrimSpace(body)

	// 拆出「· 预计耗时：...」尾部元信息。
	meta := ""
	titlePart := body
	if loc := reMetaSuffix.FindStringIndex(body); loc != nil {
		titlePart = strings.TrimSpace(body[:loc[0]])
		meta = strings.TrimSpace(body[loc[0]:])
	}

	// 优先从拆分出的元信息后缀提取学时，否则回退扫描整行正文。
	searchForHours := meta
	if searchForHours == "" {
		searchForHours = body
	}
	if val, rawMatch := extractHours(searchForHours, rangeMode); val != nil {
		node.EstimatedHours = val
		// 若尾部元信息含有耗时文本则原样记入目标说明；否则仅对区间表达保留备注。
		if rm := reRangeSuffix.FindStringSubmatch(meta); rm != nil {
			note := strings.TrimSpace(rm[1])
			if note != "" {
				node.GoalMd = "预计耗时：" + note
			}
		} else if strings.ContainsAny(rawMatch, "-–—~到至") {
			node.GoalMd = "预计耗时：" + strings.TrimSpace(rawMatch)
		}
	}

	// 清洗节点标题并基于完整行文本推断难度分类。
	node.Title = cleanInlineTitle(titlePart)
	node.Difficulty = classifyDifficulty(body)
	return node
}

// parseNodeDetailLine 解析归属于当前节点的缩进子项或带字段标签的说明行。
func parseNodeDetailLine(node *ParsedNode, trimmed string) {
	// 去除子级无序列表项目符号前缀。
	if m := reSubBullet.FindStringSubmatch(trimmed); m != nil {
		trimmed = strings.TrimSpace(m[1])
	}
	// 匹配到显式中文字段标签时按类别分流处理。
	if m := reSubField.FindStringSubmatch(trimmed); m != nil {
		label := m[1]
		val := strings.TrimSpace(m[2])
		switch label {
		case "仓库", "链接", "资源", "参考":
			// 资源类字段同时提取 Markdown 链接与剩余文本中的裸 URL。
			rest := extractMarkdownLinks(val, &node.ExternalResources)
			for _, u := range reBareURL.FindAllString(rest, -1) {
				appendSafeResource(&node.ExternalResources, label, u)
			}
		default:
			// 简介/说明/描述/目标类字段提取内联链接后将剩余文本追加至 GoalMd。
			rest := strings.TrimSpace(extractMarkdownLinks(val, &node.ExternalResources))
			if rest != "" {
				appendGoal(node, rest)
			}
		}
		return
	}

	// 无显式字段标签的子项默认提取链接后并入节点 GoalMd。
	rest := strings.TrimSpace(extractMarkdownLinks(trimmed, &node.ExternalResources))
	if rest != "" {
		appendGoal(node, rest)
	}
}

// appendGoal 将一行非空文本合并进节点的 GoalMd 字段。
func appendGoal(node *ParsedNode, line string) {
	// 忽略纯空白行。
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	// 原内容为空时直接赋值。
	if node.GoalMd == "" {
		node.GoalMd = line
		return
	}
	// 如果原先只写了「预计耗时：...」，把正式简介放前面更易读。
	if strings.HasPrefix(node.GoalMd, "预计耗时：") && !strings.Contains(node.GoalMd, "\n") {
		node.GoalMd = line + "\n" + node.GoalMd
		return
	}
	// 其余情况在末尾换行追加。
	node.GoalMd = node.GoalMd + "\n" + line
}

// extractMarkdownLinks 从文本中提取安全 Markdown 链接写入资源列表，并将原链接替换为显示文本。
func extractMarkdownLinks(text string, dest *[]ExternalResource) string {
	// 逐个匹配 [label](url) 并回调收集安全资源。
	return reMDLink.ReplaceAllStringFunc(text, func(match string) string {
		m := reMDLink.FindStringSubmatch(match)
		// 捕获分组不足时保留原片段避免越界。
		if len(m) < 3 {
			return match
		}
		label := strings.TrimSpace(m[1])
		rawURL := strings.TrimSpace(m[2])
		// 校验并去重后追加到目标资源切片。
		appendSafeResource(dest, label, rawURL)
		// 正文中仅保留可读的链接文字。
		return label
	})
}

// appendSafeResource 校验 URL 安全性并按规范化 URL 去重后追加外部资源。
func appendSafeResource(dest *[]ExternalResource, title, rawURL string) {
	// 拒绝空地址或非 http/https 协议链接。
	safeURL, ok := sanitizeExternalURL(rawURL)
	if !ok {
		return
	}
	// 跳过已存在的相同 URL，避免重复记录。
	for _, existing := range *dest {
		if existing.URL == safeURL {
			return
		}
	}
	// 标题为空时回退使用安全 URL 本身。
	label := strings.TrimSpace(title)
	if label == "" {
		label = safeURL
	}
	*dest = append(*dest, ExternalResource{Title: label, URL: safeURL})
}

// sanitizeExternalURL 校验外部资源地址是否为包含有效主机的 http/https URL。
func sanitizeExternalURL(raw string) (string, bool) {
	// 去除首尾空白并过滤空字符串。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	// 解析 URL 结构，格式非法直接拒绝。
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	// 仅允许协议为 http/https 且主机名非空的地址。
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", false
	}
	return u.String(), true
}

// extractHours 从文本中匹配预计学时或学时区间，并按 rangeMode 计算单值（保留 1 位小数）。
func extractHours(text, rangeMode string) (*float64, string) {
	// 正则匹配学时片段；未命中时返回 nil。
	m := reHours.FindStringSubmatch(text)
	if m == nil {
		return nil, ""
	}
	// 解析下界数值，非法或非正数视为无效。
	lo, err := strconv.ParseFloat(m[2], 64)
	if err != nil || lo <= 0 {
		return nil, ""
	}
	val := lo
	// 若存在上界数值且不小于下界，则根据策略取下界、上界或中值。
	if m[3] != "" {
		hi, err2 := strconv.ParseFloat(m[3], 64)
		if err2 == nil && hi >= lo {
			switch rangeMode {
			case "min":
				val = lo
			case "max":
				val = hi
			default:
				val = (lo + hi) / 2
			}
		}
	}
	// 四舍五入保留 1 位小数，并限制在合法范围 (0, 9999.9] 内。
	val = math.Round(val*10) / 10
	if val <= 0 || val > 9999.9 {
		return nil, ""
	}
	// 返回数值指针及完整学时匹配原文。
	return &val, m[1]
}

// cleanInlineTitle 剥离标题外层成对加粗标记并清理残留星号。
func cleanInlineTitle(s string) string {
	// 循环剥离最外层的 **...** 或 __...__ 包裹。
	t := strings.TrimSpace(s)
	for {
		if m := reBoldWrap.FindStringSubmatch(t); m != nil {
			t = strings.TrimSpace(m[1])
			continue
		}
		if m := reUnderWrap.FindStringSubmatch(t); m != nil {
			t = strings.TrimSpace(m[1])
			continue
		}
		break
	}
	// 删除剩余零散的 ** 标记并清理首尾空白。
	t = strings.ReplaceAll(t, "**", "")
	return strings.TrimSpace(t)
}

// classifyDifficulty 基于中英文关键词优先级推断学习节点难度枚举值。
func classifyDifficulty(text string) string {
	// 转小写用于不区分大小写的英文关键词匹配。
	lower := strings.ToLower(text)
	// 按源码精读、实战项目、进阶选修、默认必学的优先级分类。
	switch {
	case strings.Contains(text, "源码") || strings.Contains(lower, "source_code") || strings.Contains(lower, "source code"):
		return "source_code"
	case strings.Contains(text, "实战") || strings.Contains(text, "项目") || strings.Contains(text, "仿写") || strings.Contains(lower, "project"):
		return "project"
	case strings.Contains(text, "选修") || strings.Contains(text, "可选") || strings.Contains(text, "进阶") || strings.Contains(text, "拓展") || strings.Contains(lower, "advanced") || strings.Contains(lower, "optional"):
		return "advanced"
	default:
		return "required"
	}
}

// PreviewMarkdownImport 校验空间写权限并解析 Markdown，不落库。
func (s *Service) PreviewMarkdownImport(ctx context.Context, actor space.Actor, spaceID uuid.UUID, in ImportMarkdownInput) (ParsedRoadmap, error) {
	// 确认操作人对目标空间拥有写入权限。
	if err := s.requireWritableSpace(ctx, actor, spaceID); err != nil {
		return ParsedRoadmap{}, err
	}
	// 执行纯内存解析并返回预览结构。
	return ParseMarkdown(in.ContentMd, in.FallbackTitle, in.RangeMode)
}

// ImportMarkdown 解析 Markdown 并在单事务内创建路线图、阶段、节点及初始已完成进度。
func (s *Service) ImportMarkdown(ctx context.Context, actor space.Actor, spaceID uuid.UUID, in ImportMarkdownInput) (RoadmapDetail, error) {
	// 校验操作人对目标空间具备写权限。
	if err := s.requireWritableSpace(ctx, actor, spaceID); err != nil {
		return RoadmapDetail{}, err
	}
	// 解析并校验待导入的 Markdown 学习清单。
	parsed, err := ParseMarkdown(in.ContentMd, in.FallbackTitle, in.RangeMode)
	if err != nil {
		return RoadmapDetail{}, err
	}

	// 开启数据库事务确保路线图、阶段、节点与初始进度原子写入。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return RoadmapDetail{}, err
	}
	// 若提交前提前返回则自动回滚未提交事务。
	defer tx.Rollback(ctx)

	// 路线图描述为空字符串时存为 NULL。
	var descPtr *string
	if d := strings.TrimSpace(parsed.Description); d != "" {
		descPtr = &d
	}
	// 插入路线图主表记录（默认视图 list，非团队共享）并获取新主键。
	var roadmapID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO roadmaps (space_id, owner_id, title, description, default_view, is_team_shared)
		VALUES ($1, $2, $3, $4, 'list', false)
		RETURNING id
	`, spaceID, actor.ID, parsed.Title, descPtr).Scan(&roadmapID); err != nil {
		return RoadmapDetail{}, err
	}

	// insertNode 在当前事务内插入单个节点，并在初始状态为 mastered 时写入用户完成进度。
	insertNode := func(stageID *uuid.UUID, n ParsedNode) error {
		// 节点目标说明为空字符串时存为 NULL。
		var goalPtr *string
		if g := strings.TrimSpace(n.GoalMd); g != "" {
			goalPtr = &g
		}
		// 将外部资源列表序列化为 JSON 字符串用于写入 jsonb 列。
		extBytes, err := json.Marshal(n.ExternalResources)
		if err != nil {
			return fmt.Errorf("marshal external resources: %w", err)
		}
		// 插入路线图节点记录并返回新生成的 nodeID。
		var nodeID uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO roadmap_nodes (
				roadmap_id, stage_id, title, goal_md, difficulty, estimated_hours,
				sort_order, prerequisite_ids, linked_doc_ids, external_resources
			)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'{}','{}',$8::jsonb)
			RETURNING id
		`, roadmapID, stageID, n.Title, goalPtr, n.Difficulty, n.EstimatedHours, n.SortOrder, string(extBytes)).Scan(&nodeID); err != nil {
			return err
		}
		// 若 Markdown 中复选框已勾选，则为导入者幂等写入 mastered 进度记录。
		if n.InitialStatus == "mastered" {
			if _, err := tx.Exec(ctx, `
				INSERT INTO user_node_progress (user_id, roadmap_id, node_id, status, updated_at)
				VALUES ($1, $2, $3, 'mastered', now())
				ON CONFLICT (user_id, node_id)
				DO UPDATE SET status = EXCLUDED.status, updated_at = now()
			`, actor.ID, roadmapID, nodeID); err != nil {
				return err
			}
		}
		return nil
	}

	// 按解析顺序插入所有阶段及其下属节点。
	for _, st := range parsed.Stages {
		// 阶段描述为空字符串时存为 NULL。
		var stDescPtr *string
		if d := strings.TrimSpace(st.Description); d != "" {
			stDescPtr = &d
		}
		// 插入阶段记录并获取新生成的 stageID。
		var stageID uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO roadmap_stages (roadmap_id, title, description, sort_order, estimated_hours)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id
		`, roadmapID, st.Title, stDescPtr, st.SortOrder, st.EstimatedHours).Scan(&stageID); err != nil {
			return RoadmapDetail{}, err
		}
		// 逐个插入归属该阶段的节点。
		for _, n := range st.Nodes {
			if err := insertNode(&stageID, n); err != nil {
				return RoadmapDetail{}, err
			}
		}
	}

	// 插入所有未分阶段的顶层节点（stage_id 存为 NULL）。
	for _, n := range parsed.UnstagedNodes {
		if err := insertNode(nil, n); err != nil {
			return RoadmapDetail{}, err
		}
	}

	// 提交事务完成全部写入。
	if err := tx.Commit(ctx); err != nil {
		return RoadmapDetail{}, err
	}
	// 重新查询并返回完整路线图详情视图。
	return s.GetDetail(ctx, actor, roadmapID)
}

// requireWritableSpace 校验目标空间存在且当前操作人具备写权限。
func (s *Service) requireWritableSpace(ctx context.Context, actor space.Actor, spaceID uuid.UUID) error {
	// 解析空间信息与成员身份；不存在或无权读取统一返回 ErrNotFound 防止空间存在性探测。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return ErrNotFound
	}
	// 校验当前操作人对目标空间的写权限，不足时返回 ErrForbidden。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return ErrForbidden
	}
	return nil
}
