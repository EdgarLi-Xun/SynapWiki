// Package security 提供敏感信息扫描、动态脱敏与空间级安全策略解析能力。
package security

import (
	"math"
	"regexp"
	"strings"
	"time"
)

// 敏感信息命中风险等级常量。
const (
	// SeverityHigh 表示高危凭证命中（会阻断保存或触发脱敏）。
	SeverityHigh = "high"
	// SeverityMedium 表示中危凭证或高熵密钥串命中（会阻断保存或触发脱敏）。
	SeverityMedium = "medium"
	// SeverityLow 表示低危提示信息（如内网 IP，不阻断且不脱敏）。
	SeverityLow = "low"
)

// Finding 描述单处敏感信息命中（严禁回传原始明文）。
type Finding struct {
	// RuleID 表示命中的检测规则唯一标识。
	RuleID string `json:"rule_id"`
	// Label 表示用于前端展示的规则中文标签。
	Label string `json:"label"`
	// Severity 表示命中风险等级，取值为 high、medium 或 low。
	Severity string `json:"severity"`
	// Line 表示命中所在的 1 起始行号。
	Line int `json:"line"`
	// Column 表示命中起始位置的 1 起始字节列号。
	Column int `json:"column"`
	// MaskedPreview 表示脱敏掩码后的短预览文本，不包含完整明文。
	MaskedPreview string `json:"masked_preview"`
}

// ScanResult 汇总扫描结果与耗时。
type ScanResult struct {
	// State 表示整体扫描状态，取值为 "clean"（无命中）或 "warning"（存在至少一处命中）。
	State string `json:"state"` // clean | warning
	// Findings 表示按扫描顺序收集的命中列表，无命中时为空切片。
	Findings []Finding `json:"findings"`
	// ScanMs 表示本次扫描耗时，单位为毫秒。
	ScanMs int64 `json:"scan_ms"`
}

// HasBlockingFindings 判断是否存在 high/medium 级别命中。
func (r ScanResult) HasBlockingFindings() bool {
	// 遍历全部命中记录检查风险等级。
	for _, f := range r.Findings {
		// 存在任意高危或中危命中即视为阻断性命中。
		if f.Severity == SeverityHigh || f.Severity == SeverityMedium {
			return true
		}
	}
	// 全部命中均为低危或列表为空时返回 false。
	return false
}

// rule 定义单条基于正则表达式的敏感信息检测规则。
type rule struct {
	// id 表示规则唯一标识符。
	id string
	// label 表示规则可读名称。
	label string
	// severity 表示命中后的风险等级（high、medium 或 low）。
	severity string
	// re 表示预先编译好的匹配正则表达式。
	re *regexp.Regexp
}

// compiledRules 保存全部预编译的敏感信息正则检测规则。
var compiledRules = []rule{
	// 私钥文件头（PEM 格式，高危）。
	{"pem_private_key", "PEM 私钥", SeverityHigh, regexp.MustCompile(`-----BEGIN (?:RSA |EC |DSA |OPENSSH |PGP |ENCRYPTED )?PRIVATE KEY-----`)},
	// 云服务商访问凭证。
	// AWS Access Key ID（高危）。
	{"aws_access_key", "AWS Access Key ID", SeverityHigh, regexp.MustCompile(`\b(?:AKIA|ASIA|ABIA|ACCA)[0-9A-Z]{16}\b`)},
	// AWS Secret Access Key 赋值（高危）。
	{"aws_secret_key", "AWS Secret Access Key", SeverityHigh, regexp.MustCompile(`(?i)aws_secret_access_key\s*[:=]\s*['"]?[A-Za-z0-9/+=]{40}['"]?`)},
	// 阿里云 AccessKey ID（高危）。
	{"aliyun_ak", "阿里云 AccessKey ID", SeverityHigh, regexp.MustCompile(`\bLTAI[a-zA-Z0-9]{12,24}\b`)},
	// 腾讯云 SecretId（高危）。
	{"tencent_ak", "腾讯云 SecretId", SeverityHigh, regexp.MustCompile(`\bAKID[a-zA-Z0-9]{13,36}\b`)},
	// Google / Gemini API Key（高危）。
	{"gcp_api_key", "Google / Gemini API Key", SeverityHigh, regexp.MustCompile(`\bAIza[0-9A-Za-z\-_]{35}\b`)},
	// Azure Storage AccountKey（高危）。
	{"azure_storage_key", "Azure Storage AccountKey", SeverityHigh, regexp.MustCompile(`(?i)AccountKey=[A-Za-z0-9+/=]{44,}`)},
	// Azure SAS 查询签名令牌（高危）。
	{"azure_sas", "Azure SAS Token", SeverityHigh, regexp.MustCompile(`[?&]sig=[A-Za-z0-9%+/=]{32,}`)},
	// DigitalOcean 个人访问令牌（高危）。
	{"digitalocean_pat", "DigitalOcean Token", SeverityHigh, regexp.MustCompile(`\bdop_v1_[a-f0-9]{64}\b`)},
	// DigitalOcean OAuth 令牌（高危）。
	{"digitalocean_oauth", "DigitalOcean OAuth", SeverityHigh, regexp.MustCompile(`\bdoo_v1_[a-f0-9]{64}\b`)},
	// Supabase 个人访问令牌（高危）。
	{"supabase_pat", "Supabase Access Token", SeverityHigh, regexp.MustCompile(`\bsbp_[a-f0-9]{40}\b`)},
	// Vercel 访问令牌（高危）。
	{"vercel_token", "Vercel Token", SeverityHigh, regexp.MustCompile(`\bvercel_[A-Za-z0-9]{20,}\b`)},
	// Fly.io 访问令牌（高危）。
	{"flyio_token", "Fly.io Token", SeverityHigh, regexp.MustCompile(`\bFlyV1\s+[A-Za-z0-9+/=._-]{24,}\b`)},
	// Cloudflare API Token 赋值（中危）。
	{"cloudflare_api_token", "Cloudflare Token", SeverityMedium, regexp.MustCompile(`(?i)(?:cf|cloudflare)[_-]?(?:api[_-]?)?token\s*[:=]\s*['"]?[A-Za-z0-9_-]{32,}['"]?`)},
	// Heroku API Key 赋值（中危）。
	{"heroku_api_key", "Heroku API Key", SeverityMedium, regexp.MustCompile(`(?i)heroku[_-]?api[_-]?key\s*[:=]\s*['"]?[0-9a-f-]{36}['"]?`)},
	// 代码托管、CI 与包管理器凭证。
	// GitHub 经典访问令牌（高危）。
	{"github_pat_classic", "GitHub Token", SeverityHigh, regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{36,}\b`)},
	// GitHub 细粒度个人访问令牌（高危）。
	{"github_pat_fine", "GitHub Fine-Grained PAT", SeverityHigh, regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{60,}\b`)},
	// GitLab 个人访问令牌（高危）。
	{"gitlab_pat", "GitLab PAT", SeverityHigh, regexp.MustCompile(`\bglpat-[A-Za-z0-9\-_]{20,}\b`)},
	// GitLab Runner 注册或认证令牌（高危）。
	{"gitlab_runner", "GitLab Runner Token", SeverityHigh, regexp.MustCompile(`\bglrt-[A-Za-z0-9\-_]{20,}\b`)},
	// npm 访问令牌（高危）。
	{"npm_token", "npm Access Token", SeverityHigh, regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
	// PyPI API 令牌（高危）。
	{"pypi_token", "PyPI API Token", SeverityHigh, regexp.MustCompile(`\bpypi-[A-Za-z0-9\-_]{32,}\b`)},
	// Docker Hub 个人访问令牌（高危）。
	{"docker_pat", "Docker Hub PAT", SeverityHigh, regexp.MustCompile(`\bdckr_pat_[A-Za-z0-9\-_]{20,}\b`)},
	// RubyGems API Key（高危）。
	{"rubygems_key", "RubyGems API Key", SeverityHigh, regexp.MustCompile(`\brubygems_[a-f0-9]{48}\b`)},
	// NuGet API Key（高危）。
	{"nuget_key", "NuGet API Key", SeverityHigh, regexp.MustCompile(`\boy2[a-z0-9]{43}\b`)},
	// AI 与大语言模型服务商凭证。
	// OpenAI API Key（高危）。
	{"openai_key", "OpenAI API Key", SeverityHigh, regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9\-_]{24,}\b`)},
	// Anthropic API Key（高危）。
	{"anthropic_key", "Anthropic API Key", SeverityHigh, regexp.MustCompile(`\bsk-ant-[A-Za-z0-9\-_]{24,}\b`)},
	// OpenRouter API Key（高危）。
	{"openrouter_key", "OpenRouter API Key", SeverityHigh, regexp.MustCompile(`\bsk-or-v1-[a-f0-9]{48,}\b`)},
	// HuggingFace 访问令牌（高危）。
	{"huggingface_token", "HuggingFace Token", SeverityHigh, regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}\b`)},
	// Groq API Key（高危）。
	{"groq_key", "Groq API Key", SeverityHigh, regexp.MustCompile(`\bgsk_[A-Za-z0-9]{40,}\b`)},
	// Replicate API 令牌（高危）。
	{"replicate_token", "Replicate API Token", SeverityHigh, regexp.MustCompile(`\br8_[A-Za-z0-9]{32,}\b`)},
	// xAI API Key（高危）。
	{"xai_key", "xAI API Key", SeverityHigh, regexp.MustCompile(`\bxai-[A-Za-z0-9]{32,}\b`)},
	// 消息协作、支付、监控与 SaaS 平台凭证。
	// SynapWiki 个人访问令牌（高危）。
	{"synapwiki_pat", "SynapWiki PAT", SeverityHigh, regexp.MustCompile(`\bsw_pat_[A-Za-z0-9\-_]{20,}\b`)},
	// Slack 令牌（高危）。
	{"slack_token", "Slack Token", SeverityHigh, regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z\-]{10,}\b`)},
	// Slack Webhook 地址（高危）。
	{"slack_webhook", "Slack Webhook URL", SeverityHigh, regexp.MustCompile(`https://hooks\.slack\.com/services/T[A-Z0-9]+/B[A-Z0-9]+/[A-Za-z0-9]+`)},
	// Discord Webhook 地址（高危）。
	{"discord_webhook", "Discord Webhook URL", SeverityHigh, regexp.MustCompile(`https://discord(?:app)?\.com/api/webhooks/\d+/[A-Za-z0-9_-]+`)},
	// Telegram Bot 令牌（高危）。
	{"telegram_bot", "Telegram Bot Token", SeverityHigh, regexp.MustCompile(`\b\d{8,10}:AA[A-Za-z0-9_-]{33}\b`)},
	// Stripe 线上环境密钥（高危）。
	{"stripe_live_key", "Stripe Live Key", SeverityHigh, regexp.MustCompile(`\b(?:sk|rk)_live_[0-9a-zA-Z]{24,}\b`)},
	// Stripe Webhook 签名密钥（高危）。
	{"stripe_webhook", "Stripe Webhook Secret", SeverityHigh, regexp.MustCompile(`\bwhsec_[0-9a-zA-Z]{24,}\b`)},
	// Twilio API Key（高危）。
	{"twilio_api_key", "Twilio API Key", SeverityHigh, regexp.MustCompile(`\bSK[0-9a-fA-F]{32}\b`)},
	// Twilio Account SID（中危）。
	{"twilio_sid", "Twilio Account SID", SeverityMedium, regexp.MustCompile(`\bAC[0-9a-fA-F]{32}\b`)},
	// SendGrid API Key（高危）。
	{"sendgrid_key", "SendGrid API Key", SeverityHigh, regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}\b`)},
	// Mailgun API Key（高危）。
	{"mailgun_key", "Mailgun API Key", SeverityHigh, regexp.MustCompile(`\bkey-[0-9a-zA-Z]{32}\b`)},
	// Shopify 访问令牌（高危）。
	{"shopify_token", "Shopify Token", SeverityHigh, regexp.MustCompile(`\bshp(?:at|ss|ca|pa)_[a-fA-F0-9]{32}\b`)},
	// Linear API Key（高危）。
	{"linear_key", "Linear API Key", SeverityHigh, regexp.MustCompile(`\blin_api_[A-Za-z0-9]{32,}\b`)},
	// Notion 集成访问令牌（高危）。
	{"notion_token", "Notion Integration Token", SeverityHigh, regexp.MustCompile(`\b(?:secret_[A-Za-z0-9]{43}|ntn_[A-Za-z0-9]{40,})\b`)},
	// Datadog API Key 赋值（中危）。
	{"datadog_key", "Datadog API Key", SeverityMedium, regexp.MustCompile(`(?i)dd[_-]?api[_-]?key\s*[:=]\s*['"]?[a-f0-9]{32}['"]?`)},
	// Sentry DSN 上报地址（中危）。
	{"sentry_dsn", "Sentry DSN", SeverityMedium, regexp.MustCompile(`https://[a-f0-9]{32}@[a-z0-9.-]+\.ingest\.sentry\.io/\d+`)},
	// Grafana 服务账户令牌（高危）。
	{"grafana_token", "Grafana Service Token", SeverityHigh, regexp.MustCompile(`\bglsa_[A-Za-z0-9_]{32,}\b`)},
	// HashiCorp Vault 令牌（高危）。
	{"hashicorp_vault", "Vault Token", SeverityHigh, regexp.MustCompile(`\bhvs\.[A-Za-z0-9_-]{24,}\b`)},
	// JWT 三段式令牌（中危）。
	{"jwt_token", "JWT Token", SeverityMedium, regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)},
	// 数据库连接串与通用认证凭证。
	// 包含账号口令的数据库连接串（高危）。
	{"db_dsn_password", "数据库连接串（含口令）", SeverityHigh, regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|redis(?:s)?|amqps?)://[^:\s/]+:[^@\s]+@[^\s"'<>]+`)},
	// 通用硬编码密钥或口令赋值表达式（中危）。
	{"generic_secret_assign", "硬编码密钥/口令赋值", SeverityMedium, regexp.MustCompile(`(?i)\b(?:password|passwd|secret|api_key|apikey|access_token|private_key)\s*[:=]\s*['"][^'"\s]{12,}['"]`)},
	// HTTP Authorization Bearer 请求头硬编码令牌（中危）。
	{"bearer_header", "硬编码 Bearer Token", SeverityMedium, regexp.MustCompile(`(?i)Authorization:\s*Bearer\s+[A-Za-z0-9\-._~+/]{20,}=*`)},
	// 内网私网 IPv4 地址（低危提示，不阻断且不脱敏）。
	{"private_ipv4", "内网私网 IP 地址", SeverityLow, regexp.MustCompile(`\b(?:10\.(?:\d{1,3}\.){2}\d{1,3}|172\.(?:1[6-9]|2\d|3[0-1])\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3})\b`)},
}

// 高熵检测与误报过滤所使用的预编译正则表达式。
var (
	// reEntropyCandidate 匹配长度不少于 20 的连续 Base64/URL 安全字符候选串。
	reEntropyCandidate = regexp.MustCompile(`[A-Za-z0-9+/=_\-]{20,}`)
	// reUUIDLike 匹配标准 UUID 文本，用于避免误报标识 ID。
	reUUIDLike = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	// rePureHex 匹配纯十六进制字符串，用于跳过普通哈希摘要。
	rePureHex = regexp.MustCompile(`^[0-9a-fA-F]+$`)
)

// ShannonEntropy 计算字符串香农熵（bits/char）。
func ShannonEntropy(s string) float64 {
	// 空字符串熵值为 0。
	if len(s) == 0 {
		return 0
	}
	// 统计每个 Unicode 字符的出现频次。
	freq := map[rune]int{}
	// 记录字符总数（按 rune 计数）。
	total := 0
	// 遍历输入字符串累加字符频次与总长度。
	for _, r := range s {
		freq[r]++
		total++
	}
	// 初始化累计香农熵值。
	var h float64
	// 提前将字符总数转为 float64，避免循环内重复转换。
	ft := float64(total)
	// 按信息熵公式 -Σ(p * log2(p)) 累加各项。
	for _, c := range freq {
		p := float64(c) / ft
		h -= p * math.Log2(p)
	}
	// 返回香农熵结果（单位：bits/char）。
	return h
}

// Mask 保留极短首尾并隐藏主体，避免泄露明文。
func Mask(raw string) string {
	// 去除首尾空白字符后再计算掩码预览。
	s := strings.TrimSpace(raw)
	// 取去除空白后的字节长度用于分段掩码。
	n := len(s)
	// 长度不超过 8 时直接隐藏全部内容。
	if n <= 8 {
		return "****"
	}
	// 长度在 9 至 16 之间时仅保留首尾各 2 个字节。
	if n <= 16 {
		return s[:2] + "****" + s[n-2:]
	}
	// 长度大于 16 时仅保留首尾各 4 个字节。
	return s[:4] + "****" + s[n-4:]
}

// isPlaceholder 判断命中串是否包含常见占位符、示例文本或模板变量标记。
func isPlaceholder(raw string) bool {
	// 统一转为小写以进行大小写不敏感子串比对。
	lower := strings.ToLower(raw)
	// 遍历内置占位符关键词列表。
	for _, p := range []string{"change_me", "your_", "replace-with", "xxxxxxxx", "example", "<token>", "<secret>", "<password>", "${", "{{", "redacted"} {
		// 任意占位符关键词命中即认为是示例值。
		if strings.Contains(lower, p) {
			return true
		}
	}
	// 未命中任何占位符特征时返回 false。
	return false
}

// span 唯一标识单行内某处命中的字节区间，用于精确去重与重叠判断。
type span struct {
	// line 表示 1 起始行号。
	line int
	// start 表示起始字节偏移（含）。
	start int
	// end 表示结束字节偏移（不含）。
	end int
}

// Scan 扫描文本中的硬编码凭证、DSN、私网 IP 及高熵随机串。
func Scan(text string) ScanResult {
	// 记录开始时间以统计本次扫描耗时。
	start := time.Now()
	// 初始化命中列表为空切片，确保 JSON 序列化输出 [] 而非 null。
	findings := []Finding{}
	// 维护已记录命中区间集合，防止相同区间重复上报或被高熵检测重复命中。
	seenSpan := map[span]bool{}

	// 统一将 CRLF 换行规范化为 LF 后按行拆分。
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	// 逐行执行规则匹配与高熵串检测。
	for idx, line := range lines {
		// 计算面向用户的 1 起始行号。
		lineNo := idx + 1
		// 空行直接跳过。
		if line == "" {
			continue
		}
		// 首先使用全部预编译规则匹配当前行。
		for _, r := range compiledRules {
			// 查找当前规则在该行中的所有起止字节下标。
			locs := r.re.FindAllStringIndex(line, -1)
			// 遍历每处正则命中。
			for _, loc := range locs {
				// 截取命中的原始子串用于过滤与掩码生成。
				raw := line[loc[0]:loc[1]]
				// 跳过包含占位符标记的示例值。
				if isPlaceholder(raw) {
					continue
				}
				// 跳过数据库连接串中使用常见测试/示例口令的占位文本。
				if r.id == "db_dsn_password" && (strings.Contains(raw, ":CHANGE_ME@") || strings.Contains(raw, ":password@") || strings.Contains(raw, ":pass@")) {
					continue
				}
				// 构造命中区间标识用于精确去重。
				sp := span{lineNo, loc[0], loc[1]}
				// 相同行号和字节区间已命中过则跳过。
				if seenSpan[sp] {
					continue
				}
				// 标记该区间已被记录。
				seenSpan[sp] = true
				// 仅保存掩码预览文本和位置信息，严禁回传明文。
				findings = append(findings, Finding{
					RuleID:        r.id,
					Label:         r.label,
					Severity:      r.severity,
					Line:          lineNo,
					Column:        loc[0] + 1,
					MaskedPreview: Mask(raw),
				})
			}
		}

		// 高熵串补充检测：H > 4.5 且 len >= 20，跳过包含 URL 的行。
		if strings.Contains(line, "http://") || strings.Contains(line, "https://") {
			continue
		}
		// 遍历当前行中匹配候选字符集的全部子串位置。
		for _, loc := range reEntropyCandidate.FindAllStringIndex(line, -1) {
			// 提取候选字符串。
			cand := line[loc[0]:loc[1]]
			// 过滤长度越界（<20 或 >256）、占位符、UUID 及纯十六进制摘要。
			if len(cand) < 20 || len(cand) > 256 || isPlaceholder(cand) || reUUIDLike.MatchString(cand) || rePureHex.MatchString(cand) {
				continue
			}
			// 过滤不同时包含大写字母、小写字母与数字的常规标识符。
			if !hasMixedClasses(cand) {
				continue
			}
			// 过滤香农熵未超过 4.5 bits/char 的低随机度字符串。
			if ShannonEntropy(cand) <= 4.5 {
				continue
			}
			// 若与当前行已命中的规则区间存在重叠，则不重复上报。
			if overlapsAny(seenSpan, lineNo, loc[0], loc[1]) {
				continue
			}
			// 记录高熵命中区间。
			seenSpan[span{lineNo, loc[0], loc[1]}] = true
			// 追加中危高熵密钥串命中记录，仅保留掩码预览。
			findings = append(findings, Finding{
				RuleID:        "high_entropy_secret",
				Label:         "疑似高熵密钥串",
				Severity:      SeverityMedium,
				Line:          lineNo,
				Column:        loc[0] + 1,
				MaskedPreview: Mask(cand),
			})
		}
	}

	// 默认扫描状态为无命中（clean）。
	state := "clean"
	// 只要存在任意命中记录，即切换为告警状态（warning）。
	if len(findings) > 0 {
		state = "warning"
	}
	// 汇总扫描状态、命中列表与毫秒耗时后返回。
	return ScanResult{
		State:    state,
		Findings: findings,
		ScanMs:   time.Since(start).Milliseconds(),
	}
}

// overlapsAny 判断指定行上的字节区间 [start, end) 是否与已记录的任意命中区间重叠。
func overlapsAny(seen map[span]bool, line, start, end int) bool {
	// 遍历全部已记录命中区间。
	for sp := range seen {
		// 仅比对同一行，按半开区间相交条件判断是否存在重叠。
		if sp.line == line && start < sp.end && end > sp.start {
			return true
		}
	}
	// 未与任何已记录区间重叠时返回 false。
	return false
}

// hasMixedClasses 判断字符串是否同时包含大写字母、小写字母与数字三类 ASCII 字符。
func hasMixedClasses(s string) bool {
	// 初始化三类字符出现标志。
	hasUpper, hasLower, hasDigit := false, false, false
	// 遍历字符串检查字符类别。
	for _, r := range s {
		switch {
		// 命中大写 ASCII 字母。
		case r >= 'A' && r <= 'Z':
			hasUpper = true
		// 命中小写 ASCII 字母。
		case r >= 'a' && r <= 'z':
			hasLower = true
		// 命中 ASCII 数字。
		case r >= '0' && r <= '9':
			hasDigit = true
		}
	}
	// 统计实际出现的字符类别总数。
	classes := 0
	// 若存在大写字母则类别数加一。
	if hasUpper {
		classes++
	}
	// 若存在小写字母则类别数加一。
	if hasLower {
		classes++
	}
	// 若存在数字则类别数加一。
	if hasDigit {
		classes++
	}
	// 仅当三类字符同时存在时返回 true。
	return classes >= 3
}
