package publicsite

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
)

const (
	LocaleZH = "zh-CN"
	LocaleEN = "en-US"
)

type publicTexts struct {
	Lang               string
	ModeToggle         string
	LangToggle         string
	LangToggleTitle    string
	NextLang           string
	BlogNav            string
	NoPublicDocs       string
	BlogTitleSuffix    string
	BlogHeadingSuffix  string
	ReadMinutesPrefix  string
	ReadMinutesSuffix  string
	NoBlogPosts        string
	ShareTitle         string
	ShareNotFound      string
	ShareAIHeading     string
	ShareAIPlaceholder string
	ShareAISubmit      string
	ShareAILoading     string
	ShareAIError       string
	PwdTitle           string
	PwdHeader          string
	PwdHeading         string
	PwdPlaceholder     string
	PwdSubmit          string
	PwdError           string
	WidgetOpenBtn      string
	WidgetOpenSite     string
	WidgetPlaceholder  string
	WidgetNoResults    string
	WidgetFailed       string
	ErrRateLimited     string
	ErrDailyTokenCap   string
	ErrAIUnavailable   string
	ErrShareNotFound   string
	ErrAIQADisabled    string
	ErrShareAuthReq    string
	ErrInvalidJSON     string
	ErrInvalidQuestion string
	NoAnswerText       string
	ErrNoChatModel     string
	SystemPrompt       string
	UserRefPrefix      string
	UserQuestionPrefix string
	ErrLLMFailed       string
}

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
}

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
}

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

type langPreference struct {
	locale string
	q      float64
	order  int
}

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

// resolvePublicLocale resolves the effective public page locale:
// ?lang= query > locale cookie > Accept-Language header > zh-CN.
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

func getPublicTexts(locale string) publicTexts {
	if normalizePublicLocale(locale) == LocaleEN {
		return textsEN
	}
	return textsZH
}
