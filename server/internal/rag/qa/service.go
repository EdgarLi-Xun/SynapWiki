package qa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
)

var (
	ErrNotFound = errors.New("conversation or message not found")
	ErrInvalid  = errors.New("invalid request")
	ErrNoModel  = errors.New("no chat model configured")
)

const noAnswerMessage = "当前知识库未检索到相关记录，为避免编造接口参数或步骤，我暂不作答。你可以尝试换用关键词/错误码，或开启「结合通用技术知识补充」。"

// Conversation 表示问答会话。
type Conversation struct {
	ID          uuid.UUID             `json:"id"`
	Title       string                `json:"title"`
	ScopeFilter retriever.ScopeFilter `json:"scope_filter"`
	Mode        string                `json:"mode"`
	CreatedAt   time.Time             `json:"created_at"`
}

// Citation 表示单条引用卡片。
type Citation struct {
	Index        int     `json:"index"`
	DocID        string  `json:"doc_id"`
	SpaceSlug    string  `json:"space_slug"`
	Title        string  `json:"title"`
	HeadingPath  string  `json:"heading_path"`
	Snippet      string  `json:"snippet"`
	Score        float64 `json:"score"`
	StaleWarning bool    `json:"stale_warning"`
}

// MessageView 对外返回单条问答消息。
type MessageView struct {
	ID               uuid.UUID       `json:"id"`
	ConversationID   uuid.UUID       `json:"conversation_id"`
	Role             string          `json:"role"`
	ContentMd        string          `json:"content_md"`
	Citations        []Citation      `json:"citations"`
	IsNoAnswer       bool            `json:"is_no_answer"`
	Feedback         *string         `json:"feedback"`
	FeedbackNote     *string         `json:"feedback_note"`
	PromptTokens     int             `json:"prompt_tokens"`
	CompletionTokens int             `json:"completion_tokens"`
	TTFTMs           *int            `json:"ttft_ms"`
	CreatedAt        time.Time       `json:"created_at"`
	DebugTrace       json.RawMessage `json:"debug_trace,omitempty"`
}

// UsageDay 描述单日 Token 消耗与请求量。
type UsageDay struct {
	Day              string `json:"day"`
	Requests         int64  `json:"requests"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
}

// UsageStats 汇总 AI 调用用量、延迟指标与每日 Token 软上限状态。
type UsageStats struct {
	Requests         int64      `json:"requests"`
	PromptTokens     int64      `json:"prompt_tokens"`
	CompletionTokens int64      `json:"completion_tokens"`
	AvgTTFTMs        int64      `json:"avg_ttft_ms"`
	NoAnswerCount    int64      `json:"no_answer_count"`
	DownvoteCount    int64      `json:"downvote_count"`
	TodayTokens      int64      `json:"today_tokens"`
	DailyTokenCap    int64      `json:"daily_token_cap"`
	CapWarning       bool       `json:"cap_warning"`
	Daily            []UsageDay `json:"daily"`
}

// AskInput 是单轮问答请求。
type AskInput struct {
	Question             string                 `json:"question"`
	AllowGeneralFallback bool                   `json:"allow_general_fallback"`
	ScopeFilter          *retriever.ScopeFilter `json:"scope_filter,omitempty"`
}

// AssistInput 是划词 AI 辅助请求。
type AssistInput struct {
	Action      string `json:"action"` // polish | explain_code | summarize
	SelectionMd string `json:"selection_md"`
	ContextMd   string `json:"context_md,omitempty"`
}

// Service 管理会话、流式 RAG 问答与划词 AI 辅助。
type Service struct {
	rt        *runtime.Runtime
	models    *modelcfg.Service
	retriever *retriever.Service
	llmCli    *llm.Client
}

// NewService 创建问答服务。
func NewService(rt *runtime.Runtime, models *modelcfg.Service, ret *retriever.Service) *Service {
	return &Service{
		rt:        rt,
		models:    models,
		retriever: ret,
		llmCli:    llm.NewClient(60 * time.Second),
	}
}

// ListConversations 返回当前用户自己的问答会话列表。
func (s *Service) ListConversations(ctx context.Context, userID uuid.UUID) ([]Conversation, error) {
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, COALESCE(title, '新对话'), scope_filter, mode, created_at
		FROM qa_conversations
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT 100
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Conversation{}
	for rows.Next() {
		var c Conversation
		var rawScope []byte
		if err := rows.Scan(&c.ID, &c.Title, &rawScope, &c.Mode, &c.CreatedAt); err != nil {
			return nil, err
		}
		if len(rawScope) > 0 {
			_ = json.Unmarshal(rawScope, &c.ScopeFilter)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CreateConversation 创建会话。
func (s *Service) CreateConversation(ctx context.Context, userID uuid.UUID, title string, scope retriever.ScopeFilter) (Conversation, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "新对话"
	}
	rawScope, _ := json.Marshal(scope)
	var c Conversation
	var savedScope []byte
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO qa_conversations (user_id, title, scope_filter, mode)
		VALUES ($1, $2, $3, 'standard')
		RETURNING id, COALESCE(title, '新对话'), scope_filter, mode, created_at
	`, userID, t, rawScope).Scan(&c.ID, &c.Title, &savedScope, &c.Mode, &c.CreatedAt)
	if err != nil {
		return Conversation{}, err
	}
	if len(savedScope) > 0 {
		_ = json.Unmarshal(savedScope, &c.ScopeFilter)
	}
	return c, nil
}

// DeleteConversation 仅允许删除本人会话。
func (s *Service) DeleteConversation(ctx context.Context, userID, convID uuid.UUID) error {
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM qa_conversations WHERE id = $1 AND user_id = $2`, convID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListMessages 返回本人会话的消息历史。
func (s *Service) ListMessages(ctx context.Context, userID, convID uuid.UUID) ([]MessageView, error) {
	if _, err := s.getOwnedConversation(ctx, userID, convID); err != nil {
		return nil, err
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, conversation_id, role, content_md, citations, is_no_answer,
		       feedback, feedback_note, COALESCE(prompt_tokens, 0), COALESCE(completion_tokens, 0),
		       ttft_ms, created_at, rag_debug_trace
		FROM qa_messages
		WHERE conversation_id = $1
		ORDER BY created_at ASC
	`, convID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []MessageView{}
	for rows.Next() {
		var m MessageView
		var rawCit []byte
		var rawTrace []byte
		if err := rows.Scan(
			&m.ID, &m.ConversationID, &m.Role, &m.ContentMd, &rawCit, &m.IsNoAnswer,
			&m.Feedback, &m.FeedbackNote, &m.PromptTokens, &m.CompletionTokens,
			&m.TTFTMs, &m.CreatedAt, &rawTrace,
		); err != nil {
			return nil, err
		}
		m.Citations = []Citation{}
		if len(rawCit) > 0 {
			_ = json.Unmarshal(rawCit, &m.Citations)
		}
		if len(rawTrace) > 0 {
			m.DebugTrace = rawTrace
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// UsageStats 统计近 14 天问答用量与首字延迟（管理员看全库，成员仅看本人会话）。
func (s *Service) UsageStats(ctx context.Context, userID uuid.UUID, isAdmin bool) (UsageStats, error) {
	var stats UsageStats
	stats.Daily = []UsageDay{}
	cond := "c.user_id = $1"
	args := []any{userID}
	if isAdmin {
		cond = "1=1"
		args = nil
	}
	summarySQL := `
		SELECT COUNT(*),
		       COALESCE(SUM(m.prompt_tokens), 0),
		       COALESCE(SUM(m.completion_tokens), 0),
		       COALESCE(AVG(m.ttft_ms), 0)::bigint,
		       COUNT(*) FILTER (WHERE m.is_no_answer = true),
		       COUNT(*) FILTER (WHERE m.feedback = 'down')
		FROM qa_messages m
		JOIN qa_conversations c ON c.id = m.conversation_id
		WHERE m.role = 'assistant' AND ` + cond
	if err := s.rt.Pool().QueryRow(ctx, summarySQL, args...).Scan(
		&stats.Requests, &stats.PromptTokens, &stats.CompletionTokens,
		&stats.AvgTTFTMs, &stats.NoAnswerCount, &stats.DownvoteCount,
	); err != nil {
		return UsageStats{}, err
	}
	dailySQL := `
		SELECT to_char(m.created_at::date, 'YYYY-MM-DD') AS day,
		       COUNT(*),
		       COALESCE(SUM(m.prompt_tokens), 0),
		       COALESCE(SUM(m.completion_tokens), 0)
		FROM qa_messages m
		JOIN qa_conversations c ON c.id = m.conversation_id
		WHERE m.role = 'assistant'
		  AND m.created_at >= now() - interval '14 days'
		  AND ` + cond + `
		GROUP BY m.created_at::date
		ORDER BY m.created_at::date ASC`
	rows, err := s.rt.Pool().Query(ctx, dailySQL, args...)
	if err != nil {
		return UsageStats{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var d UsageDay
		if err := rows.Scan(&d.Day, &d.Requests, &d.PromptTokens, &d.CompletionTokens); err != nil {
			return UsageStats{}, err
		}
		stats.Daily = append(stats.Daily, d)
	}
	if err := rows.Err(); err != nil {
		return UsageStats{}, err
	}
	todayStr := time.Now().Format("2006-01-02")
	for _, d := range stats.Daily {
		if d.Day == todayStr {
			stats.TodayTokens += d.PromptTokens + d.CompletionTokens
		}
	}
	stats.DailyTokenCap = parseDailyTokenCap()
	if stats.DailyTokenCap > 0 && stats.TodayTokens*100 >= stats.DailyTokenCap*80 {
		stats.CapWarning = true
	}
	return stats, nil
}

func parseDailyTokenCap() int64 {
	raw := strings.TrimSpace(os.Getenv("AI_DAILY_TOKEN_CAP"))
	if raw == "" {
		return 0
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// Feedback 更新本人会话内消息的点赞/点踩反馈。
func (s *Service) Feedback(ctx context.Context, userID, messageID uuid.UUID, feedback, note string) error {
	if feedback != "up" && feedback != "down" {
		return ErrInvalid
	}
	var notePtr *string
	if trimmed := strings.TrimSpace(note); trimmed != "" {
		notePtr = &trimmed
	}
	tag, err := s.rt.Pool().Exec(ctx, `
		UPDATE qa_messages m
		SET feedback = $3, feedback_note = $4
		FROM qa_conversations c
		WHERE m.id = $1 AND m.conversation_id = c.id AND c.user_id = $2
	`, messageID, userID, feedback, notePtr)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// BuildRAGPrompts 组装防幻觉系统提示与用户消息。
func BuildRAGPrompts(question string, citations []Citation, allowGeneralFallback bool) []llm.Message {
	if len(citations) == 0 && allowGeneralFallback {
		return []llm.Message{
			{
				Role: "system",
				Content: "你是 SynapWiki 的技术知识库助手。当前知识库未检索到可靠记录，用户已显式开启「结合通用技术知识补充」。" +
					"请在回答开头明确标注【通用技术知识补充（非知识库记录）】，严禁伪造引用或谎称内容来自库内文档。保持代码块语言标注准确。",
			},
			{Role: "user", Content: question},
		}
	}
	var ctxBuf strings.Builder
	hasStale := false
	for _, c := range citations {
		if c.StaleWarning {
			hasStale = true
		}
		fmt.Fprintf(&ctxBuf, "[%d] %s (%s)\n%s\n\n", c.Index, c.Title, c.HeadingPath, c.Snippet)
	}
	staleRule := ""
	if hasStale {
		staleRule = "部分参考文档已超过复审周期或已标记废弃，请在回答末尾提醒用户核实当前代码与线上配置。"
	}
	sys := "你是 SynapWiki 的技术知识库助手。必须严格基于下方提供的带编号文档片段作答，" +
		"关键结论与步骤后使用 [1]、[2] 标注引用编号；绝不编造片段中未出现的 API、命令行参数或配置项；" +
		"若片段不足以完整回答，明确指出缺失部分。输出规范的 Markdown 与带语言标记的代码块。" + staleRule
	return []llm.Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: fmt.Sprintf("参考片段：\n%s\n用户问题：%s", ctxBuf.String(), question)},
	}
}

// BuildAssistPrompts 组装划词 AI 辅助提示词。
func BuildAssistPrompts(action, selection, contextMd string) ([]llm.Message, error) {
	sel := strings.TrimSpace(selection)
	if sel == "" {
		return nil, ErrInvalid
	}
	var sys string
	switch action {
	case "polish":
		sys = "你是技术写作编辑。请润色用户选中的 Markdown 文本，提升清晰度与专业度，严格保留专有名词、代码块、命令与链接不被误改，直接输出润色后的 Markdown。"
	case "explain_code":
		sys = "你是资深软件工程师。请简洁清晰地解释用户选中的代码或报错信息：说明核心逻辑、关键参数及潜在注意点，使用中文和规范 Markdown。"
	case "summarize":
		sys = "你是技术文档助手。请将用户选中的内容提炼为 3–5 条精简要点摘要，保留关键结论、错误码与指标。"
	case "to_faq":
		sys = "请将用户提供的排障日志或长文提炼为标准排障 FAQ Markdown（包含：现象/报错关键词、可能根因、排查命令、解决方案与预防建议）。"
	case "to_runbook":
		sys = "请将用户提供的排错记录或多条闪念整理为标准工程手册 Runbook / RFC Markdown（背景、前置条件、操作步骤、回滚预案与检查清单）。"
	case "translate_en":
		sys = "Translate the user's technical Markdown into clear, idiomatic English. Preserve code blocks, CLI flags, API identifiers, and proper nouns verbatim."
	case "translate_zh":
		sys = "请将用户提供的英文技术 Markdown 翻译为准确自然的简体中文，严格保留代码块、命令参数、接口标识与专有名词原文。"
	case "gen_code":
		sys = "你是资深多语言工程师。请依据用户需求生成可运行的简洁示例代码（带语言标注的 Markdown 代码块与关键注释），不要编造不存在的库 API。"
	case "to_blog":
		sys = "请将内部技术笔记脱敏润色为一篇可公开发布的技术博客 Markdown（吸引人的标题、摘要、结构化小节与代码说明），移除任何内网域名/内部代号提示。"
	case "gen_roadmap":
		sys = "请根据用户给出的技术主题生成分阶段学习路线图 Markdown（按周/阶段拆分，标注难度：必学/进阶/实战/源码精读、建议学时与里程碑产出）。"
	case "quiz":
		sys = "请根据用户选中的技术内容先给出 3 行知识点速览，再设计 3–5 道高质量技术自测题（覆盖原理、排障与边界），并在末尾用折叠格式附参考答案。"
	case "review_report":
		sys = "请根据用户的学习打卡记录生成一份阶段成长复盘报告（累计投入主题、掌握亮点、薄弱项与下一阶段复习建议）。"
	default:
		return nil, ErrInvalid
	}
	user := sel
	if trimmed := strings.TrimSpace(contextMd); trimmed != "" {
		if len(trimmed) > 2000 {
			trimmed = trimmed[:2000]
		}
		user = "上下文参考：\n" + trimmed + "\n\n选中内容：\n" + sel
	}
	return []llm.Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: user},
	}, nil
}

func (s *Service) getOwnedConversation(ctx context.Context, userID, convID uuid.UUID) (Conversation, error) {
	var c Conversation
	var rawScope []byte
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, COALESCE(title, '新对话'), scope_filter, mode, created_at
		FROM qa_conversations
		WHERE id = $1 AND user_id = $2
	`, convID, userID).Scan(&c.ID, &c.Title, &rawScope, &c.Mode, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, err
	}
	if len(rawScope) > 0 {
		_ = json.Unmarshal(rawScope, &c.ScopeFilter)
	}
	return c, nil
}
