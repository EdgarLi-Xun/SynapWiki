// Package logging 封装结构化 slog 日志初始化、级别解析、敏感信息脱敏、文本截断以及按大小轮转的文件写入器。
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Options 定义结构化运行日志初始化参数。
type Options struct {
	// Level 为日志级别字符串（支持 debug、info、warn/warning、error），未知值回退为 info。
	Level string
	// Format 为日志输出格式（支持 "text" 与 "json"），为空或其他取值默认使用 "json"。
	Format string
	// FilePath 为可选日志文件路径；为空时仅输出到标准输出。
	FilePath string
	// MaxSizeMB 为单个日志文件轮转阈值（单位 MB），小于等于 0 时回退为 50。
	MaxSizeMB int
	// MaxBackups 为轮转后保留的历史日志文件数上限，小于 0 时回退为 5。
	MaxBackups int
}

// Setup 初始化全局 slog 默认 logger，返回退出时需调用的清理函数。
func Setup(opts Options) (func(), error) {
	// 解析日志级别字符串为 slog.Level。
	level := ParseLevel(opts.Level)
	// 规范化日志格式为小写并去除首尾空白。
	format := strings.ToLower(strings.TrimSpace(opts.Format))
	// 未指定格式时默认输出 JSON。
	if format == "" {
		format = "json"
	}

	// 初始化日志输出目标列表（默认包含标准输出）及待关闭资源列表。
	var (
		// writers 保存所有并发接收日志字节的目标写入器。
		writers = []io.Writer{os.Stdout}
		// closers 记录退出时需要显式关闭的文件写入器。
		closers []io.Closer
	)
	// 若配置了日志文件路径，则附加按大小轮转的文件写入器。
	if filePath := strings.TrimSpace(opts.FilePath); filePath != "" {
		// 创建并打开支持大小轮转的日志文件写入器。
		rw, err := newRotatingFileWriter(filePath, opts.MaxSizeMB, opts.MaxBackups)
		// 文件初始化失败时返回空清理函数与包装后的错误。
		if err != nil {
			return func() {}, fmt.Errorf("init log file: %w", err)
		}
		// 将文件写入器同时登记为输出目标和待关闭资源。
		writers = append(writers, rw)
		closers = append(closers, rw)
	}

	// 合并标准输出与可选日志文件为多路写入器。
	writer := io.MultiWriter(writers...)
	// 构造 slog 处理器选项，应用解析后的最低输出级别。
	handlerOpts := &slog.HandlerOptions{Level: level}
	// 声明待创建的 slog.Handler 实例。
	var handler slog.Handler
	// 根据格式选择文本处理器或 JSON 处理器。
	if format == "text" {
		handler = slog.NewTextHandler(writer, handlerOpts)
	} else {
		handler = slog.NewJSONHandler(writer, handlerOpts)
	}
	// 将新构建的 Logger 设为全局默认 logger。
	slog.SetDefault(slog.New(handler))

	// 定义退出清理闭包，依次关闭所有打开的日志资源。
	cleanup := func() {
		// 遍历 closers 并关闭每个写入器，忽略关闭错误。
		for _, c := range closers {
			_ = c.Close()
		}
	}
	// 返回清理函数与成功状态。
	return cleanup, nil
}

// ParseLevel 解析日志级别字符串，未知取值回退为 Info。
func ParseLevel(raw string) slog.Level {
	// 统一转为小写并去除首尾空白后匹配级别。
	switch strings.ToLower(strings.TrimSpace(raw)) {
	// 调试级别。
	case "debug":
		return slog.LevelDebug
	// 警告级别（兼容 warn 与 warning 两种写法）。
	case "warn", "warning":
		return slog.LevelWarn
	// 错误级别。
	case "error":
		return slog.LevelError
	// 其他取值或空串统一回退为 Info 级别。
	default:
		return slog.LevelInfo
	}
}

// 预编译日志脱敏正则表达式集合。
var (
	// reBearer 匹配 HTTP Authorization 中的 Bearer 令牌值（保留 Bearer 前缀）。
	reBearer = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._\-]+`)
	// reDSNPass 匹配 postgres/postgresql 连接串中的密码段（保留协议、用户名与 @）。
	reDSNPass = regexp.MustCompile(`(?i)(postgres(?:ql)?://[^:/\s@]+:)[^@\s]+(@)`)
	// reSecretPair 匹配常见敏感键值对（如 password、passwd、secret、api_key、token、passphrase）的值部分。
	reSecretPair = regexp.MustCompile(`(?i)((?:password|passwd|secret|api[_-]?key|token|passphrase)\s*[=:]\s*["']?)[^\s"',;]+`)
)

// Redact 对日志字符串中的常见凭证、Bearer 令牌与数据库连接密码进行脱敏。
func Redact(raw string) string {
	// 将 Bearer 令牌替换为 [REDACTED]。
	s := reBearer.ReplaceAllString(raw, `${1}[REDACTED]`)
	// 将 PostgreSQL DSN 密码替换为 [REDACTED]。
	s = reDSNPass.ReplaceAllString(s, `${1}[REDACTED]${2}`)
	// 将常见敏感键值对的值替换为 [REDACTED]。
	s = reSecretPair.ReplaceAllString(s, `${1}[REDACTED]`)
	// 返回脱敏后的日志文本。
	return s
}

// Truncate 将文本安全截断到指定字符上限（按 rune 边界）。
func Truncate(raw string, maxRunes int) string {
	// 去除输入文本首尾空白。
	s := strings.TrimSpace(raw)
	// 上限非正数时直接返回空串。
	if maxRunes <= 0 {
		return ""
	}
	// 按 Unicode 码点切片，避免截断多字节 UTF-8 字符。
	runes := []rune(s)
	// 未超过上限时直接返回原字符串。
	if len(runes) <= maxRunes {
		return s
	}
	// 仅保留前 maxRunes 个 rune 并还原为字符串返回。
	return string(runes[:maxRunes])
}

// rotatingFileWriter 是并发安全、支持按文件大小自动轮转与备份清理的日志写入器。
type rotatingFileWriter struct {
	// mu 保护文件句柄、当前大小及轮转操作的互斥锁。
	mu sync.Mutex
	// path 为日志文件的绝对路径。
	path string
	// maxBytes 为触发轮转的单文件字节上限。
	maxBytes int64
	// maxBackups 为轮转后最多保留的历史备份文件数量。
	maxBackups int
	// file 为当前打开的日志文件句柄；关闭或轮转间隙为 nil。
	file *os.File
	// size 为当前日志文件已记录的累计字节数。
	size int64
}

// newRotatingFileWriter 创建并打开按大小轮转的日志文件写入器。
func newRotatingFileWriter(path string, maxSizeMB, maxBackups int) (*rotatingFileWriter, error) {
	// 单文件上限非正数时回退默认 50 MB。
	if maxSizeMB <= 0 {
		maxSizeMB = 50
	}
	// 备份保留数小于 0 时回退默认 5 份（允许 0 表示不保留备份）。
	if maxBackups < 0 {
		maxBackups = 5
	}
	// 解析目标日志文件的绝对路径。
	absPath, err := filepath.Abs(path)
	// 绝对路径解析失败时返回错误。
	if err != nil {
		return nil, err
	}
	// 确保日志目录存在，权限收紧为 0750。
	if err := os.MkdirAll(filepath.Dir(absPath), 0o750); err != nil {
		return nil, err
	}
	// 初始化写入器结构体并将 MB 转换为字节阈值。
	rw := &rotatingFileWriter{
		// 保存规范化后的绝对路径。
		path: absPath,
		// 将 MiB 单位换算为字节数。
		maxBytes: int64(maxSizeMB) * 1024 * 1024,
		// 保存最大历史备份数量。
		maxBackups: maxBackups,
	}
	// 立即打开或创建日志文件并读取当前大小。
	if err := rw.open(); err != nil {
		return nil, err
	}
	// 返回初始化完成的文件写入器。
	return rw, nil
}

// open 以追加写模式打开日志文件并初始化当前文件大小（调用方需保证并发安全）。
func (w *rotatingFileWriter) open() error {
	// 以创建、追加、只写模式及 0640 权限打开日志文件。
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	// 打开失败时直接返回错误。
	if err != nil {
		return err
	}
	// 查询文件元信息以获取已有文件字节大小。
	info, err := f.Stat()
	// Stat 失败时关闭已打开句柄并返回错误，避免泄漏。
	if err != nil {
		_ = f.Close()
		return err
	}
	// 记录文件句柄与当前文件大小。
	w.file = f
	w.size = info.Size()
	// 返回成功。
	return nil
}

// Write 并发安全地写入日志字节；若写入后将超过阈值则先触发轮转。
func (w *rotatingFileWriter) Write(p []byte) (int, error) {
	// 加锁保护文件句柄与大小统计。
	w.mu.Lock()
	// 函数退出时释放互斥锁。
	defer w.mu.Unlock()
	// 若文件尚未打开或已关闭，则先尝试重新打开。
	if w.file == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	// 当前文件非空且追加本次数据后会超过字节上限时，先执行轮转。
	if w.maxBytes > 0 && w.size > 0 && w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	// 将日志字节写入当前文件。
	n, err := w.file.Write(p)
	// 累加实际写入的字节数。
	w.size += int64(n)
	// 返回写入字节数与可能的 IO 错误。
	return n, err
}

// Close 并发安全地关闭当前打开的日志文件句柄。
func (w *rotatingFileWriter) Close() error {
	// 加锁保护文件句柄释放。
	w.mu.Lock()
	// 函数退出时释放互斥锁。
	defer w.mu.Unlock()
	// 句柄已为空时幂等返回 nil。
	if w.file == nil {
		return nil
	}
	// 关闭文件句柄并置空防止重复关闭。
	err := w.file.Close()
	w.file = nil
	// 返回关闭结果。
	return err
}

// rotateLocked 在持有 w.mu 锁的前提下将当前日志文件重命名为带 UTC 时间戳的备份并重新打开新文件。
func (w *rotatingFileWriter) rotateLocked() error {
	// 关闭当前活跃文件句柄以便安全重命名。
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	// 拆分文件扩展名与基础路径前缀。
	ext := filepath.Ext(w.path)
	base := strings.TrimSuffix(w.path, ext)
	// 生成精确到纳秒的 UTC 时间戳作为备份后缀。
	stamp := time.Now().UTC().Format("20060102-150405.000000000")
	// 拼接轮转后的历史备份文件完整路径。
	rotated := fmt.Sprintf("%s-%s%s", base, stamp, ext)
	// 重命名当前日志文件为备份文件；若原文件不存在则忽略。
	if err := os.Rename(w.path, rotated); err != nil && !os.IsNotExist(err) {
		// 重命名失败时尝试重新打开原文件以尽量保持日志可写。
		_ = w.open()
		return err
	}
	// 按保留数量上限清理最旧的历史备份文件。
	w.pruneBackupsLocked(base, ext)
	// 打开全新的活跃日志文件继续写入。
	return w.open()
}

// pruneBackupsLocked 在持有 w.mu 锁的前提下按字典序（即时间戳顺序）删除超出 maxBackups 的旧备份文件。
func (w *rotatingFileWriter) pruneBackupsLocked(base, ext string) {
	// 获取日志所在目录与备份文件名前缀。
	dir := filepath.Dir(w.path)
	prefix := filepath.Base(base) + "-"
	// 枚举目录中的所有条目。
	entries, err := os.ReadDir(dir)
	// 读取目录失败时直接跳过清理。
	if err != nil {
		return
	}
	// 收集所有匹配前缀与扩展名的备份文件路径。
	var matches []string
	for _, entry := range entries {
		// 跳过子目录条目。
		if entry.IsDir() {
			continue
		}
		// 取得当前文件名。
		name := entry.Name()
		// 仅保留符合轮转命名规则的文件。
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ext) {
			matches = append(matches, filepath.Join(dir, name))
		}
	}
	// 因时间戳格式定长递增，按字符串升序排序即可得到从旧到新顺序。
	sort.Strings(matches)
	// 备份总数未超过上限时无需删除。
	if len(matches) <= w.maxBackups {
		return
	}
	// 删除超出保留上限的最旧备份文件，忽略单个删除错误。
	for _, old := range matches[:len(matches)-w.maxBackups] {
		_ = os.Remove(old)
	}
}
