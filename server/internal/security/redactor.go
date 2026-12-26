// 本文件提供面向云端 LLM 调用的敏感文本与消息动态脱敏逻辑。
package security

import (
	"fmt"
	"strings"

	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
)

// RedactText 将高/中危敏感串替换为占位符 [REDACTED_SECRET_n]（不落库不写日志）。
func RedactText(input string) (redacted string, count int) {
	// 空字符串无需扫描和替换，直接原样返回且计数为 0。
	if input == "" {
		return input, 0
	}
	// 保存脱敏处理过程中的文本结果。
	out := input
	// 记录唯一敏感串的编号计数，用于生成递增占位符与返回脱敏数量。
	counter := 0
	// 记录已脱敏原文到占位符的映射，确保同一敏感串在本次文本中复用相同占位符。
	seen := map[string]string{}

	// replaceMatch 将单个敏感命中串映射为稳定的脱敏占位符，占位示例文本会被原样跳过。
	replaceMatch := func(raw string) string {
		// 若命中串本身属于已知占位符或模板变量，则不做替换。
		if isPlaceholder(raw) {
			return raw
		}
		// 若该敏感串此前已分配占位符，直接复用以保持上下文指代一致。
		if ph, ok := seen[raw]; ok {
			return ph
		}
		// 为新的唯一敏感串递增序号。
		counter++
		// 构造形如 [REDACTED_SECRET_n] 的占位符字符串。
		ph := fmt.Sprintf("[REDACTED_SECRET_%d]", counter)
		// 缓存原文与占位符的映射关系。
		seen[raw] = ph
		// 返回生成的占位符。
		return ph
	}

	// 按预编译规则顺序扫描并替换高危与中危敏感串。
	for _, r := range compiledRules {
		// 低危规则（如内网私网 IP）仅作提示，不参与动态脱敏替换。
		if r.severity == SeverityLow {
			continue
		}
		// 使用规则正则替换全部匹配子串。
		out = r.re.ReplaceAllStringFunc(out, func(raw string) string {
			// 数据库连接串中包含常见示例口令时视为占位示例，保留原文不脱敏。
			if r.id == "db_dsn_password" && (strings.Contains(raw, ":CHANGE_ME@") || strings.Contains(raw, ":password@") || strings.Contains(raw, ":pass@")) {
				return raw
			}
			// 交由统一映射函数执行占位符替换。
			return replaceMatch(raw)
		})
	}

	// 按行执行高熵随机串脱敏（跳过包含 URL 的行以避免破坏链接地址）。
	lines := strings.Split(out, "\n")
	// 遍历每一行检查候选高熵串。
	for i, line := range lines {
		// 包含 HTTP/HTTPS 协议标记的行直接跳过，防止误替换 URL 路径或查询串。
		if strings.Contains(line, "http://") || strings.Contains(line, "https://") {
			continue
		}
		// 查找并按条件替换当前行中的高熵候选令牌。
		lines[i] = reEntropyCandidate.ReplaceAllStringFunc(line, func(cand string) string {
			// 跳过长度不在 [20, 256] 区间、已知占位符、UUID 格式或纯十六进制字符串。
			if len(cand) < 20 || len(cand) > 256 || isPlaceholder(cand) || reUUIDLike.MatchString(cand) || rePureHex.MatchString(cand) {
				return cand
			}
			// 仅对同时包含三类字符（大小写字母与数字）且香农熵大于 4.5 的候选串执行脱敏。
			if !hasMixedClasses(cand) || ShannonEntropy(cand) <= 4.5 {
				return cand
			}
			// 满足高熵特征，替换为统一占位符。
			return replaceMatch(cand)
		})
	}
	// 将脱敏后的各行重新拼回完整文本并返回替换的唯一敏感串数量。
	return strings.Join(lines, "\n"), counter
}

// RedactMessages 对发往云端 LLM 的全部消息执行动态脱敏。
func RedactMessages(messages []llm.Message) (out []llm.Message, totalRedacted int) {
	// 按输入消息数量预分配输出切片，保持消息顺序不变。
	out = make([]llm.Message, len(messages))
	// 逐条对消息正文执行脱敏，保留原始角色标识。
	for i, m := range messages {
		// 对当前消息内容执行敏感串脱敏。
		red, n := RedactText(m.Content)
		// 累加本条消息中替换的唯一敏感串数量。
		totalRedacted += n
		// 写入仅正文被替换为脱敏结果的新消息副本，避免原地修改入参切片。
		out[i] = llm.Message{Role: m.Role, Content: red}
	}
	// 返回脱敏后的消息切片与累计替换总数。
	return out, totalRedacted
}
