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
	Level      string
	Format     string
	FilePath   string
	MaxSizeMB  int
	MaxBackups int
}

// Setup 初始化全局 slog 默认 logger，返回退出时需调用的清理函数。
func Setup(opts Options) (func(), error) {
	level := ParseLevel(opts.Level)
	format := strings.ToLower(strings.TrimSpace(opts.Format))
	if format == "" {
		format = "json"
	}

	var (
		writers = []io.Writer{os.Stdout}
		closers []io.Closer
	)
	if filePath := strings.TrimSpace(opts.FilePath); filePath != "" {
		rw, err := newRotatingFileWriter(filePath, opts.MaxSizeMB, opts.MaxBackups)
		if err != nil {
			return func() {}, fmt.Errorf("init log file: %w", err)
		}
		writers = append(writers, rw)
		closers = append(closers, rw)
	}

	writer := io.MultiWriter(writers...)
	handlerOpts := &slog.HandlerOptions{Level: level}
	var handler slog.Handler
	if format == "text" {
		handler = slog.NewTextHandler(writer, handlerOpts)
	} else {
		handler = slog.NewJSONHandler(writer, handlerOpts)
	}
	slog.SetDefault(slog.New(handler))

	cleanup := func() {
		for _, c := range closers {
			_ = c.Close()
		}
	}
	return cleanup, nil
}

// ParseLevel 解析日志级别字符串，未知取值回退为 Info。
func ParseLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

var (
	reBearer     = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._\-]+`)
	reDSNPass    = regexp.MustCompile(`(?i)(postgres(?:ql)?://[^:/\s@]+:)[^@\s]+(@)`)
	reSecretPair = regexp.MustCompile(`(?i)((?:password|passwd|secret|api[_-]?key|token|passphrase)\s*[=:]\s*["']?)[^\s"',;]+`)
)

// Redact 对日志字符串中的常见凭证、Bearer 令牌与数据库连接密码进行脱敏。
func Redact(raw string) string {
	s := reBearer.ReplaceAllString(raw, `${1}[REDACTED]`)
	s = reDSNPass.ReplaceAllString(s, `${1}[REDACTED]${2}`)
	s = reSecretPair.ReplaceAllString(s, `${1}[REDACTED]`)
	return s
}

// Truncate 将文本安全截断到指定字节上限（按 rune 边界）。
func Truncate(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

type rotatingFileWriter struct {
	mu         sync.Mutex
	path       string
	maxBytes   int64
	maxBackups int
	file       *os.File
	size       int64
}

func newRotatingFileWriter(path string, maxSizeMB, maxBackups int) (*rotatingFileWriter, error) {
	if maxSizeMB <= 0 {
		maxSizeMB = 50
	}
	if maxBackups < 0 {
		maxBackups = 5
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o750); err != nil {
		return nil, err
	}
	rw := &rotatingFileWriter{
		path:       absPath,
		maxBytes:   int64(maxSizeMB) * 1024 * 1024,
		maxBackups: maxBackups,
	}
	if err := rw.open(); err != nil {
		return nil, err
	}
	return rw, nil
}

func (w *rotatingFileWriter) open() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	w.file = f
	w.size = info.Size()
	return nil
}

func (w *rotatingFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	if w.maxBytes > 0 && w.size > 0 && w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *rotatingFileWriter) rotateLocked() error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	ext := filepath.Ext(w.path)
	base := strings.TrimSuffix(w.path, ext)
	stamp := time.Now().UTC().Format("20060102-150405.000000000")
	rotated := fmt.Sprintf("%s-%s%s", base, stamp, ext)
	if err := os.Rename(w.path, rotated); err != nil && !os.IsNotExist(err) {
		_ = w.open()
		return err
	}
	w.pruneBackupsLocked(base, ext)
	return w.open()
}

func (w *rotatingFileWriter) pruneBackupsLocked(base, ext string) {
	dir := filepath.Dir(w.path)
	prefix := filepath.Base(base) + "-"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var matches []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ext) {
			matches = append(matches, filepath.Join(dir, name))
		}
	}
	sort.Strings(matches)
	if len(matches) <= w.maxBackups {
		return
	}
	for _, old := range matches[:len(matches)-w.maxBackups] {
		_ = os.Remove(old)
	}
}
