// synthesis.go 提供多步子查询拆解、权限隔离多路检索、全文精读与流式对比综述接口。
package qa

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/security"
)

// 深度综合流程的参数上限常量。
const (
	// maxSynthesisSubQueries 单次深度综合允许拆解的最大子查询数量。
	maxSynthesisSubQueries = 4
	// maxSynthesisDocs 深度综合最多精读的关联文档篇数。
	maxSynthesisDocs = 5
	// maxDocRunesForSynth 单篇文档正文送入提示词前保留的最大 Unicode 字符数。
	maxDocRunesForSynth = 4000
)

// SynthesisDoc 表示深度综合读取的完整可访问文档摘要。
type SynthesisDoc struct {
	// Index 引用序号（从 1 开始，对应综述正文的 [n] 引用标记）。
	Index int
	// DocID 文档唯一标识（UUID）。
	DocID uuid.UUID
	// SpaceSlug 文档所属空间的 slug 标识。
	SpaceSlug string
	// Title 文档标题。
	Title string
	// ContentMd 经长度截断后的文档正文 Markdown。
	ContentMd string
	// Stale 文档是否已标记废弃或超过复审日期。
	Stale bool
}

// ParseSubQueries 从 LLM 输出中提取 2~max 个去重子查询（JSON 数组或换行列表）；解析失败时回退原问题。
func ParseSubQueries(raw string, fallback string, max int) []string {
	// max 非正数时回退到默认子查询上限。
	if max <= 0 {
		max = maxSynthesisSubQueries
	}
	// 去除模型原始输出首尾空白。
	trimmed := strings.TrimSpace(raw)
	// 剥离可能的 ```json 代码围栏。
	if strings.HasPrefix(trimmed, "```") {
		// 跳过首行围栏标识。
		if idx := strings.Index(trimmed, "\n"); idx >= 0 {
			trimmed = trimmed[idx+1:]
		}
		// 截断末尾闭合围栏。
		if idx := strings.LastIndex(trimmed, "```"); idx >= 0 {
			trimmed = trimmed[:idx]
		}
		// 再次裁剪内部空白字符。
		trimmed = strings.TrimSpace(trimmed)
	}
	// 先尝试按 JSON 字符串数组解析候选子查询。
	candidates := []string{}
	if strings.HasPrefix(trimmed, "[") {
		_ = json.Unmarshal([]byte(trimmed), &candidates)
	}
	// JSON 解析无结果时回退为逐行解析无序/有序列表文本。
	if len(candidates) == 0 {
		for _, line := range strings.Split(trimmed, "\n") {
			// 剥离前导列表符号、序号与外层双引号。
			l := strings.TrimSpace(line)
			l = strings.TrimLeft(l, "-*•0123456789.)、 ")
			l = strings.Trim(l, `"`)
			// 仅收集非空行作为候选查询。
			if l != "" {
				candidates = append(candidates, l)
			}
		}
	}
	// 大小写不敏感去重并按长度与数量上限过滤。
	seen := map[string]bool{}
	out := []string{}
	// add 负责校验单条子查询长度、去重并追加至输出切片。
	add := func(q string) {
		c := strings.TrimSpace(q)
		// 丢弃空串及长度不在 [2, 160] Unicode 字符范围内的条目。
		if c == "" || len([]rune(c)) < 2 || len([]rune(c)) > 160 {
			return
		}
		k := strings.ToLower(c)
		// 跳过重复项或在达到 max 上限时提前返回。
		if seen[k] || len(out) >= max {
			return
		}
		seen[k] = true
		out = append(out, c)
	}
	// 逐个校验并收录候选子查询。
	for _, c := range candidates {
		add(c)
	}
	// 若无有效子查询，则回退使用原问题。
	if len(out) == 0 {
		add(fallback)
	}
	return out
}

// BuildSynthesisPrompts 组装多篇文档对比分析与综述提示词（强制严格引用 [n]）。
func BuildSynthesisPrompts(question string, docs []SynthesisDoc) []llm.Message {
	return BuildSynthesisPromptsForLocale(question, docs, httpx.LocaleZH)
}

// BuildSynthesisPromptsForLocale 按请求语言组装多篇文档对比分析与综述提示词。
func BuildSynthesisPromptsForLocale(question string, docs []SynthesisDoc, locale string) []llm.Message {
	isEN := httpx.NormalizeLocale(locale) == httpx.LocaleEN
	// 使用 Builder 拼装研究问题与多篇文档完整正文。
	var b strings.Builder
	if isEN {
		b.WriteString("User research question:\n")
		b.WriteString(strings.TrimSpace(question))
		b.WriteString("\n\nFull authorized reference documents retrieved from the knowledge base:\n")
		for _, d := range docs {
			staleTag := ""
			if d.Stale {
				staleTag = " [Note: stale or deprecated]"
			}
			fmt.Fprintf(&b, "\n=== [%d] %s%s ===\n%s\n", d.Index, d.Title, staleTag, d.ContentMd)
		}
		b.WriteString("\nProduce a structured deep synthesis based solely on the sources above:\n1. Executive summary (2–4 sentences).\n2. A Markdown comparison table of key approaches/trade-offs (when sources allow).\n3. Point-by-point details and trade-offs with inline citations like [1], [2] after each factual claim.\n4. Explicitly note missing information or stale/deprecated risks (if any).\nNever invent parameters, APIs, or conclusions outside the sources.")
		return []llm.Message{
			{
				Role:    "system",
				Content: "You are the SynapWiki deep technical synthesis assistant. Decompose, compare, summarize, and cite strictly from the provided knowledge base documents; never fabricate facts.",
			},
			{
				Role:    "user",
				Content: b.String(),
			},
		}
	}
	b.WriteString("用户研究问题：\n")
	b.WriteString(strings.TrimSpace(question))
	b.WriteString("\n\n以下是从知识库严格按权限检索并读取的完整参考文档：\n")
	// 逐篇写入带编号、标题、过期警示及正文内容的分隔块。
	for _, d := range docs {
		staleTag := ""
		if d.Stale {
			staleTag = " [注意：该文档已过期或已废弃]"
		}
		fmt.Fprintf(&b, "\n=== [%d] %s%s ===\n%s\n", d.Index, d.Title, staleTag, d.ContentMd)
	}
	// 追加结构化综述格式与严禁幻觉约束指令。
	b.WriteString("\n请基于以上资料输出结构化深度综述：\n1. 核心结论摘要（2~4 句）。\n2. 使用 Markdown 对比表格总结关键方案/维度差异（若资料足够）。\n3. 分点论述细节与权衡，每个事实断言末尾标注对应引用编号如 [1]、[2]。\n4. 明确指出当前资料中尚缺失的信息或已过期风险（若有）。\n严禁编造资料外参数、接口或结论。")
	// 返回系统角色约束与用户正文消息数组。
	return []llm.Message{
		{
			Role:    "system",
			Content: "你是 SynapWiki 的深度技术综合分析助手。你只能依据用户提供的多篇知识库原文进行拆解、对比、归纳与引用，禁止虚构事实。",
		},
		{
			Role:    "user",
			Content: b.String(),
		},
	}
}

// truncateRunes 按 Unicode 字符数截断长文本并附加截断提示尾注。
func truncateRunes(s string, max int) string {
	return truncateRunesForLocale(s, max, httpx.LocaleZH)
}

// truncateRunesForLocale 按 Unicode 字符数截断长文本，并按语言附加截断提示尾注。
func truncateRunesForLocale(s string, max int, locale string) string {
	// 转换为 rune 切片以避免截断多字节 UTF-8 字符。
	r := []rune(s)
	// 未超限时原样返回。
	if len(r) <= max {
		return s
	}
	if httpx.NormalizeLocale(locale) == httpx.LocaleEN {
		return string(r[:max]) + "\n… (truncated to fit context length)"
	}
	// 截取前 max 个字符并附加长度控制说明。
	return string(r[:max]) + "\n…（内容已截断以控制上下文长度）"
}

// DeepSynthesis 执行多步子查询拆解 -> 逐子查询权限检索 -> 读取完整文档 -> SSE 流式对比综述（citations 包装为 items，delta 字段为 text）。
func (h *Handler) DeepSynthesis(w http.ResponseWriter, r *http.Request) {
	// 确认当前 ResponseWriter 支持 Flush 以推送 SSE 事件。
	flusher, ok := w.(http.Flusher)
	if !ok {
		httpx.Error(w, r, http.StatusInternalServerError, "STREAM_UNSUPPORTED", "当前连接不支持流式输出")
		return
	}
	// 定义深度综合请求体结构。
	var in struct {
		// Question 待研究与对比综合的用户问题。
		Question string `json:"question"`
		// Scope 检索范围过滤条件。
		Scope retriever.ScopeFilter `json:"scope_filter"`
		// Mode 检索模式；为空时默认使用 "hybrid"。
		Mode string `json:"mode"`
	}
	// 解析 JSON 请求体并校验问题文本非空。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Question) == "" {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_QUESTION", "请输入需要深度综合的问题")
		return
	}
	// 提取裁剪后的问题与当前登录用户。
	question := strings.TrimSpace(in.Question)
	user, _ := middleware.UserFrom(r.Context())

	// 读取系统默认 Chat 对话模型配置，未配置时直接返回 400。
	chatModel, hasChat, err := h.svc.models.DefaultChat(r.Context())
	if err != nil || !hasChat {
		httpx.Error(w, r, http.StatusBadRequest, "NO_CHAT_MODEL", "尚未配置默认 Chat 对话模型")
		return
	}

	// 设置 SSE 响应头并禁用反向代理缓冲。
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// 捕获请求上下文并推送拆解子查询阶段事件。
	ctx := r.Context()
	locale := httpx.ResolveLocale(r)
	isEN := locale == httpx.LocaleEN
	lbl := func(zh, en string) string {
		if isEN {
			return en
		}
		return zh
	}
	writeSSE(w, flusher, "stage", map[string]any{"stage": "decompose", "label": lbl("正在拆解子查询…", "Decomposing sub-queries…")})

	// 步骤 1：拆解子查询（失败或超时优雅回退为原问题）。
	subQueries := []string{question}
	decompSys := lbl(
		"请将用户技术问题拆解为 2 到 4 个用于知识库检索的简洁子查询，仅返回 JSON 字符串数组，不要输出任何额外解释。",
		"Decompose the user's technical question into 2 to 4 concise knowledge base search sub-queries. Return only a JSON array of strings with no extra explanation.",
	)
	decompMsgs := []llm.Message{
		{Role: "system", Content: decompSys},
		{Role: "user", Content: question},
	}
	// 收集模型输出并解析去重后的子查询列表（上限 512 token）。
	var decompBuf strings.Builder
	if _, dErr := h.svc.llmCli.ChatStream(ctx, chatModel.Endpoint, decompMsgs, 512, func(delta string) error {
		decompBuf.WriteString(delta)
		return nil
	}); dErr == nil && strings.TrimSpace(decompBuf.String()) != "" {
		subQueries = ParseSubQueries(decompBuf.String(), question, maxSynthesisSubQueries)
	}
	// 推送最终采用的子查询列表事件。
	writeSSE(w, flusher, "subqueries", map[string]any{"queries": subQueries})

	// 步骤 2：逐子查询执行权限隔离检索并聚合 Top-N 文档。
	writeSSE(w, flusher, "stage", map[string]any{"stage": "retrieve", "label": lbl("正在多路权限隔离检索…", "Running permission-isolated retrieval…")})
	// 未指定检索模式时默认采用混合检索。
	mode := in.Mode
	if mode == "" {
		mode = "hybrid"
	}
	// docCandidate 保存某文档目前得分最高的命中分块。
	type docCandidate struct {
		// hit 该文档对应的最高分检索命中分块。
		hit retriever.ChunkHit
	}
	// 维护文档最优分块映射、首次出现顺序以及用于脱敏判断的全量命中集合。
	docMap := map[uuid.UUID]docCandidate{}
	docOrder := []uuid.UUID{}
	allHits := []retriever.ChunkHit{}
	// 依次执行每个子查询（单路失败跳过以保留其他子查询结果）。
	for _, sq := range subQueries {
		sr, sErr := h.svc.retriever.Search(ctx, user.ID, retriever.SearchInput{
			Query:        sq,
			SpaceIDs:     in.Scope.SpaceIDs,
			DocumentID:   in.Scope.DocumentID,
			PersonalOnly: in.Scope.PersonalOnly,
			DocTypes:     in.Scope.DocTypes,
			Tags:         in.Scope.Tags,
			Mode:         mode,
			Limit:        6,
		})
		if sErr != nil {
			continue
		}
		// 过滤低于默认置信度阈值的候选分块并按文档去重保留最高分分块。
		for _, it := range retriever.FilterCandidates(sr.Items, sr.Trace.UsedReranker, retriever.DefaultMinConfidence) {
			allHits = append(allHits, it)
			if existing, exists := docMap[it.DocumentID]; !exists || it.FinalScore > existing.hit.FinalScore {
				if !exists {
					docOrder = append(docOrder, it.DocumentID)
				}
				docMap[it.DocumentID] = docCandidate{hit: it}
			}
		}
	}

	// 无满足阈值的文档时直接推送空引用、说明文本与结束事件。
	if len(docOrder) == 0 {
		writeSSE(w, flusher, "citations", map[string]any{"items": []Citation{}})
		writeSSE(w, flusher, "delta", map[string]any{"text": lbl("当前权限范围内未检索到足够的相关文档支撑深度综合。请尝试放宽范围或补充相关技术文档。", "Not enough relevant documents were found within your authorized scope for deep synthesis. Try broadening the scope or adding technical docs.")})
		writeSSE(w, flusher, "done", map[string]any{"doc_count": 0, "redacted_count": 0})
		return
	}
	// 限制进入全文精读的文档上限。
	if len(docOrder) > maxSynthesisDocs {
		docOrder = docOrder[:maxSynthesisDocs]
	}

	// 步骤 3：严格按权限读取完整文档正文。
	readLabel := fmt.Sprintf("正在精读 %d 篇关联文档…", len(docOrder))
	if isEN {
		readLabel = fmt.Sprintf("Reading %d relevant documents…", len(docOrder))
	}
	writeSSE(w, flusher, "stage", map[string]any{"stage": "read", "label": readLabel})
	// 预分配精读文档与引用卡片切片。
	synthDocs := make([]SynthesisDoc, 0, len(docOrder))
	citations := make([]Citation, 0, len(docOrder))
	// 二次按空间与文档可见性权限校验，仅读取未软删且未排除 AI 的文档全文及过期标识。
	rows, err := h.svc.rt.Pool().Query(ctx, `
		WITH accessible_spaces AS (
			SELECT sp.id, sp.slug, sp.space_type, sp.visibility, sp.owner_id, (sm.user_id IS NOT NULL) AS is_member
			FROM spaces sp
			LEFT JOIN space_members sm ON sm.space_id = sp.id AND sm.user_id = $1
			WHERE (sp.space_type = 'personal' AND sp.owner_id = $1)
			   OR (sp.space_type = 'team' AND (sm.user_id IS NOT NULL OR sp.visibility IN ('internal', 'public')))
		)
		SELECT d.id, a.slug, d.title, d.content_md,
		       (d.status = 'deprecated' OR (d.next_review_at IS NOT NULL AND d.next_review_at < now())) AS is_stale
		FROM documents d
		JOIN accessible_spaces a ON a.id = d.space_id
		WHERE d.id = ANY($2::uuid[]) AND d.deleted_at IS NULL AND d.exclude_from_ai = false
		  AND (a.space_type = 'personal' OR COALESCE(d.visibility, a.visibility) <> 'private' OR d.owner_id = $1 OR a.is_member)
	`, user.ID, docOrder)
	// 数据库查询失败时记录日志并推送 SSE error 事件。
	if err != nil {
		slog.Error("deep synthesis load docs failed", "request_id", httpx.RequestIDFrom(r), "err", err)
		writeSSE(w, flusher, "error", map[string]any{"code": "INTERNAL", "message": lbl("读取关联文档失败", "Failed to load relevant documents.")})
		return
	}
	// 函数退出前关闭游标释放连接。
	defer rows.Close()
	// 将查询到的文档正文截断后按 DocID 暂存。
	loaded := map[uuid.UUID]SynthesisDoc{}
	for rows.Next() {
		var sd SynthesisDoc
		// 扫描成功时裁剪首尾空白并按 rune 上限截断正文。
		if rows.Scan(&sd.DocID, &sd.SpaceSlug, &sd.Title, &sd.ContentMd, &sd.Stale) == nil {
			sd.ContentMd = truncateRunesForLocale(strings.TrimSpace(sd.ContentMd), maxDocRunesForSynth, locale)
			loaded[sd.DocID] = sd
		}
	}
	// 按 docOrder 顺序编号并同步构建引用卡片列表（跳过二次鉴权被过滤掉的文档）。
	for _, did := range docOrder {
		sd, ok := loaded[did]
		if !ok {
			continue
		}
		sd.Index = len(synthDocs) + 1
		synthDocs = append(synthDocs, sd)
		cand := docMap[did].hit
		citations = append(citations, Citation{
			Index:        sd.Index,
			DocID:        sd.DocID.String(),
			SpaceSlug:    sd.SpaceSlug,
			Title:        sd.Title,
			HeadingPath:  cand.HeadingPath,
			Snippet:      cand.Snippet,
			Score:        cand.FinalScore,
			StaleWarning: sd.Stale,
		})
	}
	// 推送引用卡片事件（包装在 items 字段中）。
	writeSSE(w, flusher, "citations", map[string]any{"items": citations})

	// 步骤 4：脱敏并流式输出对比综述。
	writeSSE(w, flusher, "stage", map[string]any{"stage": "synthesize", "label": lbl("正在生成对比综述…", "Generating comparative synthesis…")})
	// 组装多文档对比综述提示词。
	msgs := BuildSynthesisPromptsForLocale(question, synthDocs, locale)
	// 非本地模型且命中空间云端脱敏策略时执行敏感信息脱敏。
	redactedCount := 0
	if !chatModel.Endpoint.IsLocal && h.shouldRedactCloud(r, allHits, in.Scope) {
		msgs, redactedCount = security.RedactMessages(msgs)
	}
	// 初始化计时起点与首字响应耗时（毫秒）。
	start := time.Now()
	var ttftMs int64
	// 调用 LLM 流式接口（最大输出 4096 token）并将增量写入 SSE delta.text 字段。
	usage, sErr := h.svc.llmCli.ChatStream(ctx, chatModel.Endpoint, msgs, 4096, func(delta string) error {
		// 首次收到非空增量时记录首字耗时。
		if ttftMs == 0 && delta != "" {
			ttftMs = time.Since(start).Milliseconds()
		}
		writeSSE(w, flusher, "delta", map[string]any{"text": delta})
		return nil
	})
	// 处理流式错误：客户端已断开则静默退出，否则映射错误码并推送 error 事件。
	if sErr != nil {
		if ctx.Err() != nil {
			return
		}
		code, msg := streamErrorPayloadForLocale(sErr, lbl("深度综合生成失败", "Deep synthesis generation failed."), locale)
		writeSSE(w, flusher, "error", map[string]any{"code": code, "message": msg})
		return
	}
	// 推送结束事件并汇总文档数、子查询数、脱敏计数、token 用量与首字耗时。
	writeSSE(w, flusher, "done", map[string]any{
		"doc_count":         len(synthDocs),
		"subquery_count":    len(subQueries),
		"redacted_count":    redactedCount,
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"ttft_ms":           ttftMs,
	})
}
