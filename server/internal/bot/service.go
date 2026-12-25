package bot

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/rag/qa"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/roadmap"
	"github.com/synapwiki/synapwiki/server/internal/security"
)

// Handler 提供飞书/钉钉/企业微信/Slack/Discord 统一研发群 Bot Webhook 入口。
// 安全要求：必须配置 BOT_WEBHOOK_SECRET + BOT_USER_ID 才会启用（未配置默认 403 关闭）。
type Handler struct {
	retriever *retriever.Service
	roadmap   *roadmap.Service
	models    *modelcfg.Service
	llmCli    *llm.Client
	secret    string
	botUserID uuid.UUID
	spaceID   *uuid.UUID
}

func NewHandler(ret *retriever.Service, rm *roadmap.Service, models *modelcfg.Service) *Handler {
	uid, _ := uuid.Parse(strings.TrimSpace(os.Getenv("BOT_USER_ID")))
	var sid *uuid.UUID
	if parsed, err := uuid.Parse(strings.TrimSpace(os.Getenv("BOT_SPACE_ID"))); err == nil {
		sid = &parsed
	}
	return &Handler{
		retriever: ret,
		roadmap:   rm,
		models:    models,
		llmCli:    llm.NewClient(30 * time.Second),
		secret:    strings.TrimSpace(os.Getenv("BOT_WEBHOOK_SECRET")),
		botUserID: uid,
		spaceID:   sid,
	}
}

// ParseCommand 解析机器人命令（/search <q> | /checkin <minutes> <note>）。
func ParseCommand(text string) (cmd, arg string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "help", ""
	}
	fields := strings.SplitN(trimmed, " ", 2)
	c := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	rest := ""
	if len(fields) == 2 {
		rest = strings.TrimSpace(fields[1])
	}
	switch c {
	case "search", "ask", "checkin":
		return c, rest
	default:
		return "search", trimmed
	}
}

func (h *Handler) Webhook(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(chi.URLParam(r, "provider"))
	switch provider {
	case "feishu", "dingtalk", "wecom", "slack", "discord":
	default:
		httpx.Error(w, r, http.StatusBadRequest, "UNSUPPORTED_BOT", "不支持的机器人渠道")
		return
	}
	if h.secret == "" || h.botUserID == uuid.Nil {
		httpx.Error(w, r, http.StatusForbidden, "BOT_NOT_CONFIGURED", "尚未配置 BOT_WEBHOOK_SECRET 与 BOT_USER_ID")
		return
	}
	presented := strings.TrimSpace(r.Header.Get("X-Bot-Token"))
	if subtle.ConstantTimeCompare([]byte(h.secret), []byte(presented)) != 1 {
		httpx.Error(w, r, http.StatusUnauthorized, "INVALID_BOT_TOKEN", "Bot 令牌校验失败")
		return
	}

	var in struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	cmd, arg := ParseCommand(in.Text)
	if cmd == "checkin" && h.roadmap != nil {
		if _, err := h.roadmap.CreateCheckin(r.Context(), h.botUserID, roadmap.CheckinInput{
			DurationMinutes: 30, ReflectionMd: arg, SourceChannel: "web",
		}); err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, "CHECKIN_FAILED", "打卡失败")
			return
		}
		httpx.Data(w, http.StatusOK, map[string]any{"provider": provider, "reply": "已完成 30 分钟学习打卡！"})
		return
	}

	var spaceIDs []uuid.UUID
	if h.spaceID != nil {
		spaceIDs = []uuid.UUID{*h.spaceID}
	}
	limit := 3
	if cmd == "ask" {
		limit = 5
	}
	res, err := h.retriever.Search(r.Context(), h.botUserID, retriever.SearchInput{
		Query: arg, SpaceIDs: spaceIDs, Mode: "hybrid", Limit: limit,
	})
	if err != nil {
		slog.Error("bot search error", "provider", provider, "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "SEARCH_FAILED", "检索失败")
		return
	}
	if cmd == "ask" {
		reply, usedLLM := h.answerWithLLM(r.Context(), provider, arg, res.Items)
		httpx.Data(w, http.StatusOK, map[string]any{"provider": provider, "reply": reply, "used_llm": usedLLM})
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"provider": provider, "reply": formatSearchReply(res.Items)})
}

func (h *Handler) answerWithLLM(ctx context.Context, provider, question string, items []retriever.ChunkHit) (string, bool) {
	if len(items) == 0 {
		return "当前知识库未检索到相关记录，暂不作答。", false
	}
	if h.models == nil || h.llmCli == nil {
		return "（未配置对话模型，返回检索摘要）\n" + formatSearchReply(items), false
	}
	chatModel, found, err := h.models.DefaultChat(ctx)
	if err != nil || !found {
		return "（未配置对话模型，返回检索摘要）\n" + formatSearchReply(items), false
	}
	citations := make([]qa.Citation, 0, len(items))
	for i, it := range items {
		citations = append(citations, qa.Citation{
			Index:        i + 1,
			DocID:        it.DocumentID.String(),
			SpaceSlug:    it.SpaceSlug,
			Title:        it.Title,
			HeadingPath:  it.HeadingPath,
			Snippet:      it.Snippet,
			Score:        it.FinalScore,
			StaleWarning: it.StaleWarning,
		})
	}
	msgs := qa.BuildRAGPrompts(question, citations, false)
	redactedCount := 0
	if !chatModel.Endpoint.IsLocal {
		msgs, redactedCount = security.RedactMessages(msgs)
	}
	llmCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var buf strings.Builder
	_, err = h.llmCli.ChatStream(llmCtx, chatModel.Endpoint, msgs, 1024, func(delta string) error {
		buf.WriteString(delta)
		return nil
	})
	if err != nil || strings.TrimSpace(buf.String()) == "" {
		slog.Warn("bot llm ask fallback to search", "provider", provider, "err", err)
		return "（对话模型调用失败，返回检索摘要）\n" + formatSearchReply(items), false
	}
	var out strings.Builder
	out.WriteString(truncateRunes(strings.TrimSpace(buf.String()), 4000))
	if redactedCount > 0 {
		fmt.Fprintf(&out, "\n\n（已对发往云端模型的 %d 处敏感片段执行脱敏）", redactedCount)
	}
	out.WriteString("\n\n参考来源：")
	for _, c := range citations {
		fmt.Fprintf(&out, "\n[%d] %s", c.Index, c.Title)
	}
	return out.String(), true
}

func formatSearchReply(items []retriever.ChunkHit) string {
	if len(items) == 0 {
		return "未检索到相关文档。"
	}
	var b strings.Builder
	for i, it := range items {
		fmt.Fprintf(&b, "%d. %s (%s)\n%s\n", i+1, it.Title, it.HeadingPath, it.Snippet)
	}
	return b.String()
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// SendOutboundWebhook 向飞书/钉钉/企业微信/Slack/Discord Webhook 推送纯文本通知。
func SendOutboundWebhook(ctx context.Context, webhookURL, text string) error {
	body, _ := json.Marshal(map[string]any{"text": text, "msg_type": "text", "content": map[string]any{"text": text}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("bot outbound status %d", resp.StatusCode)
	}
	return nil
}
