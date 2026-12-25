package security

import (
	"math"
	"regexp"
	"strings"
	"time"
)

const (
	SeverityHigh   = "high"
	SeverityMedium = "medium"
	SeverityLow    = "low"
)

// Finding 描述单处敏感信息命中（严禁回传原始明文）。
type Finding struct {
	RuleID        string `json:"rule_id"`
	Label         string `json:"label"`
	Severity      string `json:"severity"`
	Line          int    `json:"line"`
	Column        int    `json:"column"`
	MaskedPreview string `json:"masked_preview"`
}

// ScanResult 汇总扫描结果与耗时。
type ScanResult struct {
	State    string    `json:"state"` // clean | warning
	Findings []Finding `json:"findings"`
	ScanMs   int64     `json:"scan_ms"`
}

// HasBlockingFindings 判断是否存在 high/medium 级别命中。
func (r ScanResult) HasBlockingFindings() bool {
	for _, f := range r.Findings {
		if f.Severity == SeverityHigh || f.Severity == SeverityMedium {
			return true
		}
	}
	return false
}

type rule struct {
	id       string
	label    string
	severity string
	re       *regexp.Regexp
}

var compiledRules = []rule{
	// Private keys (PEM)
	{"pem_private_key", "PEM 私钥", SeverityHigh, regexp.MustCompile(`-----BEGIN (?:RSA |EC |DSA |OPENSSH |PGP |ENCRYPTED )?PRIVATE KEY-----`)},
	// Cloud providers
	{"aws_access_key", "AWS Access Key ID", SeverityHigh, regexp.MustCompile(`\b(?:AKIA|ASIA|ABIA|ACCA)[0-9A-Z]{16}\b`)},
	{"aws_secret_key", "AWS Secret Access Key", SeverityHigh, regexp.MustCompile(`(?i)aws_secret_access_key\s*[:=]\s*['"]?[A-Za-z0-9/+=]{40}['"]?`)},
	{"aliyun_ak", "阿里云 AccessKey ID", SeverityHigh, regexp.MustCompile(`\bLTAI[a-zA-Z0-9]{12,24}\b`)},
	{"tencent_ak", "腾讯云 SecretId", SeverityHigh, regexp.MustCompile(`\bAKID[a-zA-Z0-9]{13,36}\b`)},
	{"gcp_api_key", "Google / Gemini API Key", SeverityHigh, regexp.MustCompile(`\bAIza[0-9A-Za-z\-_]{35}\b`)},
	{"azure_storage_key", "Azure Storage AccountKey", SeverityHigh, regexp.MustCompile(`(?i)AccountKey=[A-Za-z0-9+/=]{44,}`)},
	{"azure_sas", "Azure SAS Token", SeverityHigh, regexp.MustCompile(`[?&]sig=[A-Za-z0-9%+/=]{32,}`)},
	{"digitalocean_pat", "DigitalOcean Token", SeverityHigh, regexp.MustCompile(`\bdop_v1_[a-f0-9]{64}\b`)},
	{"digitalocean_oauth", "DigitalOcean OAuth", SeverityHigh, regexp.MustCompile(`\bdoo_v1_[a-f0-9]{64}\b`)},
	{"supabase_pat", "Supabase Access Token", SeverityHigh, regexp.MustCompile(`\bsbp_[a-f0-9]{40}\b`)},
	{"vercel_token", "Vercel Token", SeverityHigh, regexp.MustCompile(`\bvercel_[A-Za-z0-9]{20,}\b`)},
	{"flyio_token", "Fly.io Token", SeverityHigh, regexp.MustCompile(`\bFlyV1\s+[A-Za-z0-9+/=._-]{24,}\b`)},
	{"cloudflare_api_token", "Cloudflare Token", SeverityMedium, regexp.MustCompile(`(?i)(?:cf|cloudflare)[_-]?(?:api[_-]?)?token\s*[:=]\s*['"]?[A-Za-z0-9_-]{32,}['"]?`)},
	{"heroku_api_key", "Heroku API Key", SeverityMedium, regexp.MustCompile(`(?i)heroku[_-]?api[_-]?key\s*[:=]\s*['"]?[0-9a-f-]{36}['"]?`)},
	// VCS / CI / Package managers
	{"github_pat_classic", "GitHub Token", SeverityHigh, regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{36,}\b`)},
	{"github_pat_fine", "GitHub Fine-Grained PAT", SeverityHigh, regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{60,}\b`)},
	{"gitlab_pat", "GitLab PAT", SeverityHigh, regexp.MustCompile(`\bglpat-[A-Za-z0-9\-_]{20,}\b`)},
	{"gitlab_runner", "GitLab Runner Token", SeverityHigh, regexp.MustCompile(`\bglrt-[A-Za-z0-9\-_]{20,}\b`)},
	{"npm_token", "npm Access Token", SeverityHigh, regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
	{"pypi_token", "PyPI API Token", SeverityHigh, regexp.MustCompile(`\bpypi-[A-Za-z0-9\-_]{32,}\b`)},
	{"docker_pat", "Docker Hub PAT", SeverityHigh, regexp.MustCompile(`\bdckr_pat_[A-Za-z0-9\-_]{20,}\b`)},
	{"rubygems_key", "RubyGems API Key", SeverityHigh, regexp.MustCompile(`\brubygems_[a-f0-9]{48}\b`)},
	{"nuget_key", "NuGet API Key", SeverityHigh, regexp.MustCompile(`\boy2[a-z0-9]{43}\b`)},
	// AI / LLM providers
	{"openai_key", "OpenAI API Key", SeverityHigh, regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9\-_]{24,}\b`)},
	{"anthropic_key", "Anthropic API Key", SeverityHigh, regexp.MustCompile(`\bsk-ant-[A-Za-z0-9\-_]{24,}\b`)},
	{"openrouter_key", "OpenRouter API Key", SeverityHigh, regexp.MustCompile(`\bsk-or-v1-[a-f0-9]{48,}\b`)},
	{"huggingface_token", "HuggingFace Token", SeverityHigh, regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}\b`)},
	{"groq_key", "Groq API Key", SeverityHigh, regexp.MustCompile(`\bgsk_[A-Za-z0-9]{40,}\b`)},
	{"replicate_token", "Replicate API Token", SeverityHigh, regexp.MustCompile(`\br8_[A-Za-z0-9]{32,}\b`)},
	{"xai_key", "xAI API Key", SeverityHigh, regexp.MustCompile(`\bxai-[A-Za-z0-9]{32,}\b`)},
	// Messaging, Payments & SaaS
	{"synapwiki_pat", "SynapWiki PAT", SeverityHigh, regexp.MustCompile(`\bsw_pat_[A-Za-z0-9\-_]{20,}\b`)},
	{"slack_token", "Slack Token", SeverityHigh, regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z\-]{10,}\b`)},
	{"slack_webhook", "Slack Webhook URL", SeverityHigh, regexp.MustCompile(`https://hooks\.slack\.com/services/T[A-Z0-9]+/B[A-Z0-9]+/[A-Za-z0-9]+`)},
	{"discord_webhook", "Discord Webhook URL", SeverityHigh, regexp.MustCompile(`https://discord(?:app)?\.com/api/webhooks/\d+/[A-Za-z0-9_-]+`)},
	{"telegram_bot", "Telegram Bot Token", SeverityHigh, regexp.MustCompile(`\b\d{8,10}:AA[A-Za-z0-9_-]{33}\b`)},
	{"stripe_live_key", "Stripe Live Key", SeverityHigh, regexp.MustCompile(`\b(?:sk|rk)_live_[0-9a-zA-Z]{24,}\b`)},
	{"stripe_webhook", "Stripe Webhook Secret", SeverityHigh, regexp.MustCompile(`\bwhsec_[0-9a-zA-Z]{24,}\b`)},
	{"twilio_api_key", "Twilio API Key", SeverityHigh, regexp.MustCompile(`\bSK[0-9a-fA-F]{32}\b`)},
	{"twilio_sid", "Twilio Account SID", SeverityMedium, regexp.MustCompile(`\bAC[0-9a-fA-F]{32}\b`)},
	{"sendgrid_key", "SendGrid API Key", SeverityHigh, regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}\b`)},
	{"mailgun_key", "Mailgun API Key", SeverityHigh, regexp.MustCompile(`\bkey-[0-9a-zA-Z]{32}\b`)},
	{"shopify_token", "Shopify Token", SeverityHigh, regexp.MustCompile(`\bshp(?:at|ss|ca|pa)_[a-fA-F0-9]{32}\b`)},
	{"linear_key", "Linear API Key", SeverityHigh, regexp.MustCompile(`\blin_api_[A-Za-z0-9]{32,}\b`)},
	{"notion_token", "Notion Integration Token", SeverityHigh, regexp.MustCompile(`\b(?:secret_[A-Za-z0-9]{43}|ntn_[A-Za-z0-9]{40,})\b`)},
	{"datadog_key", "Datadog API Key", SeverityMedium, regexp.MustCompile(`(?i)dd[_-]?api[_-]?key\s*[:=]\s*['"]?[a-f0-9]{32}['"]?`)},
	{"sentry_dsn", "Sentry DSN", SeverityMedium, regexp.MustCompile(`https://[a-f0-9]{32}@[a-z0-9.-]+\.ingest\.sentry\.io/\d+`)},
	{"grafana_token", "Grafana Service Token", SeverityHigh, regexp.MustCompile(`\bglsa_[A-Za-z0-9_]{32,}\b`)},
	{"hashicorp_vault", "Vault Token", SeverityHigh, regexp.MustCompile(`\bhvs\.[A-Za-z0-9_-]{24,}\b`)},
	{"jwt_token", "JWT Token", SeverityMedium, regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)},
	// Database & Auth DSNs
	{"db_dsn_password", "数据库连接串（含口令）", SeverityHigh, regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|redis(?:s)?|amqps?)://[^:\s/]+:[^@\s]+@[^\s"'<>]+`)},
	{"generic_secret_assign", "硬编码密钥/口令赋值", SeverityMedium, regexp.MustCompile(`(?i)\b(?:password|passwd|secret|api_key|apikey|access_token|private_key)\s*[:=]\s*['"][^'"\s]{12,}['"]`)},
	{"bearer_header", "硬编码 Bearer Token", SeverityMedium, regexp.MustCompile(`(?i)Authorization:\s*Bearer\s+[A-Za-z0-9\-._~+/]{20,}=*`)},
	// Private IPv4 (low severity hint, non-blocking)
	{"private_ipv4", "内网私网 IP 地址", SeverityLow, regexp.MustCompile(`\b(?:10\.(?:\d{1,3}\.){2}\d{1,3}|172\.(?:1[6-9]|2\d|3[0-1])\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3})\b`)},
}

var (
	reEntropyCandidate = regexp.MustCompile(`[A-Za-z0-9+/=_\-]{20,}`)
	reUUIDLike         = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	rePureHex          = regexp.MustCompile(`^[0-9a-fA-F]+$`)
)

// ShannonEntropy 计算字符串香农熵（bits/char）。
func ShannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	freq := map[rune]int{}
	total := 0
	for _, r := range s {
		freq[r]++
		total++
	}
	var h float64
	ft := float64(total)
	for _, c := range freq {
		p := float64(c) / ft
		h -= p * math.Log2(p)
	}
	return h
}

// Mask 保留极短首尾并隐藏主体，避免泄露明文。
func Mask(raw string) string {
	s := strings.TrimSpace(raw)
	n := len(s)
	if n <= 8 {
		return "****"
	}
	if n <= 16 {
		return s[:2] + "****" + s[n-2:]
	}
	return s[:4] + "****" + s[n-4:]
}

func isPlaceholder(raw string) bool {
	lower := strings.ToLower(raw)
	for _, p := range []string{"change_me", "your_", "replace-with", "xxxxxxxx", "example", "<token>", "<secret>", "<password>", "${", "{{", "redacted"} {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

type span struct {
	line  int
	start int
	end   int
}

// Scan 扫描文本中的硬编码凭证、DSN、私网 IP 及高熵随机串。
func Scan(text string) ScanResult {
	start := time.Now()
	findings := []Finding{}
	seenSpan := map[span]bool{}

	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for idx, line := range lines {
		lineNo := idx + 1
		if line == "" {
			continue
		}
		for _, r := range compiledRules {
			locs := r.re.FindAllStringIndex(line, -1)
			for _, loc := range locs {
				raw := line[loc[0]:loc[1]]
				if isPlaceholder(raw) {
					continue
				}
				// 跳过本地测试回环占位示例或纯注释
				if r.id == "db_dsn_password" && (strings.Contains(raw, ":CHANGE_ME@") || strings.Contains(raw, ":password@") || strings.Contains(raw, ":pass@")) {
					continue
				}
				sp := span{lineNo, loc[0], loc[1]}
				if seenSpan[sp] {
					continue
				}
				seenSpan[sp] = true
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

		// 高熵串补充检测：H > 4.5 && len >= 20，跳过 URL、路径、UUID 与纯 hex SHA
		if strings.Contains(line, "http://") || strings.Contains(line, "https://") {
			continue
		}
		for _, loc := range reEntropyCandidate.FindAllStringIndex(line, -1) {
			cand := line[loc[0]:loc[1]]
			if len(cand) < 20 || len(cand) > 256 || isPlaceholder(cand) || reUUIDLike.MatchString(cand) || rePureHex.MatchString(cand) {
				continue
			}
			// 跳过 snake_case/kebab-case 标识符或包含明显单词连字符的常规文档标识
			if !hasMixedClasses(cand) {
				continue
			}
			if ShannonEntropy(cand) <= 4.5 {
				continue
			}
			if overlapsAny(seenSpan, lineNo, loc[0], loc[1]) {
				continue
			}
			seenSpan[span{lineNo, loc[0], loc[1]}] = true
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

	state := "clean"
	if len(findings) > 0 {
		state = "warning"
	}
	return ScanResult{
		State:    state,
		Findings: findings,
		ScanMs:   time.Since(start).Milliseconds(),
	}
}

func overlapsAny(seen map[span]bool, line, start, end int) bool {
	for sp := range seen {
		if sp.line == line && start < sp.end && end > sp.start {
			return true
		}
	}
	return false
}

func hasMixedClasses(s string) bool {
	hasUpper, hasLower, hasDigit := false, false, false
	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z':
			hasUpper = true
		case r >= 'a' && r <= 'z':
			hasLower = true
		case r >= '0' && r <= '9':
			hasDigit = true
		}
	}
	classes := 0
	if hasUpper {
		classes++
	}
	if hasLower {
		classes++
	}
	if hasDigit {
		classes++
	}
	return classes >= 3
}
