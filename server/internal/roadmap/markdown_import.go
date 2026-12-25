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

const (
	// MaxImportMarkdownBytes 限制单次导入 Markdown 文本体积（2 MB）。
	MaxImportMarkdownBytes = 2 << 20
	maxImportStages        = 50
	maxImportNodes         = 500
)

var (
	ErrImportTooLarge  = errors.New("markdown roadmap exceeds limit")
	ErrInvalidMarkdown = errors.New("invalid markdown roadmap")

	reFence       = regexp.MustCompile(`^\s*(?:` + "```" + `|~~~)`)
	reH1          = regexp.MustCompile(`^#\s+(.+?)\s*$`)
	reH2          = regexp.MustCompile(`^##\s+(.+?)\s*$`)
	reH3Plus      = regexp.MustCompile(`^#{3,6}\s+`)
	reHR          = regexp.MustCompile(`^\s*(?:[-*_]\s*){3,}$`)
	reTaskBullet  = regexp.MustCompile(`^[-*+]\s+(?:\[([ xX])\]\s+)?(.+?)\s*$`)
	reSubBullet   = regexp.MustCompile(`^(?:[-*+]\s+)(.+?)\s*$`)
	reMDLink      = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	reBareURL     = regexp.MustCompile(`https?://[^\s<>|)]+`)
	reHours       = regexp.MustCompile(`(?i)((?:预计耗时[:：]\s*|预计\s*|耗时[:：]\s*)?(\d+(?:\.\d+)?)(?:\s*[-~–—到至]\s*(\d+(?:\.\d+)?))?\s*(?:小时|hrs?|h))(?:$|[^a-zA-Z0-9])`)
	reMetaSuffix  = regexp.MustCompile(`\s*[·•|｜]\s*(?:⏱️?\s*)?(?:预计耗时|耗时).*$`)
	reStageHours  = regexp.MustCompile(`\s*[（(]\s*(?:预计\s*|耗时[:：]?\s*)?\d+(?:\.\d+)?(?:\s*[-~–—到至]\s*\d+(?:\.\d+)?)?\s*(?:小时|hrs?|h)\s*[）)]\s*$`)
	reSubField    = regexp.MustCompile(`^\*{0,2}(简介|说明|描述|目标|仓库|链接|资源|参考)\*{0,2}\s*[:：]\s*(.*)$`)
	reBoldWrap    = regexp.MustCompile(`^\*\*(.+?)\*\*$`)
	reUnderWrap   = regexp.MustCompile(`^__(.+?)__$`)
	reRangeSuffix = regexp.MustCompile(`(?:⏱️?\s*)?(?:预计耗时|耗时)[:：]\s*(.+)$`)
)

// ExternalResource 描述节点关联的外部学习资源。
type ExternalResource struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// ParsedNode 描述从 Markdown 解析出的单个学习节点。
type ParsedNode struct {
	Title             string             `json:"title"`
	GoalMd            string             `json:"goal_md,omitempty"`
	Difficulty        string             `json:"difficulty"`
	EstimatedHours    *float64           `json:"estimated_hours,omitempty"`
	SortOrder         int                `json:"sort_order"`
	ExternalResources []ExternalResource `json:"external_resources"`
	InitialStatus     string             `json:"initial_status"`
}

// ParsedStage 描述从 Markdown 解析出的单个阶段。
type ParsedStage struct {
	Title          string       `json:"title"`
	Description    string       `json:"description,omitempty"`
	SortOrder      int          `json:"sort_order"`
	EstimatedHours *float64     `json:"estimated_hours,omitempty"`
	Nodes          []ParsedNode `json:"nodes"`
}

// ParsedRoadmap 描述从 Markdown 解析出的完整路线图结构。
type ParsedRoadmap struct {
	Title         string        `json:"title"`
	Description   string        `json:"description,omitempty"`
	Stages        []ParsedStage `json:"stages"`
	UnstagedNodes []ParsedNode  `json:"unstaged_nodes"`
	ExtraSections []string      `json:"extra_sections"`
	TotalStages   int           `json:"total_stages"`
	TotalNodes    int           `json:"total_nodes"`
	RangeMode     string        `json:"range_mode"`
}

// ImportMarkdownInput 描述路线图 Markdown 导入参数。
type ImportMarkdownInput struct {
	ContentMd     string `json:"content_md"`
	FallbackTitle string `json:"title"`
	RangeMode     string `json:"range_mode"`
}

// NormalizeRangeMode 规范化学时区间策略（min / mid / max），默认 mid。
func NormalizeRangeMode(mode string) string {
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
	if len(content) > MaxImportMarkdownBytes {
		return ParsedRoadmap{}, ErrImportTooLarge
	}
	content = strings.TrimPrefix(content, "\uFEFF")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	if strings.TrimSpace(content) == "" {
		return ParsedRoadmap{}, ErrInvalidMarkdown
	}

	mode := NormalizeRangeMode(rangeMode)
	lines := strings.Split(content, "\n")

	result := ParsedRoadmap{
		Stages:        []ParsedStage{},
		UnstagedNodes: []ParsedNode{},
		ExtraSections: []string{},
		RangeMode:     mode,
	}

	var preambleLines []string
	var curStage *ParsedStage
	var curNode *ParsedNode
	seenH2 := false
	inFence := false

	flushNode := func() {
		if curNode == nil {
			return
		}
		curNode.GoalMd = strings.TrimSpace(curNode.GoalMd)
		if curStage != nil {
			curNode.SortOrder = len(curStage.Nodes) * 10
			curStage.Nodes = append(curStage.Nodes, *curNode)
		} else {
			curNode.SortOrder = len(result.UnstagedNodes) * 10
			result.UnstagedNodes = append(result.UnstagedNodes, *curNode)
		}
		curNode = nil
	}

	flushStage := func() {
		flushNode()
		if curStage == nil {
			return
		}
		if len(curStage.Nodes) == 0 {
			result.ExtraSections = append(result.ExtraSections, curStage.Title)
		} else {
			curStage.SortOrder = len(result.Stages) * 10
			result.Stages = append(result.Stages, *curStage)
		}
		curStage = nil
	}

	for _, rawLine := range lines {
		if reFence.MatchString(rawLine) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}

		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || reHR.MatchString(trimmed) {
			continue
		}

		if m := reH1.FindStringSubmatch(rawLine); m != nil {
			if result.Title == "" && !seenH2 {
				result.Title = cleanInlineTitle(m[1])
				continue
			}
		}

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

		if reH3Plus.MatchString(rawLine) {
			flushNode()
			continue
		}

		// 检查是否为缩进子项（归属当前节点）
		indent := leadingIndentWidth(rawLine)
		if indent >= 2 && curNode != nil {
			parseNodeDetailLine(curNode, trimmed)
			continue
		}

		// 检查是否为顶级任务/列表项
		if m := reTaskBullet.FindStringSubmatch(trimmed); m != nil && indent < 2 {
			flushNode()
			node := parseNodeLine(m[2], m[1], mode)
			if node.Title != "" {
				curNode = &node
			}
			continue
		}

		// 首个 ## 之前的引用或说明段落归入路线图 description
		if !seenH2 && curNode == nil {
			line := trimmed
			if strings.HasPrefix(line, ">") {
				line = strings.TrimSpace(strings.TrimPrefix(line, ">"))
			}
			if line != "" {
				preambleLines = append(preambleLines, line)
			}
			continue
		}

		// 节点下方非缩进的普通续行忽略表格/引用，若为明确字段标签仍归入节点
		if curNode != nil && reSubField.MatchString(trimmed) {
			parseNodeDetailLine(curNode, trimmed)
		}
	}

	flushStage()

	result.Title = strings.TrimSpace(result.Title)
	if result.Title == "" {
		result.Title = strings.TrimSpace(fallbackTitle)
	}
	if result.Title == "" {
		result.Title = "导入路线图"
	}
	result.Description = strings.Join(preambleLines, "\n")

	for _, st := range result.Stages {
		result.TotalNodes += len(st.Nodes)
	}
	result.TotalNodes += len(result.UnstagedNodes)
	result.TotalStages = len(result.Stages)

	if result.TotalNodes == 0 {
		return ParsedRoadmap{}, ErrInvalidMarkdown
	}
	if result.TotalStages > maxImportStages || result.TotalNodes > maxImportNodes {
		return ParsedRoadmap{}, ErrImportTooLarge
	}

	return result, nil
}

func leadingIndentWidth(line string) int {
	width := 0
	for _, r := range line {
		if r == ' ' {
			width++
		} else if r == '\t' {
			width += 2
		} else {
			break
		}
	}
	return width
}

func parseStageHeading(raw, rangeMode string) (title, desc string, est *float64) {
	full := strings.TrimSpace(raw)
	if val, rawMatch := extractHours(full, rangeMode); val != nil {
		est = val
		if strings.ContainsAny(rawMatch, "-–—~到至") {
			normalized := strings.TrimSpace(rawMatch)
			for _, prefix := range []string{"预计耗时：", "预计耗时:", "耗时：", "耗时:", "预计"} {
				if strings.HasPrefix(normalized, prefix) {
					normalized = strings.TrimSpace(strings.TrimPrefix(normalized, prefix))
					break
				}
			}
			desc = "预计耗时：" + normalized
		}
	}
	cleaned := strings.TrimSpace(reStageHours.ReplaceAllString(full, ""))
	if cleaned == "" {
		cleaned = full
	}
	return cleaned, desc, est
}

func parseNodeLine(rawBody, checkMark, rangeMode string) ParsedNode {
	node := ParsedNode{
		ExternalResources: []ExternalResource{},
		InitialStatus:     "todo",
	}
	if strings.EqualFold(strings.TrimSpace(checkMark), "x") {
		node.InitialStatus = "mastered"
	}

	// 先提取行内 Markdown 链接，再清理文本
	body := extractMarkdownLinks(rawBody, &node.ExternalResources)
	body = strings.TrimSpace(body)

	// 拆出「· 预计耗时：...」尾部元信息
	meta := ""
	titlePart := body
	if loc := reMetaSuffix.FindStringIndex(body); loc != nil {
		titlePart = strings.TrimSpace(body[:loc[0]])
		meta = strings.TrimSpace(body[loc[0]:])
	}

	searchForHours := meta
	if searchForHours == "" {
		searchForHours = body
	}
	if val, rawMatch := extractHours(searchForHours, rangeMode); val != nil {
		node.EstimatedHours = val
		if rm := reRangeSuffix.FindStringSubmatch(meta); rm != nil {
			note := strings.TrimSpace(rm[1])
			if note != "" {
				node.GoalMd = "预计耗时：" + note
			}
		} else if strings.ContainsAny(rawMatch, "-–—~到至") {
			node.GoalMd = "预计耗时：" + strings.TrimSpace(rawMatch)
		}
	}

	node.Title = cleanInlineTitle(titlePart)
	node.Difficulty = classifyDifficulty(body)
	return node
}

func parseNodeDetailLine(node *ParsedNode, trimmed string) {
	if m := reSubBullet.FindStringSubmatch(trimmed); m != nil {
		trimmed = strings.TrimSpace(m[1])
	}
	if m := reSubField.FindStringSubmatch(trimmed); m != nil {
		label := m[1]
		val := strings.TrimSpace(m[2])
		switch label {
		case "仓库", "链接", "资源", "参考":
			rest := extractMarkdownLinks(val, &node.ExternalResources)
			for _, u := range reBareURL.FindAllString(rest, -1) {
				appendSafeResource(&node.ExternalResources, label, u)
			}
		default:
			rest := strings.TrimSpace(extractMarkdownLinks(val, &node.ExternalResources))
			if rest != "" {
				appendGoal(node, rest)
			}
		}
		return
	}

	rest := strings.TrimSpace(extractMarkdownLinks(trimmed, &node.ExternalResources))
	if rest != "" {
		appendGoal(node, rest)
	}
}

func appendGoal(node *ParsedNode, line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	if node.GoalMd == "" {
		node.GoalMd = line
		return
	}
	// 如果原先只写了「预计耗时：...」，把正式简介放前面更易读
	if strings.HasPrefix(node.GoalMd, "预计耗时：") && !strings.Contains(node.GoalMd, "\n") {
		node.GoalMd = line + "\n" + node.GoalMd
		return
	}
	node.GoalMd = node.GoalMd + "\n" + line
}

func extractMarkdownLinks(text string, dest *[]ExternalResource) string {
	return reMDLink.ReplaceAllStringFunc(text, func(match string) string {
		m := reMDLink.FindStringSubmatch(match)
		if len(m) < 3 {
			return match
		}
		label := strings.TrimSpace(m[1])
		rawURL := strings.TrimSpace(m[2])
		appendSafeResource(dest, label, rawURL)
		return label
	})
}

func appendSafeResource(dest *[]ExternalResource, title, rawURL string) {
	safeURL, ok := sanitizeExternalURL(rawURL)
	if !ok {
		return
	}
	for _, existing := range *dest {
		if existing.URL == safeURL {
			return
		}
	}
	label := strings.TrimSpace(title)
	if label == "" {
		label = safeURL
	}
	*dest = append(*dest, ExternalResource{Title: label, URL: safeURL})
}

func sanitizeExternalURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", false
	}
	return u.String(), true
}

func extractHours(text, rangeMode string) (*float64, string) {
	m := reHours.FindStringSubmatch(text)
	if m == nil {
		return nil, ""
	}
	lo, err := strconv.ParseFloat(m[2], 64)
	if err != nil || lo <= 0 {
		return nil, ""
	}
	val := lo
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
	val = math.Round(val*10) / 10
	if val <= 0 || val > 9999.9 {
		return nil, ""
	}
	return &val, m[1]
}

func cleanInlineTitle(s string) string {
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
	t = strings.ReplaceAll(t, "**", "")
	return strings.TrimSpace(t)
}

func classifyDifficulty(text string) string {
	lower := strings.ToLower(text)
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
	if err := s.requireWritableSpace(ctx, actor, spaceID); err != nil {
		return ParsedRoadmap{}, err
	}
	return ParseMarkdown(in.ContentMd, in.FallbackTitle, in.RangeMode)
}

// ImportMarkdown 解析 Markdown 并在单事务内创建路线图、阶段、节点及初始已完成进度。
func (s *Service) ImportMarkdown(ctx context.Context, actor space.Actor, spaceID uuid.UUID, in ImportMarkdownInput) (RoadmapDetail, error) {
	if err := s.requireWritableSpace(ctx, actor, spaceID); err != nil {
		return RoadmapDetail{}, err
	}
	parsed, err := ParseMarkdown(in.ContentMd, in.FallbackTitle, in.RangeMode)
	if err != nil {
		return RoadmapDetail{}, err
	}

	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return RoadmapDetail{}, err
	}
	defer tx.Rollback(ctx)

	var descPtr *string
	if d := strings.TrimSpace(parsed.Description); d != "" {
		descPtr = &d
	}
	var roadmapID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO roadmaps (space_id, owner_id, title, description, default_view, is_team_shared)
		VALUES ($1, $2, $3, $4, 'list', false)
		RETURNING id
	`, spaceID, actor.ID, parsed.Title, descPtr).Scan(&roadmapID); err != nil {
		return RoadmapDetail{}, err
	}

	insertNode := func(stageID *uuid.UUID, n ParsedNode) error {
		var goalPtr *string
		if g := strings.TrimSpace(n.GoalMd); g != "" {
			goalPtr = &g
		}
		extBytes, err := json.Marshal(n.ExternalResources)
		if err != nil {
			return fmt.Errorf("marshal external resources: %w", err)
		}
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

	for _, st := range parsed.Stages {
		var stDescPtr *string
		if d := strings.TrimSpace(st.Description); d != "" {
			stDescPtr = &d
		}
		var stageID uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO roadmap_stages (roadmap_id, title, description, sort_order, estimated_hours)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id
		`, roadmapID, st.Title, stDescPtr, st.SortOrder, st.EstimatedHours).Scan(&stageID); err != nil {
			return RoadmapDetail{}, err
		}
		for _, n := range st.Nodes {
			if err := insertNode(&stageID, n); err != nil {
				return RoadmapDetail{}, err
			}
		}
	}

	for _, n := range parsed.UnstagedNodes {
		if err := insertNode(nil, n); err != nil {
			return RoadmapDetail{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return RoadmapDetail{}, err
	}
	return s.GetDetail(ctx, actor, roadmapID)
}

func (s *Service) requireWritableSpace(ctx context.Context, actor space.Actor, spaceID uuid.UUID) error {
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return ErrNotFound
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return ErrForbidden
	}
	return nil
}
