package security

import (
	"fmt"
	"strings"

	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
)

// RedactText 将高/中危敏感串替换为占位符 [REDACTED_SECRET_n]（不落库不写日志）。
func RedactText(input string) (redacted string, count int) {
	if input == "" {
		return input, 0
	}
	out := input
	counter := 0
	seen := map[string]string{}

	replaceMatch := func(raw string) string {
		if isPlaceholder(raw) {
			return raw
		}
		if ph, ok := seen[raw]; ok {
			return ph
		}
		counter++
		ph := fmt.Sprintf("[REDACTED_SECRET_%d]", counter)
		seen[raw] = ph
		return ph
	}

	for _, r := range compiledRules {
		if r.severity == SeverityLow {
			continue
		}
		out = r.re.ReplaceAllStringFunc(out, func(raw string) string {
			if r.id == "db_dsn_password" && (strings.Contains(raw, ":CHANGE_ME@") || strings.Contains(raw, ":password@") || strings.Contains(raw, ":pass@")) {
				return raw
			}
			return replaceMatch(raw)
		})
	}

	// 高熵串脱敏（跳过 URL 行避免破坏链接）
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		if strings.Contains(line, "http://") || strings.Contains(line, "https://") {
			continue
		}
		lines[i] = reEntropyCandidate.ReplaceAllStringFunc(line, func(cand string) string {
			if len(cand) < 20 || len(cand) > 256 || isPlaceholder(cand) || reUUIDLike.MatchString(cand) || rePureHex.MatchString(cand) {
				return cand
			}
			if !hasMixedClasses(cand) || ShannonEntropy(cand) <= 4.5 {
				return cand
			}
			return replaceMatch(cand)
		})
	}
	return strings.Join(lines, "\n"), counter
}

// RedactMessages 对发往云端 LLM 的全部消息执行动态脱敏。
func RedactMessages(messages []llm.Message) (out []llm.Message, totalRedacted int) {
	out = make([]llm.Message, len(messages))
	for i, m := range messages {
		red, n := RedactText(m.Content)
		totalRedacted += n
		out[i] = llm.Message{Role: m.Role, Content: red}
	}
	return out, totalRedacted
}
