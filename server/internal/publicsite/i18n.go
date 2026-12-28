// 本文件提供公开站点的中英文文案表，以及公开页语言解析逻辑。
package publicsite

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
)

const (
	// LocaleZH 简体中文区域标识。
	LocaleZH = "zh-CN"
	// LocaleEN 英文区域标识。
	LocaleEN = "en-US"
)

// publicTexts 汇总公开站点 SSR 页面、分享页、密码页与嵌入挂件所需的界面文案。
type publicTexts struct {
	// Lang 当前页面语言标识。
	Lang string
	// ModeToggle 亮暗模式切换按钮文案。
	ModeToggle string
	// LangToggle 语言切换按钮上显示的目标语言简称。
	LangToggle string
	// LangToggleTitle 语言切换按钮的 title 提示。
	LangToggleTitle string
	// NextLang 点击语言切换后应跳转的目标语言。
	NextLang string
	// BlogNav 博客导航文案。
	BlogNav string
	// NoPublicDocs 空间下暂无已发布公开文档时的空态文案。
	NoPublicDocs string
	// BlogTitleSuffix 博客列表页标题后缀。
	BlogTitleSuffix string
	// BlogHeadingSuffix 博客列表页主标题后缀。
	BlogHeadingSuffix string
	// ReadMinutesPrefix 阅读时长前缀。
	ReadMinutesPrefix string
	// ReadMinutesSuffix 阅读时长后缀。
	ReadMinutesSuffix string
	// NoBlogPosts 暂无已发布博客文章时的空态文案。
	NoBlogPosts string
	// ShareTitle 分享页默认标题。
	ShareTitle string
	// ShareNotFound 分享链接不存在或过期时的提示。
	ShareNotFound string
	// ShareAIHeading 分享页匿名问答区块标题。
	ShareAIHeading string
	// ShareAIPlaceholder 分享页问答输入框占位文案。
	ShareAIPlaceholder string
	// ShareAISubmit 分享页提问按钮文案。
	ShareAISubmit string
	// ShareAILoading 分享页问答进行中的提示。
	ShareAILoading string
	// ShareAIError 分享页问答失败或触发限额时的提示。
	ShareAIError string
	// PwdTitle 加密分享密码页的浏览器标题。
	PwdTitle string
	// PwdHeader 加密分享密码页页头文案。
	PwdHeader string
	// PwdHeading 加密分享密码页主标题。
	PwdHeading string
	// PwdPlaceholder 访问密码输入框占位文案。
	PwdPlaceholder string
	// PwdSubmit 验证密码按钮文案。
	PwdSubmit string
	// PwdError 密码错误或链接失效提示。
	PwdError string
	// WidgetOpenBtn 嵌入搜索挂件的打开按钮文案。
	WidgetOpenBtn string
	// WidgetOpenSite 嵌入挂件跳转站内的链接文案。
	WidgetOpenSite string
	// WidgetPlaceholder 嵌入挂件搜索框占位文案。
	WidgetPlaceholder string
	// WidgetNoResults 嵌入挂件无匹配结果提示。
	WidgetNoResults string
	// WidgetFailed 嵌入挂件检索失败提示。
	WidgetFailed string
	// ErrRateLimited 提问过于频繁时的错误文案。
	ErrRateLimited string
	// ErrDailyTokenCap 匿名问答日额度耗尽时的错误文案。
	ErrDailyTokenCap string
	// ErrAIUnavailable 实例未启用问答模型时的错误文案。
	ErrAIUnavailable string
	// ErrShareNotFound 分享问答接口返回的链接失效文案。
	ErrShareNotFound string
	// ErrAIQADisabled 分享链接未开启匿名问答时的错误文案。
	ErrAIQADisabled string
	// ErrShareAuthReq 尚未验证访问密码时的错误文案。
	ErrShareAuthReq string
	// ErrInvalidJSON 请求体无法解析时的错误文案。
	ErrInvalidJSON string
	// ErrInvalidQuestion 问题长度不合法时的错误文案。
	ErrInvalidQuestion string
	// NoAnswerText 分享内容不足以作答时的诚实拒答文案。
	NoAnswerText string
	// ErrNoChatModel 未配置默认对话模型时的错误文案。
	ErrNoChatModel string
	// SystemPrompt 公开分享问答使用的系统提示词。
	SystemPrompt string
	// UserRefPrefix 拼进用户提示词的参考片段前缀。
	UserRefPrefix string
	// UserQuestionPrefix 拼进用户提示词的访客问题前缀。
	UserQuestionPrefix string
	// ErrLLMFailed 模型生成失败时的错误文案。
	ErrLLMFailed string
	// AttachmentsHeading 公开文档附件区标题。
	AttachmentsHeading string
	// DownloadAttachment 公开附件下载按钮文案。
	DownloadAttachment string
}

// textsZH 公开站点简体中文文案。
var textsZH = publicTexts{
	Lang:               LocaleZH,
	ModeToggle:         "亮/暗",
	LangToggle:         "EN",
	LangToggleTitle:    "Switch to English",
	NextLang:           LocaleEN,
	BlogNav:            "博客",
	NoPublicDocs:       "暂无已发布公开文档。",
	BlogTitleSuffix:    "技术博客",
	BlogHeadingSuffix:  "技术博客专栏",
	ReadMinutesPrefix:  "约 ",
	ReadMinutesSuffix:  " 分钟阅读",
	NoBlogPosts:        "暂无已发布的公开博客文章。",
	ShareTitle:         "SynapWiki 分享",
	ShareNotFound:      "分享链接不存在或已过期",
	ShareAIHeading:     "AI 问答（仅基于本分享内容）",
	ShareAIPlaceholder: "输入问题…",
	ShareAISubmit:      "提问",
	ShareAILoading:     "检索与生成中…",
	ShareAIError:       "问答失败或已达限额",
	PwdTitle:           "需要访问密码 - SynapWiki",
	PwdHeader:          "SynapWiki 加密分享",
	PwdHeading:         "输入访问密码",
	PwdPlaceholder:     "访问密码",
	PwdSubmit:          "验证并查看",
	PwdError:           "密码错误或链接已失效",
	WidgetOpenBtn:      "搜索文档",
	WidgetOpenSite:     "打开站内",
	WidgetPlaceholder:  "搜索公开文档…",
	WidgetNoResults:    "无匹配结果",
	WidgetFailed:       "检索失败",
	ErrRateLimited:     "提问过于频繁，请稍后再试",
	ErrDailyTokenCap:   "匿名 AI 问答今日额度已耗尽，请明日再试",
	ErrAIUnavailable:   "当前实例未启用问答模型",
	ErrShareNotFound:   "分享链接不存在或已失效",
	ErrAIQADisabled:    "该分享链接未开启匿名 AI 问答",
	ErrShareAuthReq:    "请先验证访问密码",
	ErrInvalidJSON:     "请求体无效",
	ErrInvalidQuestion: "问题长度须在 1–500 字之间",
	NoAnswerText:       "当前分享内容未检索到与该问题直接相关的信息，为避免编造答案，请换用更具体的关键词。",
	ErrNoChatModel:     "未配置默认对话模型",
	SystemPrompt:       "你是 SynapWiki 公开分享问答助手。请严格依据下方分享片段作答并标注 [1]、[2] 编号，禁止编造片段之外的参数或步骤；片段不足以回答时如实说明。",
	UserRefPrefix:      "参考片段：\n",
	UserQuestionPrefix: "\n访客问题：",
	ErrLLMFailed:       "模型生成失败，请稍后重试",
	AttachmentsHeading: "文档附件",
	DownloadAttachment: "下载",
}

// textsEN 公开站点英文文案。
var textsEN = publicTexts{
	Lang:               LocaleEN,
	ModeToggle:         "Light/Dark",
	LangToggle:         "中文",
	LangToggleTitle:    "切换为简体中文",
	NextLang:           LocaleZH,
	BlogNav:            "Blog",
	NoPublicDocs:       "No published public documents yet.",
	BlogTitleSuffix:    "Tech Blog",
	BlogHeadingSuffix:  "Tech Blog",
	ReadMinutesPrefix:  "~",
	ReadMinutesSuffix:  " min read",
	NoBlogPosts:        "No published blog posts yet.",
	ShareTitle:         "SynapWiki Share",
	ShareNotFound:      "Share link not found or expired.",
	ShareAIHeading:     "AI Q&A (based only on this shared content)",
	ShareAIPlaceholder: "Ask a question…",
	ShareAISubmit:      "Ask",
	ShareAILoading:     "Retrieving & generating…",
	ShareAIError:       "Q&A failed or rate limit reached.",
	PwdTitle:           "Password Required - SynapWiki",
	PwdHeader:          "SynapWiki Protected Share",
	PwdHeading:         "Enter Access Password",
	PwdPlaceholder:     "Access password",
	PwdSubmit:          "Verify & View",
	PwdError:           "Incorrect password or expired link.",
	WidgetOpenBtn:      "Search Docs",
	WidgetOpenSite:     "Open Site",
	WidgetPlaceholder:  "Search public docs…",
	WidgetNoResults:    "No matching results",
	WidgetFailed:       "Search failed",
	ErrRateLimited:     "Too many requests. Please try again later.",
	ErrDailyTokenCap:   "Anonymous AI Q&A daily quota exhausted. Please try again tomorrow.",
	ErrAIUnavailable:   "No Q&A model is enabled on this instance.",
	ErrShareNotFound:   "Share link not found or expired.",
	ErrAIQADisabled:    "Anonymous AI Q&A is disabled for this share link.",
	ErrShareAuthReq:    "Please verify the access password first.",
	ErrInvalidJSON:     "Invalid request body.",
	ErrInvalidQuestion: "Question length must be between 1 and 500 characters.",
	NoAnswerText:       "No directly relevant information was found in this shared content. Please try more specific keywords.",
	ErrNoChatModel:     "No default chat model is configured.",
	SystemPrompt:       "You are the SynapWiki public share Q&A assistant. Answer strictly based on the excerpts below and cite [1], [2], etc. Never fabricate parameters or steps outside the excerpts; if the excerpts are insufficient, say so honestly.",
	UserRefPrefix:      "Reference excerpts:\n",
	UserQuestionPrefix: "\nVisitor question: ",
	ErrLLMFailed:       "Model generation failed. Please try again later.",
	AttachmentsHeading: "Attachments",
	DownloadAttachment: "Download",
}

// normalizePublicLocale 将原始语言标签归一化为公开页支持的 zh-CN 或 en-US，无法识别时返回空字符串。
func normalizePublicLocale(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "en") {
		return LocaleEN
	}
	if strings.HasPrefix(v, "zh") {
		return LocaleZH
	}
	return ""
}

// langPreference 表示 Accept-Language 中的一项候选语言及其权重与原始顺序。
type langPreference struct {
	// locale 归一化后的受支持语言标识。
	locale string
	// q 语言权重，缺省为 1.0。
	q float64
	// order 该项在原始请求头中的出现顺序，权重相同时用于稳定排序。
	order int
}

// parseAcceptLanguage 解析 Accept-Language，返回权重最高的受支持公开页语言。
func parseAcceptLanguage(header string) string {
	if strings.TrimSpace(header) == "" {
		return ""
	}
	prefs := []langPreference{}
	parts := strings.Split(header, ",")
	for idx, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		segs := strings.Split(part, ";")
		tag := strings.TrimSpace(segs[0])
		loc := normalizePublicLocale(tag)
		if loc == "" {
			continue
		}
		q := 1.0
		for _, seg := range segs[1:] {
			seg = strings.TrimSpace(seg)
			if strings.HasPrefix(strings.ToLower(seg), "q=") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(seg[2:]), 64); err == nil {
					q = parsed
				}
			}
		}
		if q <= 0 {
			continue
		}
		prefs = append(prefs, langPreference{locale: loc, q: q, order: idx})
	}
	if len(prefs) == 0 {
		return ""
	}
	sort.Slice(prefs, func(i, j int) bool {
		if prefs[i].q != prefs[j].q {
			return prefs[i].q > prefs[j].q
		}
		return prefs[i].order < prefs[j].order
	})
	return prefs[0].locale
}

// resolvePublicLocale 解析公开页最终语言：查询参数 lang > locale Cookie > Accept-Language > 默认 zh-CN。
func resolvePublicLocale(r *http.Request) string {
	if r != nil {
		if loc := normalizePublicLocale(r.URL.Query().Get("lang")); loc != "" {
			return loc
		}
		if c, err := r.Cookie("locale"); err == nil {
			if loc := normalizePublicLocale(c.Value); loc != "" {
				return loc
			}
		}
		if loc := parseAcceptLanguage(r.Header.Get("Accept-Language")); loc != "" {
			return loc
		}
	}
	return LocaleZH
}

// getPublicTexts 按语言返回公开站点文案表，非英文时回退中文。
func getPublicTexts(locale string) publicTexts {
	if normalizePublicLocale(locale) == LocaleEN {
		return textsEN
	}
	return textsZH
}
