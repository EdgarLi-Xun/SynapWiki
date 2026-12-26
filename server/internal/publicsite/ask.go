// ask.go 实现公开分享页的匿名 AI 问答接口、限流熔断校验及基于关键词的相关片段检索。

package publicsite

import (
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/rag/chunker"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/share"
)

// defaultPublicDailyTokenCap 定义未配置或配置无效时公开站匿名问答的默认每日 Token 上限。
const defaultPublicDailyTokenCap int64 = 100000

// parsePublicDailyTokenCap 从环境变量 AI_PUBLIC_DAILY_TOKEN_CAP 解析每日 Token 熔断阈值。
func parsePublicDailyTokenCap() int64 {
	// 读取并去除环境变量首尾空白。
	raw := strings.TrimSpace(os.Getenv("AI_PUBLIC_DAILY_TOKEN_CAP"))
	// 未设置时回退到默认上限。
	if raw == "" {
		return defaultPublicDailyTokenCap
	}
	// 将配置字符串解析为十进制 int64。
	n, err := strconv.ParseInt(raw, 10, 64)
	// 解析失败或为负数时视为无效配置，回退默认值。
	if err != nil || n < 0 {
		return defaultPublicDailyTokenCap
	}
	// 返回有效的每日 Token 上限（0 表示由守卫器按自身语义处理）。
	return n
}

// scoredSnippet 表示按关键词匹配得分排序后的候选文档片段，用于向大模型提供上下文并返回引用列表。
type scoredSnippet struct {
	// Title 为文档标题。
	Title string `json:"title"`
	// Slug 为文档在所属空间内的唯一路径别名。
	Slug string `json:"slug"`
	// Excerpt 为去除 frontmatter 并按字符数截断后的正文摘要。
	Excerpt string `json:"excerpt"`
	// Score 为关键词相关性得分，仅用于内部排序，不序列化给前端。
	Score float64 `json:"-"`
}

// selectRelevantSnippets 根据用户问题对候选公开文档打分，并按得分降序返回最多 limit 条片段。
func selectRelevantSnippets(question string, docs []publicDoc, limit int) []scoredSnippet {
	// 初始化长度至少为 2 个字符的查询词列表。
	terms := []string{}
	// 将问题转为小写并按空白分词提取有效检索词。
	for _, tok := range strings.Fields(strings.ToLower(question)) {
		// 再次去除单个词元的首尾空白。
		tok = strings.TrimSpace(tok)
		// 过滤掉单字符词元以降低噪声匹配（按 Unicode 码点计数兼容中文）。
		if len([]rune(tok)) >= 2 {
			terms = append(terms, tok)
		}
	}
	// 预分配命中片段切片，容量设为候选文档总数。
	hits := make([]scoredSnippet, 0, len(docs))
	// 遍历所有候选文档计算匹配得分与摘要。
	for _, d := range docs {
		// 剥离 Markdown frontmatter，仅对正文和标题参与检索与摘要。
		_, _, body := chunker.ParseFrontmatter(d.ContentMd)
		// 将标题和正文拼接并转为小写以便不区分大小写统计出现次数。
		lower := strings.ToLower(d.Title + "\n" + body)
		// 初始化当前文档相关性得分。
		score := 0.0
		// 逐词累计正文与标题中的命中分数。
		for _, t := range terms {
			// 每次命中加 1 分。
			score += float64(strings.Count(lower, t))
			// 标题命中额外加 2 分以提升标题相关性权重。
			if strings.Contains(strings.ToLower(d.Title), t) {
				score += 2.0
			}
		}
		// 若未提取出有效关键词且仅有一篇文档（如单文档分享），赋予基础分确保可作答。
		if len(terms) == 0 && len(docs) == 1 {
			score = 1.0
		}
		// 多文档场景下未命中任何关键词的文档直接跳过。
		if score <= 0 && len(docs) > 1 {
			continue
		}
		// 去除正文首尾空白作为摘要初稿。
		excerpt := strings.TrimSpace(body)
		// 按 Unicode 码点切分以安全截断多字节字符。
		runes := []rune(excerpt)
		// 摘要超过 900 个字符时截断并追加省略号以控制上下文体积。
		if len(runes) > 900 {
			excerpt = string(runes[:900]) + "…"
		}
		// 将当前命中片段加入结果列表。
		hits = append(hits, scoredSnippet{Title: d.Title, Slug: d.Slug, Excerpt: excerpt, Score: score})
	}
	// 按得分从高到低排序。
	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	// 若指定了正数上限且命中数量超出，则截取前 limit 条。
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	// 返回排序及截断后的相关片段。
	return hits
}

// AskPublicShare 提供受 IP 限流 + 每日 Token 熔断保护的分享页匿名问答（仅限 share_links.allow_ai_qa = true 且严格限定分享目标）。
func (h *Handler) AskPublicShare(w http.ResponseWriter, r *http.Request) {
	// 根据请求语言偏好加载对应的本地化文案与提示词。
	texts := getPublicTexts(resolvePublicLocale(r))
	// 若启用了基于客户端 IP 的限流器，则先行校验请求频率。
	if h.askLimiter != nil {
		// 判断当前客户端 IP 是否允许继续访问，否则返回需等待的秒数。
		if allowed, retry := h.askLimiter.Allow(middleware.ClientIP(r)); !allowed {
			// 通过 Retry-After 响应头告知客户端重试间隔。
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			// 返回 429 限流错误。
			httpx.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", texts.ErrRateLimited)
			return
		}
	}
	// 若启用了每日 Token 熔断守卫且额度已耗尽，则返回 429 错误。
	if h.tokenGuard != nil && !h.tokenGuard.Allow() {
		httpx.Error(w, r, http.StatusTooManyRequests, "DAILY_TOKEN_CAP", texts.ErrDailyTokenCap)
		return
	}
	// 若未注入模型配置服务，返回 503 表示 AI 能力不可用。
	if h.models == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "AI_UNAVAILABLE", texts.ErrAIUnavailable)
		return
	}

	// 从路由参数中提取分享令牌。
	token := chi.URLParam(r, "token")
	// 声明用于接收 share_links 查询结果的字段变量。
	var (
		targetType string     // 分享目标类型（如 document 或 space）。
		targetID   uuid.UUID  // 分享目标对象主键 UUID。
		passHash   *string    // 访问密码哈希；为空或 nil 表示免密访问。
		allowAIQA  bool       // 是否允许在分享页使用匿名 AI 问答。
		expiresAt  *time.Time // 分享过期时间；nil 表示永不过期。
		revokedAt  *time.Time // 分享撤销时间；非 nil 表示已失效。
	)
	// 按令牌查询分享链接元信息与权限开关。
	err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT target_type, target_id, password_hash, allow_ai_qa, expires_at, revoked_at
		FROM share_links WHERE token = $1
	`, token).Scan(&targetType, &targetID, &passHash, &allowAIQA, &expiresAt, &revokedAt)
	// 查询失败、已撤销或已过期时统一返回 404，避免泄露链接存在性。
	if err != nil || revokedAt != nil || (expiresAt != nil && expiresAt.Before(time.Now())) {
		httpx.Error(w, r, http.StatusNotFound, "SHARE_NOT_FOUND", texts.ErrShareNotFound)
		return
	}
	// 分享链接未开启 AI 问答开关时返回 403。
	if !allowAIQA {
		httpx.Error(w, r, http.StatusForbidden, "AI_QA_DISABLED", texts.ErrAIQADisabled)
		return
	}
	// 若分享链接设置了访问密码，则校验调用方是否持有有效分享会话凭证。
	if passHash != nil && *passHash != "" {
		// 优先从自定义请求头读取会话令牌。
		session := r.Header.Get("X-Share-Session")
		// 请求头缺失时回退到按令牌前 8 位命名的 Cookie。
		if session == "" {
			// 读取 Cookie 并忽略缺失错误。
			if c, cErr := r.Cookie("sw_share_" + token[:min(len(token), 8)]); cErr == nil {
				session = c.Value
			}
		}
		// 校验会话签名与目标令牌是否匹配，失败返回 401。
		if !share.VerifyShareSession(h.cfg.JWTSecret, token, session) {
			httpx.Error(w, r, http.StatusUnauthorized, "SHARE_AUTH_REQUIRED", texts.ErrShareAuthReq)
			return
		}
	}

	// 定义问答请求体结构。
	var in struct {
		// Question 为用户提交的自然语言问题文本。
		Question string `json:"question"`
	}
	// 限制请求体最大 32 KiB 并反序列化 JSON 参数。
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", texts.ErrInvalidJSON)
		return
	}
	// 去除问题首尾空白用于校验。
	q := strings.TrimSpace(in.Question)
	// 问题为空或超过 500 个 Unicode 字符时拒绝处理。
	if q == "" || len([]rune(q)) > 500 {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_QUESTION", texts.ErrInvalidQuestion)
		return
	}

	// 严格限定仅加载该分享目标内的文档，禁止越权扩散。
	docs := []publicDoc{}
	// 单文档分享分支：仅查询未删除且非文件夹的目标文档。
	if targetType == "document" {
		var d publicDoc
		// 查询目标文档详情，成功则加入候选切片。
		if err := h.rt.Pool().QueryRow(r.Context(), `
			SELECT id, slug, title, doc_type, content_md, published_at
			FROM documents WHERE id = $1 AND deleted_at IS NULL AND is_folder = false
		`, targetID).Scan(&d.ID, &d.Slug, &d.Title, &d.DocType, &d.ContentMd, &d.PublishedAt); err == nil {
			docs = append(docs, d)
		}
	} else if targetType == "space" {
		// 空间分享分支：仅加载该空间内已发布的非文件夹文档，按更新时间倒序限制最多 80 篇。
		if rows, err := h.rt.Pool().Query(r.Context(), `
			SELECT id, slug, title, doc_type, content_md, published_at
			FROM documents
			WHERE space_id = $1 AND deleted_at IS NULL AND is_folder = false AND status = 'published'
			ORDER BY updated_at DESC LIMIT 80
		`, targetID); err == nil {
			// 函数退出前关闭数据库游标释放连接。
			defer rows.Close()
			// 逐行扫描并收集有效文档记录。
			for rows.Next() {
				var d publicDoc
				// 扫描单行字段，成功则追加到候选文档列表。
				if err := rows.Scan(&d.ID, &d.Slug, &d.Title, &d.DocType, &d.ContentMd, &d.PublishedAt); err == nil {
					docs = append(docs, d)
				}
			}
		}
	}

	// 从候选文档中选出最多 4 个最相关的片段作为问答上下文。
	snippets := selectRelevantSnippets(q, docs, 4)
	// 未命中任何相关片段时直接返回无答案响应，避免模型幻觉和无效调用。
	if len(snippets) == 0 {
		httpx.Data(w, http.StatusOK, map[string]any{
			"answer":         texts.NoAnswerText,
			"citations":      []scoredSnippet{},
			"is_no_answer":   true,
			"redacted_count": 0,
		})
		return
	}

	// 解析系统当前配置的默认对话模型。
	resolved, ok, err := h.models.DefaultChat(r.Context())
	// 查询出错或未配置默认对话模型时返回 503。
	if err != nil || !ok {
		httpx.Error(w, r, http.StatusServiceUnavailable, "NO_CHAT_MODEL", texts.ErrNoChatModel)
		return
	}

	// 使用 strings.Builder 拼接带编号的参考资料上下文。
	var ctxBuf strings.Builder
	// 按顺序将每条命中片段格式化为 "[序号] 标题\n摘要\n\n"。
	for i, sn := range snippets {
		ctxBuf.WriteString("[")
		ctxBuf.WriteString(strconv.Itoa(i + 1))
		ctxBuf.WriteString("] ")
		ctxBuf.WriteString(sn.Title)
		ctxBuf.WriteString("\n")
		ctxBuf.WriteString(sn.Excerpt)
		ctxBuf.WriteString("\n\n")
	}
	// 构造发送给大模型的系统提示词与用户问题消息列表。
	msgs := []llm.Message{
		{
			Role:    "system",
			Content: texts.SystemPrompt,
		},
		{Role: "user", Content: texts.UserRefPrefix + ctxBuf.String() + texts.UserQuestionPrefix + q},
	}
	// 记录被脱敏处理的敏感信息条数。
	redactedCount := 0
	// 若目标模型端点非本地部署，则在出网前对消息执行敏感信息脱敏。
	if !resolved.Endpoint.IsLocal {
		msgs, redactedCount = security.RedactMessages(msgs)
	}

	// 初始化回答缓冲区收集流式输出文本。
	var ans strings.Builder
	// 创建超时时间为 30 秒的大模型客户端。
	cli := llm.NewClient(30 * time.Second)
	// 调用流式对话接口，最大输出 4096 Token，将每个增量片段追加至 ans。
	usage, err := cli.ChatStream(r.Context(), resolved.Endpoint, msgs, 4096, func(delta string) error {
		ans.WriteString(delta)
		return nil
	})
	// 大模型调用失败时返回 502 网关错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadGateway, "LLM_FAILED", texts.ErrLLMFailed)
		return
	}
	// 汇总上游返回的输入与输出 Token 消耗量。
	used := int64(usage.PromptTokens + usage.CompletionTokens)
	// 若上游未返回有效用量统计，则按字节长度除以 3 进行粗略估算。
	if used <= 0 {
		used = int64((len(ctxBuf.String()) + len(q) + ans.Len()) / 3)
	}
	// 将本次消耗记入每日 Token 熔断守卫器。
	if h.tokenGuard != nil {
		h.tokenGuard.Record(used)
	}
	// 返回最终回答文本、引用片段列表、命中状态及脱敏计数。
	httpx.Data(w, http.StatusOK, map[string]any{
		"answer":         ans.String(),
		"citations":      snippets,
		"is_no_answer":   false,
		"redacted_count": redactedCount,
	})
}
