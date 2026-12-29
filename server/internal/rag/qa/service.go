// Package qa 实现知识库问答会话、RAG 流式问答、划词 AI 辅助、用量统计与多文档深度综合能力。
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
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
)

// 问答业务层通用哨兵错误定义。
var (
	// ErrNotFound 表示目标会话或消息不存在，或不属于当前操作用户。
	ErrNotFound = errors.New("conversation or message not found")
	// ErrInvalid 表示请求参数非法（如反馈值不在允许范围或辅助操作/内容无效）。
	ErrInvalid = errors.New("invalid request")
	// ErrNoModel 表示系统尚未配置默认 Chat 对话模型。
	ErrNoModel = errors.New("no chat model configured")
)

// noAnswerMessage 在未检索到可靠依据且未开启通用知识补充时返回的诚实拒答文案。
const noAnswerMessage = "当前知识库未检索到相关记录，为避免编造接口参数或步骤，我暂不作答。你可以尝试换用关键词/错误码，或开启「结合通用技术知识补充」。"

// noAnswerMessageEN 是英文界面下未检索到可靠依据时的诚实拒答文案。
const noAnswerMessageEN = "No relevant records were found in the knowledge base. I stopped generating to avoid fabricating API parameters or steps. Try different keywords/error codes, or enable general technical knowledge fallback."

// noAnswerMessageForLocale 按请求语言返回对应的拒答文案。
func noAnswerMessageForLocale(locale string) string {
	if httpx.NormalizeLocale(locale) == httpx.LocaleEN {
		return noAnswerMessageEN
	}
	return noAnswerMessage
}

// defaultConvTitle 按请求语言返回新建会话的默认标题。
func defaultConvTitle(locale string) string {
	if httpx.NormalizeLocale(locale) == httpx.LocaleEN {
		return "New Chat"
	}
	return "新对话"
}

// Conversation 表示问答会话。
type Conversation struct {
	// ID 会话唯一标识（UUID）。
	ID uuid.UUID `json:"id"`
	// Title 会话展示标题，默认“新对话”。
	Title string `json:"title"`
	// ScopeFilter 会话默认检索范围过滤条件。
	ScopeFilter retriever.ScopeFilter `json:"scope_filter"`
	// Mode 会话模式（新建时默认为 "standard"）。
	Mode string `json:"mode"`
	// CreatedAt 会话创建时间。
	CreatedAt time.Time `json:"created_at"`
}

// Citation 表示单条引用卡片。
type Citation struct {
	// Index 引用序号（从 1 开始，对应回答正文中的 [n] 标注）。
	Index int `json:"index"`
	// DocID 被引用文档 UUID 字符串。
	DocID string `json:"doc_id"`
	// SpaceSlug 被引用文档所属空间的 slug 标识。
	SpaceSlug string `json:"space_slug"`
	// Title 被引用文档标题。
	Title string `json:"title"`
	// HeadingPath 命中分块所在的标题层级路径。
	HeadingPath string `json:"heading_path"`
	// Snippet 命中分块的摘要片段。
	Snippet string `json:"snippet"`
	// Score 综合检索相关性得分。
	Score float64 `json:"score"`
	// StaleWarning 文档是否超过复审周期或已标记废弃。
	StaleWarning bool `json:"stale_warning"`
}

// MessageView 对外返回单条问答消息。
type MessageView struct {
	// ID 消息唯一标识（UUID）。
	ID uuid.UUID `json:"id"`
	// ConversationID 所属会话 UUID。
	ConversationID uuid.UUID `json:"conversation_id"`
	// Role 消息角色（"user" 或 "assistant"）。
	Role string `json:"role"`
	// ContentMd 消息正文 Markdown 文本。
	ContentMd string `json:"content_md"`
	// Citations 助手消息关联的引用卡片列表，用户消息通常为空切片。
	Citations []Citation `json:"citations"`
	// IsNoAnswer 是否为未命中知识库而触发的拒答消息。
	IsNoAnswer bool `json:"is_no_answer"`
	// Feedback 用户反馈（"up"、"down" 或 nil 表示未评价）。
	Feedback *string `json:"feedback"`
	// FeedbackNote 用户反馈补充说明；未填写时为 nil。
	FeedbackNote *string `json:"feedback_note"`
	// PromptTokens 输入提示词消耗的 token 数。
	PromptTokens int `json:"prompt_tokens"`
	// CompletionTokens 模型生成消耗的 token 数。
	CompletionTokens int `json:"completion_tokens"`
	// TTFTMs 首字响应耗时（毫秒）；未记录时为 nil。
	TTFTMs *int `json:"ttft_ms"`
	// CreatedAt 消息创建时间。
	CreatedAt time.Time `json:"created_at"`
	// DebugTrace 检索阶段调试轨迹原始 JSON（仅在存在时输出）。
	DebugTrace json.RawMessage `json:"debug_trace,omitempty"`
	// DegradeReason 检索降级原因说明（从 rag_debug_trace 提升，与实时 SSE meta 保持一致）。
	DegradeReason string `json:"degrade_reason,omitempty"`
}

// UsageDay 描述单日 Token 消耗与请求量。
type UsageDay struct {
	// Day 统计日期字符串（格式 YYYY-MM-DD）。
	Day string `json:"day"`
	// Requests 当日助手回复请求次数。
	Requests int64 `json:"requests"`
	// PromptTokens 当日累计输入 token 数。
	PromptTokens int64 `json:"prompt_tokens"`
	// CompletionTokens 当日累计输出 token 数。
	CompletionTokens int64 `json:"completion_tokens"`
}

// UsageStats 汇总 AI 调用用量、延迟指标与每日 Token 软上限状态。
type UsageStats struct {
	// Requests 累计助手回复请求总数。
	Requests int64 `json:"requests"`
	// PromptTokens 累计输入 token 总数。
	PromptTokens int64 `json:"prompt_tokens"`
	// CompletionTokens 累计输出 token 总数。
	CompletionTokens int64 `json:"completion_tokens"`
	// AvgTTFTMs 历史平均首字响应延迟（毫秒）。
	AvgTTFTMs int64 `json:"avg_ttft_ms"`
	// NoAnswerCount 触发无依据拒答的次数。
	NoAnswerCount int64 `json:"no_answer_count"`
	// DownvoteCount 收到点踩反馈的消息数量。
	DownvoteCount int64 `json:"downvote_count"`
	// TodayTokens 当天累计消耗的总 token 数（输入加输出）。
	TodayTokens int64 `json:"today_tokens"`
	// DailyTokenCap 通过环境变量 AI_DAILY_TOKEN_CAP 配置的每日软上限（0 表示未限制）。
	DailyTokenCap int64 `json:"daily_token_cap"`
	// CapWarning 当日用量是否已达到软上限的 80% 预警阈值。
	CapWarning bool `json:"cap_warning"`
	// Daily 近 14 天按日聚合的用量明细（升序排列）。
	Daily []UsageDay `json:"daily"`
}

// AskInput 是单轮问答请求。
type AskInput struct {
	// Question 用户本轮提问文本。
	Question string `json:"question"`
	// AllowGeneralFallback 未命中库内文档时是否允许使用通用技术知识补充回答。
	AllowGeneralFallback bool `json:"allow_general_fallback"`
	// ScopeFilter 可选的临时检索范围覆盖；非 nil 时同时更新会话默认范围。
	ScopeFilter *retriever.ScopeFilter `json:"scope_filter,omitempty"`
}

// AssistInput 是划词 AI 辅助请求。
type AssistInput struct {
	// Action 辅助操作类型（polish | explain_code | summarize | to_faq | to_runbook | translate_en | translate_zh | gen_code | to_blog | gen_roadmap | quiz | review_report）。
	Action string `json:"action"` // polish | explain_code | summarize
	// SelectionMd 用户选中或输入的待处理 Markdown 文本。
	SelectionMd string `json:"selection_md"`
	// ContextMd 可选的周边上下文 Markdown（最多截取前 2000 字节）。
	ContextMd string `json:"context_md,omitempty"`
}

// Service 管理会话、流式 RAG 问答与划词 AI 辅助。
type Service struct {
	// rt 运行时依赖，提供数据库连接池等基础资源。
	rt *runtime.Runtime
	// models 模型配置服务，用于读取默认 Chat 模型端点。
	models *modelcfg.Service
	// retriever 权限隔离混合检索服务。
	retriever *retriever.Service
	// llmCli 流式大模型 HTTP 客户端（默认 60 秒超时）。
	llmCli *llm.Client
}

// NewService 创建问答服务。
func NewService(rt *runtime.Runtime, models *modelcfg.Service, ret *retriever.Service) *Service {
	// 初始化 60 秒超时的 LLM 客户端并组装 Service 实例。
	return &Service{
		rt:        rt,
		models:    models,
		retriever: ret,
		llmCli:    llm.NewClient(60 * time.Second),
	}
}

// ListConversations 返回当前用户自己的问答会话列表。
func (s *Service) ListConversations(ctx context.Context, userID uuid.UUID) ([]Conversation, error) {
	// 按创建时间倒序查询当前用户最多 100 条会话记录。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, COALESCE(title, '新对话'), scope_filter, mode, created_at
		FROM qa_conversations
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT 100
	`, userID)
	// 查询出错时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 退出函数前关闭游标释放连接。
	defer rows.Close()

	// 初始化非 nil 空切片确保序列化为 [] 而非 null。
	out := []Conversation{}
	// 逐行扫描会话字段并反序列化 scope_filter。
	for rows.Next() {
		var c Conversation
		var rawScope []byte
		// 扫描单行字段，出错立即中断并返回。
		if err := rows.Scan(&c.ID, &c.Title, &rawScope, &c.Mode, &c.CreatedAt); err != nil {
			return nil, err
		}
		// 若存在范围 JSON 则解析到结构体字段（忽略历史异常 JSON）。
		if len(rawScope) > 0 {
			_ = json.Unmarshal(rawScope, &c.ScopeFilter)
		}
		// 追加会话至返回列表。
		out = append(out, c)
	}
	// 返回结果切片与遍历阶段潜在错误。
	return out, rows.Err()
}

// CreateConversation 创建会话。
func (s *Service) CreateConversation(ctx context.Context, userID uuid.UUID, title string, scope retriever.ScopeFilter) (Conversation, error) {
	// 去除标题首尾空白；为空时使用默认标题。
	t := strings.TrimSpace(title)
	if t == "" {
		t = "新对话"
	}
	// 将检索范围序列化为 JSON 以便存入数据库。
	rawScope, _ := json.Marshal(scope)
	var c Conversation
	var savedScope []byte
	// 插入新会话并返回数据库落盘后的完整记录。
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO qa_conversations (user_id, title, scope_filter, mode)
		VALUES ($1, $2, $3, 'standard')
		RETURNING id, COALESCE(title, '新对话'), scope_filter, mode, created_at
	`, userID, t, rawScope).Scan(&c.ID, &c.Title, &savedScope, &c.Mode, &c.CreatedAt)
	// 插入或扫描失败时返回零值与错误。
	if err != nil {
		return Conversation{}, err
	}
	// 反序列化数据库返回的 scope_filter 字段。
	if len(savedScope) > 0 {
		_ = json.Unmarshal(savedScope, &c.ScopeFilter)
	}
	// 返回新建的会话对象。
	return c, nil
}

// DeleteConversation 仅允许删除本人会话。
func (s *Service) DeleteConversation(ctx context.Context, userID, convID uuid.UUID) error {
	// 执行带 user_id 归属条件的删除语句。
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM qa_conversations WHERE id = $1 AND user_id = $2`, convID, userID)
	// 数据库执行出错时直接透传错误。
	if err != nil {
		return err
	}
	// 未命中任何记录时返回 ErrNotFound（不存在或非本人所有）。
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListMessages 返回本人会话的消息历史。
func (s *Service) ListMessages(ctx context.Context, userID, convID uuid.UUID) ([]MessageView, error) {
	// 先校验目标会话存在且归属当前用户。
	if _, err := s.getOwnedConversation(ctx, userID, convID); err != nil {
		return nil, err
	}
	// 按时间升序查询该会话下的全部消息。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, conversation_id, role, content_md, citations, is_no_answer,
		       feedback, feedback_note, COALESCE(prompt_tokens, 0), COALESCE(completion_tokens, 0),
		       ttft_ms, created_at, rag_debug_trace
		FROM qa_messages
		WHERE conversation_id = $1
		ORDER BY created_at ASC
	`, convID)
	// 查询失败时返回错误。
	if err != nil {
		return nil, err
	}
	// 退出函数前释放结果集游标。
	defer rows.Close()

	// 初始化非 nil 空切片以便 JSON 序列化为数组。
	out := []MessageView{}
	// 逐行扫描消息并解析引用及调试轨迹。
	for rows.Next() {
		var m MessageView
		var rawCit []byte
		var rawTrace []byte
		// 读取单条消息的全部列数据。
		if err := rows.Scan(
			&m.ID, &m.ConversationID, &m.Role, &m.ContentMd, &rawCit, &m.IsNoAnswer,
			&m.Feedback, &m.FeedbackNote, &m.PromptTokens, &m.CompletionTokens,
			&m.TTFTMs, &m.CreatedAt, &rawTrace,
		); err != nil {
			return nil, err
		}
		// 默认初始化引用为空切片并按需反序列化 JSON。
		m.Citations = []Citation{}
		if len(rawCit) > 0 {
			_ = json.Unmarshal(rawCit, &m.Citations)
		}
		// 仅在有调试轨迹字节时透传原始 JSON。
		if len(rawTrace) > 0 {
			m.DebugTrace = rawTrace
		}
		// 追加消息视图到结果列表。
		out = append(out, m)
	}
	// 返回消息列表及游标迭代错误。
	return out, rows.Err()
}

// UsageStats 统计近 14 天问答用量与首字延迟（管理员看全库，成员仅看本人会话）。
func (s *Service) UsageStats(ctx context.Context, userID uuid.UUID, isAdmin bool) (UsageStats, error) {
	// 初始化统计结果对象并将 Daily 设为非 nil 空切片。
	var stats UsageStats
	stats.Daily = []UsageDay{}
	// 默认仅统计当前用户本人会话数据。
	cond := "c.user_id = $1"
	args := []any{userID}
	// 管理员查看全库统计，移除用户过滤条件及参数。
	if isAdmin {
		cond = "1=1"
		args = nil
	}
	// 拼接历史总量、平均首字耗时、拒答数及点踩数汇总 SQL。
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
	// 执行汇总查询并填充顶层统计字段。
	if err := s.rt.Pool().QueryRow(ctx, summarySQL, args...).Scan(
		&stats.Requests, &stats.PromptTokens, &stats.CompletionTokens,
		&stats.AvgTTFTMs, &stats.NoAnswerCount, &stats.DownvoteCount,
	); err != nil {
		return UsageStats{}, err
	}
	// 拼接近 14 天按自然日聚合的用量趋势 SQL。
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
	// 执行趋势查询。
	rows, err := s.rt.Pool().Query(ctx, dailySQL, args...)
	if err != nil {
		return UsageStats{}, err
	}
	// 函数退出前关闭游标释放连接。
	defer rows.Close()
	// 逐行扫描每日统计并追加到 Daily 列表。
	for rows.Next() {
		var d UsageDay
		if err := rows.Scan(&d.Day, &d.Requests, &d.PromptTokens, &d.CompletionTokens); err != nil {
			return UsageStats{}, err
		}
		stats.Daily = append(stats.Daily, d)
	}
	// 检查游标遍历过程中是否发生错误。
	if err := rows.Err(); err != nil {
		return UsageStats{}, err
	}
	// 按本地当日日期匹配并累计今日总 token 消耗。
	todayStr := time.Now().Format("2006-01-02")
	for _, d := range stats.Daily {
		if d.Day == todayStr {
			stats.TodayTokens += d.PromptTokens + d.CompletionTokens
		}
	}
	// 读取每日 Token 软上限环境变量。
	stats.DailyTokenCap = parseDailyTokenCap()
	// 今日消耗达到上限 80%（使用整数乘法避免浮点误差）时置位预警标志。
	if stats.DailyTokenCap > 0 && stats.TodayTokens*100 >= stats.DailyTokenCap*80 {
		stats.CapWarning = true
	}
	// 返回汇总与趋势统计结果。
	return stats, nil
}

// parseDailyTokenCap 从环境变量 AI_DAILY_TOKEN_CAP 解析每日 Token 软上限（未配置或非法值返回 0）。
func parseDailyTokenCap() int64 {
	// 读取并裁剪环境变量字符串。
	raw := strings.TrimSpace(os.Getenv("AI_DAILY_TOKEN_CAP"))
	// 未设置时返回 0 表示不设上限。
	if raw == "" {
		return 0
	}
	// 解析为十进制 64 位整数，失败或为负数时统一回退为 0。
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// Feedback 更新本人会话内消息的点赞/点踩反馈。
func (s *Service) Feedback(ctx context.Context, userID, messageID uuid.UUID, feedback, note string) error {
	// 仅允许 "up" 或 "down" 两种反馈枚举值。
	if feedback != "up" && feedback != "down" {
		return ErrInvalid
	}
	// 将空备注归一化为 nil 以写入 SQL NULL。
	var notePtr *string
	if trimmed := strings.TrimSpace(note); trimmed != "" {
		notePtr = &trimmed
	}
	// 关联 qa_conversations 限定仅能更新当前用户本人会话内的消息。
	tag, err := s.rt.Pool().Exec(ctx, `
		UPDATE qa_messages m
		SET feedback = $3, feedback_note = $4
		FROM qa_conversations c
		WHERE m.id = $1 AND m.conversation_id = c.id AND c.user_id = $2
	`, messageID, userID, feedback, notePtr)
	// 执行出错时返回底层错误。
	if err != nil {
		return err
	}
	// 未更新到行时视为消息不存在或无权访问。
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// BuildRAGPrompts 组装防幻觉系统提示与用户消息。
func BuildRAGPrompts(question string, citations []Citation, allowGeneralFallback bool) []llm.Message {
	return BuildRAGPromptsForLocale(question, citations, allowGeneralFallback, httpx.LocaleZH)
}

// BuildRAGPromptsForLocale 按请求语言组装防幻觉系统提示与用户消息。
func BuildRAGPromptsForLocale(question string, citations []Citation, allowGeneralFallback bool, locale string) []llm.Message {
	isEN := httpx.NormalizeLocale(locale) == httpx.LocaleEN
	// 无引用且显式开启通用知识补充时，走通用补充提示词分支并禁止伪造库内引用。
	if len(citations) == 0 && allowGeneralFallback {
		sys := "你是 SynapWiki 的技术知识库助手。当前知识库未检索到可靠记录，用户已显式开启「结合通用技术知识补充」。" +
			"请在回答开头明确标注【通用技术知识补充（非知识库记录）】，严禁伪造引用或谎称内容来自库内文档。保持代码块语言标注准确。"
		if isEN {
			sys = "You are the SynapWiki technical knowledge base assistant. No reliable records were found in the knowledge base, and the user explicitly enabled general technical knowledge fallback. " +
				"Start your answer with [General Technical Knowledge (Not from Knowledge Base)]. Never fabricate citations or claim the answer comes from internal docs. Keep code block language tags accurate."
		}
		return []llm.Message{
			{
				Role:    "system",
				Content: sys,
			},
			{Role: "user", Content: question},
		}
	}
	// 拼接带编号参考片段上下文并检测是否包含过期/废弃文档。
	var ctxBuf strings.Builder
	hasStale := false
	for _, c := range citations {
		// 任意参考片段存在过期警示时置位标记。
		if c.StaleWarning {
			hasStale = true
		}
		// 写入编号、标题、章节路径与摘要正文。
		fmt.Fprintf(&ctxBuf, "[%d] %s (%s)\n%s\n\n", c.Index, c.Title, c.HeadingPath, c.Snippet)
	}
	if isEN {
		staleRule := ""
		if hasStale {
			staleRule = " Some referenced documents are past their review cycle or marked deprecated; remind the user at the end to verify against current code and live configuration."
		}
		sys := "You are the SynapWiki technical knowledge base assistant. Answer strictly based on the numbered document excerpts below. " +
			"Cite sources inline with [1], [2] after key conclusions and steps. Never invent APIs, CLI flags, or configuration options absent from the excerpts. " +
			"If the excerpts are insufficient for a complete answer, explicitly call out what is missing. Output clean Markdown with language-tagged code blocks." + staleRule
		return []llm.Message{
			{Role: "system", Content: sys},
			{Role: "user", Content: fmt.Sprintf("Reference excerpts:\n%s\nUser question: %s", ctxBuf.String(), question)},
		}
	}
	// 存在过期参考文档时追加核实提醒要求。
	staleRule := ""
	if hasStale {
		staleRule = "部分参考文档已超过复审周期或已标记废弃，请在回答末尾提醒用户核实当前代码与线上配置。"
	}
	// 构造防幻觉系统提示词并组合用户问题消息。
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
	return BuildAssistPromptsForLocale(action, selection, contextMd, httpx.LocaleZH)
}

// BuildAssistPromptsForLocale 按请求语言组装划词 AI 辅助提示词。
func BuildAssistPromptsForLocale(action, selection, contextMd, locale string) ([]llm.Message, error) {
	isEN := httpx.NormalizeLocale(locale) == httpx.LocaleEN
	// 去除选中文本首尾空白并校验非空。
	sel := strings.TrimSpace(selection)
	if sel == "" {
		return nil, ErrInvalid
	}
	// 按操作类型映射对应场景的系统提示词；未知动作返回 ErrInvalid。
	var sys string
	switch action {
	case "polish":
		sys = "你是技术写作编辑。请润色用户选中的 Markdown 文本，提升清晰度与专业度，严格保留专有名词、代码块、命令与链接不被误改，直接输出润色后的 Markdown。"
		if isEN {
			sys = "You are a technical writing editor. Polish the selected Markdown for clarity and precision while preserving proper nouns, code blocks, commands, and links verbatim. Output only the polished Markdown."
		}
	case "explain_code":
		sys = "你是资深软件工程师。请简洁清晰地解释用户选中的代码或报错信息：说明核心逻辑、关键参数及潜在注意点，使用中文和规范 Markdown。"
		if isEN {
			sys = "You are a senior software engineer. Concisely explain the selected code or error message: core logic, key parameters, and potential pitfalls, using clear English and Markdown."
		}
	case "summarize":
		sys = "你是技术文档助手。请将用户选中的内容提炼为 3–5 条精简要点摘要，保留关键结论、错误码与指标。"
		if isEN {
			sys = "You are a technical documentation assistant. Distill the selected content into 3–5 concise bullet points, preserving key conclusions, error codes, and metrics."
		}
	case "to_faq":
		sys = "请将用户提供的排障日志或长文提炼为标准排障 FAQ Markdown（包含：现象/报错关键词、可能根因、排查命令、解决方案与预防建议）。"
		if isEN {
			sys = "Distill the provided troubleshooting log or text into a standard FAQ Markdown document (Symptom/Error keywords, Likely Root Causes, Diagnostic Commands, Resolution, Prevention)."
		}
	case "to_runbook":
		sys = "请将用户提供的排错记录或多条闪念整理为标准工程手册 Runbook / RFC Markdown（背景、前置条件、操作步骤、回滚预案与检查清单）。"
		if isEN {
			sys = "Organize the provided notes or debugging records into a standard Runbook / RFC Markdown document (Context, Prerequisites, Procedure, Rollback Plan, Checklist)."
		}
	case "translate_en":
		sys = "Translate the user's technical Markdown into clear, idiomatic English. Preserve code blocks, CLI flags, API identifiers, and proper nouns verbatim."
	case "translate_zh":
		sys = "请将用户提供的英文技术 Markdown 翻译为准确自然的简体中文，严格保留代码块、命令参数、接口标识与专有名词原文。"
	case "gen_code":
		sys = "你是资深多语言工程师。请依据用户需求生成可运行的简洁示例代码（带语言标注的 Markdown 代码块与关键注释），不要编造不存在的库 API。"
		if isEN {
			sys = "You are a senior polyglot engineer. Generate concise, runnable example code matching the request (language-tagged Markdown code blocks with brief comments). Do not invent nonexistent library APIs."
		}
	case "to_blog":
		sys = "请将内部技术笔记脱敏润色为一篇可公开发布的技术博客 Markdown（吸引人的标题、摘要、结构化小节与代码说明），移除任何内网域名/内部代号提示。"
		if isEN {
			sys = "Sanitize and polish these internal engineering notes into a publishable technical blog post in Markdown (engaging title, summary, structured sections, code walkthroughs). Remove any internal domains or codenames."
		}
	case "gen_roadmap":
		sys = "请根据用户给出的技术主题生成分阶段学习路线图 Markdown（按周/阶段拆分，标注难度：必学/进阶/实战/源码精读、建议学时与里程碑产出）。"
		if isEN {
			sys = "Generate a phased learning roadmap in Markdown for the given technical topic (broken into weeks/stages, labeled with difficulty: required / advanced / project / source code, estimated hours, and milestone deliverables)."
		}
	case "quiz":
		sys = "请根据用户选中的技术内容先给出 3 行知识点速览，再设计 3–5 道高质量技术自测题（覆盖原理、排障与边界），并在末尾用折叠格式附参考答案。"
		if isEN {
			sys = "Based on the selected technical content, start with a 3-line key-concept recap, then write 3–5 high-quality self-check questions (covering fundamentals, troubleshooting, and edge cases), with collapsible reference answers at the end."
		}
	case "review_report":
		sys = "请根据用户的学习打卡记录生成一份阶段成长复盘报告（累计投入主题、掌握亮点、薄弱项与下一阶段复习建议）。"
		if isEN {
			sys = "Generate a periodic learning retrospective report from the user's check-in records (topics invested in, mastery highlights, weak areas, and next-stage review recommendations)."
		}
	default:
		return nil, ErrInvalid
	}
	// 默认仅携带选中文本作为用户消息；若附带上下文则截断至前 2000 字节并前置拼接。
	user := sel
	if trimmed := strings.TrimSpace(contextMd); trimmed != "" {
		if len(trimmed) > 2000 {
			trimmed = trimmed[:2000]
		}
		if isEN {
			user = "Context:\n" + trimmed + "\n\nSelected content:\n" + sel
		} else {
			user = "上下文参考：\n" + trimmed + "\n\n选中内容：\n" + sel
		}
	}
	// 返回系统与用户双消息数组。
	return []llm.Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: user},
	}, nil
}

// getOwnedConversation 查询并校验目标会话是否归属于指定用户。
func (s *Service) getOwnedConversation(ctx context.Context, userID, convID uuid.UUID) (Conversation, error) {
	var c Conversation
	var rawScope []byte
	// 按会话 ID 与归属用户 ID 查询单条会话记录。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, COALESCE(title, '新对话'), scope_filter, mode, created_at
		FROM qa_conversations
		WHERE id = $1 AND user_id = $2
	`, convID, userID).Scan(&c.ID, &c.Title, &rawScope, &c.Mode, &c.CreatedAt)
	// 未查询到记录时统一映射为 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	// 其他数据库错误直接透传。
	if err != nil {
		return Conversation{}, err
	}
	// 反序列化会话默认检索范围 JSON。
	if len(rawScope) > 0 {
		_ = json.Unmarshal(rawScope, &c.ScopeFilter)
	}
	// 返回归属校验通过的会话结构体。
	return c, nil
}
