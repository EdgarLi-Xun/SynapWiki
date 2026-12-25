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

const defaultPublicDailyTokenCap int64 = 100000

func parsePublicDailyTokenCap() int64 {
	raw := strings.TrimSpace(os.Getenv("AI_PUBLIC_DAILY_TOKEN_CAP"))
	if raw == "" {
		return defaultPublicDailyTokenCap
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return defaultPublicDailyTokenCap
	}
	return n
}

type scoredSnippet struct {
	Title   string  `json:"title"`
	Slug    string  `json:"slug"`
	Excerpt string  `json:"excerpt"`
	Score   float64 `json:"-"`
}

func selectRelevantSnippets(question string, docs []publicDoc, limit int) []scoredSnippet {
	terms := []string{}
	for _, tok := range strings.Fields(strings.ToLower(question)) {
		tok = strings.TrimSpace(tok)
		if len([]rune(tok)) >= 2 {
			terms = append(terms, tok)
		}
	}
	hits := make([]scoredSnippet, 0, len(docs))
	for _, d := range docs {
		_, _, body := chunker.ParseFrontmatter(d.ContentMd)
		lower := strings.ToLower(d.Title + "\n" + body)
		score := 0.0
		for _, t := range terms {
			score += float64(strings.Count(lower, t))
			if strings.Contains(strings.ToLower(d.Title), t) {
				score += 2.0
			}
		}
		if len(terms) == 0 && len(docs) == 1 {
			score = 1.0
		}
		if score <= 0 && len(docs) > 1 {
			continue
		}
		excerpt := strings.TrimSpace(body)
		runes := []rune(excerpt)
		if len(runes) > 900 {
			excerpt = string(runes[:900]) + "…"
		}
		hits = append(hits, scoredSnippet{Title: d.Title, Slug: d.Slug, Excerpt: excerpt, Score: score})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// AskPublicShare 提供受 IP 限流 + 每日 Token 熔断保护的分享页匿名问答（仅限 share_links.allow_ai_qa = true 且严格限定分享目标）。
func (h *Handler) AskPublicShare(w http.ResponseWriter, r *http.Request) {
	if h.askLimiter != nil {
		if allowed, retry := h.askLimiter.Allow(middleware.ClientIP(r)); !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			httpx.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "提问过于频繁，请稍后再试")
			return
		}
	}
	if h.tokenGuard != nil && !h.tokenGuard.Allow() {
		httpx.Error(w, r, http.StatusTooManyRequests, "DAILY_TOKEN_CAP", "匿名 AI 问答今日额度已耗尽，请明日再试")
		return
	}
	if h.models == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "AI_UNAVAILABLE", "当前实例未启用问答模型")
		return
	}

	token := chi.URLParam(r, "token")
	var (
		targetType string
		targetID   uuid.UUID
		passHash   *string
		allowAIQA  bool
		expiresAt  *time.Time
		revokedAt  *time.Time
	)
	err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT target_type, target_id, password_hash, allow_ai_qa, expires_at, revoked_at
		FROM share_links WHERE token = $1
	`, token).Scan(&targetType, &targetID, &passHash, &allowAIQA, &expiresAt, &revokedAt)
	if err != nil || revokedAt != nil || (expiresAt != nil && expiresAt.Before(time.Now())) {
		httpx.Error(w, r, http.StatusNotFound, "SHARE_NOT_FOUND", "分享链接不存在或已失效")
		return
	}
	if !allowAIQA {
		httpx.Error(w, r, http.StatusForbidden, "AI_QA_DISABLED", "该分享链接未开启匿名 AI 问答")
		return
	}
	if passHash != nil && *passHash != "" {
		session := r.Header.Get("X-Share-Session")
		if session == "" {
			if c, cErr := r.Cookie("sw_share_" + token[:min(len(token), 8)]); cErr == nil {
				session = c.Value
			}
		}
		if !share.VerifyShareSession(h.cfg.JWTSecret, token, session) {
			httpx.Error(w, r, http.StatusUnauthorized, "SHARE_AUTH_REQUIRED", "请先验证访问密码")
			return
		}
	}

	var in struct {
		Question string `json:"question"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	q := strings.TrimSpace(in.Question)
	if q == "" || len([]rune(q)) > 500 {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_QUESTION", "问题长度须在 1–500 字之间")
		return
	}

	// 严格限定仅加载该分享目标内的文档，禁止越权扩散。
	docs := []publicDoc{}
	if targetType == "document" {
		var d publicDoc
		if err := h.rt.Pool().QueryRow(r.Context(), `
			SELECT id, slug, title, doc_type, content_md, published_at
			FROM documents WHERE id = $1 AND deleted_at IS NULL AND is_folder = false
		`, targetID).Scan(&d.ID, &d.Slug, &d.Title, &d.DocType, &d.ContentMd, &d.PublishedAt); err == nil {
			docs = append(docs, d)
		}
	} else if targetType == "space" {
		if rows, err := h.rt.Pool().Query(r.Context(), `
			SELECT id, slug, title, doc_type, content_md, published_at
			FROM documents
			WHERE space_id = $1 AND deleted_at IS NULL AND is_folder = false AND status = 'published'
			ORDER BY updated_at DESC LIMIT 80
		`, targetID); err == nil {
			defer rows.Close()
			for rows.Next() {
				var d publicDoc
				if err := rows.Scan(&d.ID, &d.Slug, &d.Title, &d.DocType, &d.ContentMd, &d.PublishedAt); err == nil {
					docs = append(docs, d)
				}
			}
		}
	}

	snippets := selectRelevantSnippets(q, docs, 4)
	if len(snippets) == 0 {
		httpx.Data(w, http.StatusOK, map[string]any{
			"answer":         "当前分享内容未检索到与该问题直接相关的信息，为避免编造答案，请换用更具体的关键词。",
			"citations":      []scoredSnippet{},
			"is_no_answer":   true,
			"redacted_count": 0,
		})
		return
	}

	resolved, ok, err := h.models.DefaultChat(r.Context())
	if err != nil || !ok {
		httpx.Error(w, r, http.StatusServiceUnavailable, "NO_CHAT_MODEL", "未配置默认对话模型")
		return
	}

	var ctxBuf strings.Builder
	for i, sn := range snippets {
		ctxBuf.WriteString("[")
		ctxBuf.WriteString(strconv.Itoa(i + 1))
		ctxBuf.WriteString("] ")
		ctxBuf.WriteString(sn.Title)
		ctxBuf.WriteString("\n")
		ctxBuf.WriteString(sn.Excerpt)
		ctxBuf.WriteString("\n\n")
	}
	msgs := []llm.Message{
		{
			Role:    "system",
			Content: "你是 SynapWiki 公开分享问答助手。请严格依据下方分享片段作答并标注 [1]、[2] 编号，禁止编造片段之外的参数或步骤；片段不足以回答时如实说明。",
		},
		{Role: "user", Content: "参考片段：\n" + ctxBuf.String() + "\n访客问题：" + q},
	}
	redactedCount := 0
	if !resolved.Endpoint.IsLocal {
		msgs, redactedCount = security.RedactMessages(msgs)
	}

	var ans strings.Builder
	cli := llm.NewClient(30 * time.Second)
	usage, err := cli.ChatStream(r.Context(), resolved.Endpoint, msgs, 4096, func(delta string) error {
		ans.WriteString(delta)
		return nil
	})
	if err != nil {
		httpx.Error(w, r, http.StatusBadGateway, "LLM_FAILED", "模型生成失败，请稍后重试")
		return
	}
	used := int64(usage.PromptTokens + usage.CompletionTokens)
	if used <= 0 {
		used = int64((len(ctxBuf.String()) + len(q) + ans.Len()) / 3)
	}
	if h.tokenGuard != nil {
		h.tokenGuard.Record(used)
	}
	httpx.Data(w, http.StatusOK, map[string]any{
		"answer":         ans.String(),
		"citations":      snippets,
		"is_no_answer":   false,
		"redacted_count": redactedCount,
	})
}
