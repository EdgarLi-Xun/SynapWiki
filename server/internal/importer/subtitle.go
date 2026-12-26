// 文件说明：定义音视频转写接口，并将 .srt / .vtt 字幕文件解析为带时间戳的 Markdown 笔记。

package importer

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// Transcriber 抽象外部音视频 ASR 引擎接口（例如按需外挂 Whisper Sidecar 或云端语音 API）。
type Transcriber interface {
	// TranscribeToVTT 将输入音视频字节流转写为 WebVTT 格式文本。
	TranscribeToVTT(ctx context.Context, filename string, mediaData []byte) (string, error)
}

// 字幕解析所需的预编译正则表达式组。
var (
	// reCueTime 匹配 SRT/VTT 字幕时间轴行（支持可选小时段及逗号或句点毫秒分隔符）。
	reCueTime = regexp.MustCompile(`^(\d{1,2}:)?\d{2}:\d{2}[.,]\d{3}\s*-->\s*(\d{1,2}:)?\d{2}:\d{2}[.,]\d{3}`)
	// reVTTTag 匹配 WebVTT 内联样式或语音标记标签，用于清洗纯文本内容。
	reVTTTag = regexp.MustCompile(`<[^>]+>`)
)

// ParseSubtitleToMarkdown 将 .srt / .vtt 字幕解析为带时间戳的结构化 Markdown 笔记。
func ParseSubtitleToMarkdown(raw string) (string, error) {
	// 去除可能存在的 UTF-8 BOM 头。
	text := strings.TrimPrefix(raw, "\uFEFF")
	// 统一将 Windows CRLF 换行转换为 LF。
	text = strings.ReplaceAll(text, "\r\n", "\n")
	// 统一将旧式 CR 换行转换为 LF。
	text = strings.ReplaceAll(text, "\r", "\n")
	// 按换行符切分为逐行文本切片。
	lines := strings.Split(text, "\n")

	// cue 表示单条解析完成的字幕项。
	type cue struct {
		// start 归一化后的起始时间戳（HH:MM:SS）。
		start string
		// body 清洗内联标签并合并多行后的字幕正文。
		body string
	}
	// cues 存储所有有效字幕条目。
	cues := []cue{}
	// curStart 保存当前正在收集的字幕块起始时间戳。
	var curStart string
	// curLines 保存当前字幕块的多行原文。
	var curLines []string

	// flush 将当前缓冲的字幕块清洗后写入 cues 并重置缓冲状态。
	flush := func() {
		// 若缺少起始时间或正文行，仅清空当前状态后返回。
		if curStart == "" || len(curLines) == 0 {
			curStart = ""
			curLines = nil
			return
		}
		// 拼接多行正文、剥离 VTT 标签并去除首尾空白。
		joined := strings.TrimSpace(reVTTTag.ReplaceAllString(strings.Join(curLines, " "), ""))
		// 仅保留非空文本的字幕条目。
		if joined != "" {
			cues = append(cues, cue{start: curStart, body: joined})
		}
		// 重置当前字幕块缓冲变量。
		curStart = ""
		curLines = nil
	}

	// 逐行扫描字幕文本提取时间轴与对应正文。
	for _, rawLine := range lines {
		// 去除单行首尾空白字符。
		line := strings.TrimSpace(rawLine)
		// 遇到空行视为字幕块分隔，触发当前块落盘。
		if line == "" {
			flush()
			continue
		}
		// 跳过 WebVTT 文件头和 NOTE 注释行。
		if strings.HasPrefix(line, "WEBVTT") || strings.HasPrefix(line, "NOTE ") {
			continue
		}
		// 命中时间轴行时先冲刷上一块，再记录新块的起始时间。
		if reCueTime.MatchString(line) {
			flush()
			startRaw := strings.TrimSpace(strings.Split(line, "-->")[0])
			curStart = normalizeCueTime(startRaw)
			continue
		}
		// 尚未进入时间轴块时跳过非正文行。
		if curStart == "" {
			// 跳过 SRT 序号行
			continue
		}
		// 将字幕正文行追加到当前块缓冲切片。
		curLines = append(curLines, line)
	}
	// 处理文件末尾未以空行结束的最后一个字幕块。
	flush()

	// 未提取到任何有效时间轴字幕时返回中文错误提示。
	if len(cues) == 0 {
		return "", fmt.Errorf("未识别到有效的 .srt / .vtt 时间轴字幕内容")
	}

	// 使用字符串构建器拼装 Markdown 输出。
	var b strings.Builder
	// 写入固定二级标题。
	b.WriteString("## 字幕时间轴笔记\n\n")
	// 每 5 条聚合为一段，避免过于零碎
	for i := 0; i < len(cues); i += 5 {
		// 计算当前分组的结束下标并防止越界。
		end := i + 5
		if end > len(cues) {
			end = len(cues)
		}
		// 收集本组内各条字幕正文。
		parts := make([]string, 0, end-i)
		for _, c := range cues[i:end] {
			parts = append(parts, c.body)
		}
		// 以本组首条时间戳为标记输出无序列表项。
		fmt.Fprintf(&b, "- **[%s]** %s\n", cues[i].start, strings.Join(parts, " "))
	}
	// 返回生成的 Markdown 笔记内容。
	return b.String(), nil
}

// normalizeCueTime 去除毫秒部分并补齐缺失的小时位，输出 HH:MM:SS 格式时间戳。
func normalizeCueTime(raw string) string {
	// 将 SRT 逗号毫秒分隔符替换为句点后截取毫秒前的时间部分。
	clean := strings.Split(strings.ReplaceAll(raw, ",", "."), ".")[0]
	// 若仅含一个冒号（MM:SS），补齐前缀 "00:"。
	if strings.Count(clean, ":") == 1 {
		return "00:" + clean
	}
	// 已含小时段时直接返回。
	return clean
}
