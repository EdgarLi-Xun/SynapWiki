// Package bot 提供飞书、钉钉、企业微信、Slack 与 Discord 等研发群机器人 Webhook 接入及出站推送能力。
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
	"regexp"
	"strconv"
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
	// retriever 知识库混合检索服务，用于处理 /search 与 /ask 命令的文档召回。
	retriever *retriever.Service
	// roadmap 学习路线服务，用于处理 /checkin 打卡；为 nil 时跳过打卡分支并按检索命令处理。
	roadmap *roadmap.Service
	// models 模型配置服务，用于获取默认对话模型；为 nil 时 /ask 降级返回检索摘要。
	models *modelcfg.Service
	// llmCli 对话模型流式调用客户端，超时 30 秒；为 nil 时 /ask 降级返回检索摘要。
	llmCli *llm.Client
	// secret 环境变量 BOT_WEBHOOK_SECRET（去首尾空白），用于校验请求头 X-Bot-Token；为空时返回 403 禁用接口。
	secret string
	// botUserID 环境变量 BOT_USER_ID 解析得到的执行身份用户 ID；为空（uuid.Nil）时返回 403 禁用接口。
	botUserID uuid.UUID
	// spaceID 环境变量 BOT_SPACE_ID 解析得到的限定检索空间 ID；为空指针时不限定空间范围。
	spaceID *uuid.UUID
}

// NewHandler 创建机器人 Webhook 处理器并从环境变量读取鉴权密钥、绑定用户与可选空间 ID。
func NewHandler(ret *retriever.Service, rm *roadmap.Service, models *modelcfg.Service) *Handler {
	// 解析机器人绑定用户 ID；未配置或格式非法时忽略错误并保持 uuid.Nil（使接口保持关闭）。
	uid, _ := uuid.Parse(strings.TrimSpace(os.Getenv("BOT_USER_ID")))
	// 初始化可选限定空间 ID 为 nil。
	var sid *uuid.UUID
	// 仅当 BOT_SPACE_ID 解析为合法 UUID 时启用单空间限定。
	if parsed, err := uuid.Parse(strings.TrimSpace(os.Getenv("BOT_SPACE_ID"))); err == nil {
		sid = &parsed
	}
	// 构造并返回 Handler 实例，LLM 客户端固定使用 30 秒超时。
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

// ParseCommand 解析机器人命令（/search <q> | /ask <q> | /checkin <minutes> <note>）。
func ParseCommand(text string) (cmd, arg string) {
	// 去除输入文本首尾空白字符。
	trimmed := strings.TrimSpace(text)
	// 空消息返回 help 命令提示。
	if trimmed == "" {
		return "help", ""
	}
	// 按首个半角空格拆分为命令词与剩余参数两部分。
	fields := strings.SplitN(trimmed, " ", 2)
	// 去除命令词前导斜杠并统一转为小写。
	c := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	// 默认参数为空字符串。
	rest := ""
	// 存在第二段时去除其首尾空白作为命令参数。
	if len(fields) == 2 {
		rest = strings.TrimSpace(fields[1])
	}
	// 按受支持的命令名分发，未识别命令回退为全文检索。
	switch c {
	case "search", "ask", "checkin":
		// 返回标准命令名及其参数文本。
		return c, rest
	default:
		// 默认将整段原文作为 /search 检索查询词。
		return "search", trimmed
	}
}

// reCheckinDuration 匹配打卡时长参数，如 "15"、"30m"、"1h" 或 "2hrs"。
var reCheckinDuration = regexp.MustCompile(`^(\d+)\s*(m|min|mins|h|hr|hrs)?$`)

// ParseCheckinArgs 解析 /checkin [duration] [note]，支持 15m / 1h / 45 等格式（默认 30 分钟，限定 1..720）。
func ParseCheckinArgs(arg string) (minutes int, note string) {
	// 去除参数首尾空白字符。
	trimmed := strings.TrimSpace(arg)
	// 未提供任何参数时使用默认 30 分钟与空备注。
	if trimmed == "" {
		return 30, ""
	}
	// 按首个半角空格拆分候选时长词与后续反思备注。
	parts := strings.SplitN(trimmed, " ", 2)
	// 尝试将首段（转小写）按时长正则解析。
	if m := reCheckinDuration.FindStringSubmatch(strings.ToLower(parts[0])); len(m) >= 2 {
		// 将捕获的数字部分解析为整数。
		n, err := strconv.Atoi(m[1])
		// 仅在解析成功且数值大于 0 时采纳该时长。
		if err == nil && n > 0 {
			// 读取可选单位捕获组（m/min/mins/h/hr/hrs 或空串）。
			unit := m[2]
			// 单位以 h 开头时按小时换算为分钟。
			if strings.HasPrefix(unit, "h") {
				n *= 60
			}
			// 将下限钳制为 1 分钟。
			if n < 1 {
				n = 1
			}
			// 将上限钳制为 720 分钟（12 小时）。
			if n > 720 {
				n = 720
			}
			// 初始化备注为空。
			rest := ""
			// 若存在第二段文本，则去空白作为打卡反思备注。
			if len(parts) == 2 {
				rest = strings.TrimSpace(parts[1])
			}
			// 返回换算并钳制后的分钟数与备注。
			return n, rest
		}
	}
	// 首段不是有效时长时回退为默认 30 分钟，并将整段作为备注。
	return 30, trimmed
}

// ExtractInboundMessage 兼容通用 JSON 以及飞书 / 钉钉 / 企业微信 / Slack / Discord 常见文本载荷。
func ExtractInboundMessage(provider string, body []byte) (challenge string, text string, err error) {
	// 将请求体解析为通用键值映射。
	var raw map[string]any
	// JSON 解析失败时立即返回错误。
	if err := json.Unmarshal(body, &raw); err != nil {
		return "", "", err
	}
	// 飞书渠道需额外处理 URL 校验挑战与嵌套的 event.message.content 载荷。
	if provider == "feishu" {
		// 检查是否为飞书 URL 验证事件。
		if typ, _ := raw["type"].(string); typ == "url_verification" {
			// 提取 challenge 字段供调用方原样回显。
			if ch, ok := raw["challenge"].(string); ok {
				return ch, "", nil
			}
		}
		// 飞书事件回调 event.message.content (JSON 字符串 {"text":"..."})
		if ev, ok := raw["event"].(map[string]any); ok {
			// 定位事件中的 message 对象。
			if msg, ok := ev["message"].(map[string]any); ok {
				// 读取消息内容字符串。
				if contentStr, ok := msg["content"].(string); ok {
					// 尝试将飞书 content 字符串再解析为 JSON 对象提取 text 字段。
					var inner map[string]any
					// 内层 JSON 解析成功且包含 string 类型 text 时返回该文本。
					if json.Unmarshal([]byte(contentStr), &inner) == nil {
						if t, ok := inner["text"].(string); ok {
							return "", t, nil
						}
					}
					// 内层不是 JSON 或无 text 字段时直接返回原始 content 字符串。
					return "", contentStr, nil
				}
			}
		}
	}
	// 通用 / 钉钉 / 企业微信 / Slack：优先提取顶层非空 text 字符串。
	if t, ok := raw["text"].(string); ok && strings.TrimSpace(t) != "" {
		return "", t, nil
	}
	// 兼容钉钉/企业微信等以 text.content 嵌套对象承载正文的格式。
	if textObj, ok := raw["text"].(map[string]any); ok {
		// 提取并确认嵌套 content 为非空字符串。
		if c, ok := textObj["content"].(string); ok && strings.TrimSpace(c) != "" {
			return "", c, nil
		}
	}
	// Discord：提取顶层非空 content 字符串。
	if c, ok := raw["content"].(string); ok && strings.TrimSpace(c) != "" {
		return "", c, nil
	}
	// 未匹配到挑战或文本字段时返回空值与 nil 错误。
	return "", "", nil
}

// Webhook 处理各渠道群机器人的入站回调，完成渠道校验、令牌鉴权、指令分发与知识库检索/问答响应。
func (h *Handler) Webhook(w http.ResponseWriter, r *http.Request) {
	// 读取并小写化路径参数 provider。
	provider := strings.ToLower(chi.URLParam(r, "provider"))
	// 校验机器人渠道是否在受支持白名单内。
	switch provider {
	case "feishu", "dingtalk", "wecom", "slack", "discord":
	default:
		// 拒绝不支持的渠道标识。
		httpx.Error(w, r, http.StatusBadRequest, "UNSUPPORTED_BOT", "不支持的机器人渠道")
		return
	}
	// 未配置密钥或绑定用户 ID 时默认禁用 Webhook（403）。
	if h.secret == "" || h.botUserID == uuid.Nil {
		httpx.Error(w, r, http.StatusForbidden, "BOT_NOT_CONFIGURED", "尚未配置 BOT_WEBHOOK_SECRET 与 BOT_USER_ID")
		return
	}
	// 读取并去除请求头 X-Bot-Token 的首尾空白。
	presented := strings.TrimSpace(r.Header.Get("X-Bot-Token"))
	// 使用常量时间比较校验令牌，防止时序侧信道泄露密钥。
	if subtle.ConstantTimeCompare([]byte(h.secret), []byte(presented)) != 1 {
		httpx.Error(w, r, http.StatusUnauthorized, "INVALID_BOT_TOKEN", "Bot 令牌校验失败")
		return
	}

	// 读取请求体并限制最大 1 MiB（1<<20 字节），防止超大载荷消耗内存。
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(http.MaxBytesReader(w, r.Body, 1<<20)); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 从不同渠道载荷中提取校验 challenge 或用户文本消息。
	challenge, text, err := ExtractInboundMessage(provider, buf.Bytes())
	// 载荷解析失败时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 命中飞书 URL 校验挑战时直接回显 challenge JSON 并结束处理。
	if challenge != "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		// 忽略编码写回错误（标准 map[string]string 仅可能因连接断开失败）。
		_ = json.NewEncoder(w).Encode(map[string]string{"challenge": challenge})
		return
	}
	// 将消息文本解析为机器人命令与参数。
	cmd, arg := ParseCommand(text)
	// 处理 /checkin 打卡命令（仅当已注入 roadmap 服务时生效）。
	if cmd == "checkin" && h.roadmap != nil {
		// 解析打卡时长与备注。
		mins, note := ParseCheckinArgs(arg)
		// 调用路线服务创建来源为 bot 的学习打卡记录。
		if _, err := h.roadmap.CreateCheckin(r.Context(), h.botUserID, roadmap.CheckinInput{
			DurationMinutes: mins, ReflectionMd: note, SourceChannel: "bot",
		}); err != nil {
			// 打卡落库失败时返回 500。
			httpx.Error(w, r, http.StatusInternalServerError, "CHECKIN_FAILED", "打卡失败")
			return
		}
		// 返回打卡成功回复文本与实际记录分钟数。
		httpx.Data(w, http.StatusOK, map[string]any{"provider": provider, "reply": httpx.TranslateUserMessage(r, fmt.Sprintf("已完成 %d 分钟学习打卡！", mins)), "duration_minutes": mins})
		return
	}

	// 若配置了限定空间 ID，则构造单元素过滤切片。
	var spaceIDs []uuid.UUID
	if h.spaceID != nil {
		spaceIDs = []uuid.UUID{*h.spaceID}
	}
	// /search 默认召回 3 条结果。
	limit := 3
	// /ask 问答模式扩大至 5 条以提供更充分上下文。
	if cmd == "ask" {
		limit = 5
	}
	// 执行混合检索召回相关文档片段。
	res, err := h.retriever.Search(r.Context(), h.botUserID, retriever.SearchInput{
		Query: arg, SpaceIDs: spaceIDs, Mode: "hybrid", Limit: limit,
	})
	// 检索失败时记录错误日志并返回 500。
	if err != nil {
		slog.Error("bot search error", "provider", provider, "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "SEARCH_FAILED", "检索失败")
		return
	}
	// /ask 命令调用对话模型基于召回片段生成答案（失败或未配置时自动降级）。
	if cmd == "ask" {
		reply, usedLLM := h.answerWithLLM(r.Context(), r, provider, arg, res.Items)
		httpx.Data(w, http.StatusOK, map[string]any{"provider": provider, "reply": reply, "used_llm": usedLLM})
		return
	}
	// 其他命令统一返回格式化后的检索摘要列表。
	httpx.Data(w, http.StatusOK, map[string]any{"provider": provider, "reply": formatSearchReplyForLocale(res.Items, httpx.ResolveLocale(r))})
}

// answerWithLLM 使用默认对话模型基于检索片段生成回复；无命中、未配置模型或调用失败时降级返回检索摘要，bool 返回值表示是否实际使用了 LLM 生成结果。
func (h *Handler) answerWithLLM(ctx context.Context, r *http.Request, provider, question string, items []retriever.ChunkHit) (string, bool) {
	locale := httpx.ResolveLocale(r)
	noHit := httpx.TranslateUserMessageForLocale(locale, "当前知识库未检索到相关记录，暂不作答。")
	noModel := httpx.TranslateUserMessageForLocale(locale, "（未配置对话模型，返回检索摘要）\n")
	// 未召回任何文档片段时拒答以避免模型无依据编造。
	if len(items) == 0 {
		return noHit, false
	}
	// 未注入模型服务或 LLM 客户端时降级返回检索摘要。
	if h.models == nil || h.llmCli == nil {
		return noModel + formatSearchReplyForLocale(items, locale), false
	}
	// 获取当前默认对话模型配置。
	chatModel, found, err := h.models.DefaultChat(ctx)
	// 查询失败或尚未配置默认对话模型时降级返回检索摘要。
	if err != nil || !found {
		return noModel + formatSearchReplyForLocale(items, locale), false
	}
	// 将检索命中结果转换为从 1 开始编号的引用列表。
	citations := make([]qa.Citation, 0, len(items))
	// 遍历每个命中片段并填充引用元数据。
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
	// 构建标准 RAG 对话提示词消息序列。
	msgs := qa.BuildRAGPrompts(question, citations, false)
	// 记录脱敏替换的敏感片段数量。
	redactedCount := 0
	// 目标模型非本地部署时，在出站前对消息执行敏感信息脱敏。
	if !chatModel.Endpoint.IsLocal {
		msgs, redactedCount = security.RedactMessages(msgs)
	}
	// 为单次模型调用设置独立 30 秒超时上下文。
	llmCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	// 函数退出时释放超时定时器资源。
	defer cancel()
	// 使用字符串构建器拼接流式返回的文本增量。
	var buf strings.Builder
	// 调用流式对话接口，最大输出 4096 token。
	_, err = h.llmCli.ChatStream(llmCtx, chatModel.Endpoint, msgs, 4096, func(delta string) error {
		// 追加本段增量文本。
		buf.WriteString(delta)
		return nil
	})
	// 调用出错或模型返回全空白内容时记录告警并降级返回检索摘要。
	if err != nil || strings.TrimSpace(buf.String()) == "" {
		slog.Warn("bot llm ask fallback to search", "provider", provider, "err", err)
		return httpx.TranslateUserMessageForLocale(locale, "（对话模型调用失败，返回检索摘要）\n") + formatSearchReplyForLocale(items, locale), false
	}
	// 组装最终回复正文、可选脱敏提示与参考来源列表。
	var out strings.Builder
	// 去除首尾空白并按 Unicode 字符数截断至最多 4000 个字符。
	out.WriteString(truncateRunes(strings.TrimSpace(buf.String()), 4000))
	// 发生过云端脱敏时向用户附加脱敏计数说明。
	if redactedCount > 0 {
		if locale == httpx.LocaleEN {
			fmt.Fprintf(&out, "\n\n(%d sensitive excerpts sent to the cloud model were redacted.)", redactedCount)
		} else {
			fmt.Fprintf(&out, "\n\n（已对发往云端模型的 %d 处敏感片段执行脱敏）", redactedCount)
		}
	}
	// 追加参考来源标题清单。
	if locale == httpx.LocaleEN {
		out.WriteString("\n\nSources:")
	} else {
		out.WriteString("\n\n参考来源：")
	}
	// 逐条输出带编号的引用文档标题。
	for _, c := range citations {
		fmt.Fprintf(&out, "\n[%d] %s", c.Index, c.Title)
	}
	// 返回 LLM 生成的完整回复及已使用模型标志 true。
	return out.String(), true
}

// formatSearchReply 将检索命中切片格式化为适合群机器人展示的纯文本列表。
func formatSearchReply(items []retriever.ChunkHit) string {
	return formatSearchReplyForLocale(items, httpx.LocaleZH)
}

// formatSearchReplyForLocale 按语言将检索命中切片格式化为适合群机器人展示的纯文本列表。
func formatSearchReplyForLocale(items []retriever.ChunkHit, locale string) string {
	// 无命中结果时返回统一空态提示。
	if len(items) == 0 {
		return httpx.TranslateUserMessageForLocale(locale, "未检索到相关文档。")
	}
	// 使用字符串构建器拼接编号摘要条目。
	var b strings.Builder
	// 按顺序输出标题、章节路径与片段摘要。
	for i, it := range items {
		fmt.Fprintf(&b, "%d. %s (%s)\n%s\n", i+1, it.Title, it.HeadingPath, it.Snippet)
	}
	// 返回完整格式化文本。
	return b.String()
}

// truncateRunes 按 Unicode 码点（rune）数量截断字符串，超出上限时在末尾追加省略号。
func truncateRunes(s string, max int) string {
	// 上限非正数时直接返回空字符串。
	if max <= 0 {
		return ""
	}
	// 转为 rune 切片，避免按字节截断破坏多字节 UTF-8 字符。
	runes := []rune(s)
	// 未超过上限时原样返回。
	if len(runes) <= max {
		return s
	}
	// 截断至 max 个 rune 并追加中文省略号。
	return string(runes[:max]) + "…"
}

// SendOutboundWebhook 向飞书/钉钉/企业微信/Slack/Discord Webhook 推送纯文本通知。
func SendOutboundWebhook(ctx context.Context, webhookURL, text string) error {
	// 构造同时兼容 text 与 msg_type/content.text 的纯文本载荷；静态结构忽略序列化错误。
	body, _ := json.Marshal(map[string]any{"text": text, "msg_type": "text", "content": map[string]any{"text": text}})
	// 绑定调用方上下文创建 HTTP POST 请求。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	// URL 非法或请求构造失败时返回错误。
	if err != nil {
		return err
	}
	// 指定 JSON 请求体内容类型。
	req.Header.Set("Content-Type", "application/json")
	// 使用 10 秒超时的独立 HTTP 客户端发送通知请求。
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	// 网络或超时失败时返回错误。
	if err != nil {
		return err
	}
	// 确保函数返回前关闭响应体释放连接。
	defer resp.Body.Close()
	// 非 2xx 状态码视为推送失败并返回带状态码的错误。
	if resp.StatusCode >= 300 {
		return fmt.Errorf("bot outbound status %d", resp.StatusCode)
	}
	// 推送成功返回 nil。
	return nil
}
