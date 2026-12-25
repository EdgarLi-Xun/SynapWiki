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
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/roadmap"
)

// Handler 提供飞书/钉钉/企业微信/Slack/Discord 统一研发群 Bot Webhook 入口。
// 安全要求：必须配置 BOT_WEBHOOK_SECRET + BOT_USER_ID 才会启用（未配置默认 403 关闭）。
type Handler struct {
	retriever *retriever.Service
	roadmap   *roadmap.Service
	secret    string
	botUserID uuid.UUID
	spaceID   *uuid.UUID
}

func NewHandler(ret *retriever.Service, rm *roadmap.Service) *Handler {
	uid, _ := uuid.Parse(strings.TrimSpace(os.Getenv("BOT_USER_ID")))
	var sid *uuid.UUID
	if parsed, err := uuid.Parse(strings.TrimSpace(os.Getenv("BOT_SPACE_ID"))); err == nil {
		sid = &parsed
	}
	return &Handler{
		retriever: ret,
		roadmap:   rm,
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
	res, err := h.retriever.Search(r.Context(), h.botUserID, retriever.SearchInput{
		Query: arg, SpaceIDs: spaceIDs, Mode: "hybrid", Limit: 3,
	})
	if err != nil {
		slog.Error("bot search error", "provider", provider, "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "SEARCH_FAILED", "检索失败")
		return
	}
	var b strings.Builder
	if len(res.Items) == 0 {
		b.WriteString("未检索到相关文档。")
	} else {
		for i, it := range res.Items {
			fmt.Fprintf(&b, "%d. %s (%s)\n%s\n", i+1, it.Title, it.HeadingPath, it.Snippet)
		}
	}
	httpx.Data(w, http.StatusOK, map[string]any{"provider": provider, "reply": b.String()})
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
