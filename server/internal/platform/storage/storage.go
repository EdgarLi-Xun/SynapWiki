// Package storage 定义附件存储接口及基于本地磁盘的安全存储实现。
package storage

import (
	"context"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

const (
	// defaultMaxUploadMB 为未配置环境变量时的单附件默认上限（MiB）。
	defaultMaxUploadMB = 50
	// maxAllowedUploadMB 为防止误配置导致磁盘被打满的硬上限（MiB）。
	maxAllowedUploadMB = 200
)

// Store 是附件存储接口，后续可替换为 S3 兼容实现。
type Store interface {
	// Save 读取并校验输入流后持久化存储，返回存储键、写入字节数与检测到的 MIME 类型。
	Save(ctx context.Context, r io.Reader, filename, contentType string) (key string, size int64, detectedType string, err error)
	// Open 按存储键打开可读文件流，并返回对应的 MIME 类型字符串。
	Open(key string) (io.ReadCloser, string, error)
	// Delete 按存储键删除已保存的附件，不存在时应视为幂等成功。
	Delete(key string) error
}

// SeekableStore 为可选能力接口，供 HTTP 层使用 ServeContent 做 Range 读取。
type SeekableStore interface {
	// OpenSeekable 按存储键打开可定位的本地文件句柄。
	OpenSeekable(key string) (*os.File, string, error)
}

// LocalDisk 把附件按 UUID 文件名安全写入本地目录。
type LocalDisk struct {
	// root 为附件落盘的本地根目录路径。
	root string
	// maxBytes 为允许保存的单个文件最大字节数。
	maxBytes int64
}

// MaxUploadBytes 返回当前进程生效的单附件上传上限（字节）。
func MaxUploadBytes() int64 {
	// 默认 50 MiB，可由 MAX_ASSET_UPLOAD_MB 覆盖。
	mb := int64(defaultMaxUploadMB)
	if raw := strings.TrimSpace(os.Getenv("MAX_ASSET_UPLOAD_MB")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			mb = n
		}
	}
	// 超出硬上限时钳制，避免错误配置拖垮磁盘。
	if mb > maxAllowedUploadMB {
		mb = maxAllowedUploadMB
	}
	return mb << 20
}

// NewLocalDisk 创建本地磁盘存储实例，并在根目录不存在时以 0700 权限创建。
func NewLocalDisk(root string) (*LocalDisk, error) {
	// 递归创建存储根目录，仅当前用户具备读写执行权限。
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	// 返回带可配置大小限制的 LocalDisk 实例。
	return &LocalDisk{root: root, maxBytes: MaxUploadBytes()}, nil
}

// Save 将上传流写入临时文件后按真实魔数与结构探测类型，通过后再原子落盘。
func (s *LocalDisk) Save(_ context.Context, r io.Reader, filename, _ string) (string, int64, string, error) {
	// 在存储根目录创建临时文件，避免未校验内容直接占用最终键名。
	tmp, err := os.CreateTemp(s.root, "upload-*")
	if err != nil {
		return "", 0, "", err
	}
	tmpPath := tmp.Name()
	// 失败路径统一清理临时文件。
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	// 最多拷贝 maxBytes+1 字节，用于在不全量读入内存的情况下检测超限。
	written, err := io.Copy(tmp, io.LimitReader(r, s.maxBytes+1))
	if err != nil {
		return "", 0, "", err
	}
	if written == 0 {
		return "", 0, "", fmt.Errorf("empty file")
	}
	if written > s.maxBytes {
		return "", 0, "", fmt.Errorf("file too large")
	}
	// 关闭句柄后再做类型探测，确保 Windows 下可重新打开文件。
	if err := tmp.Close(); err != nil {
		return "", 0, "", err
	}

	// 按文件内容与原始文件名探测真实类型，忽略客户端 Content-Type。
	detected, err := detectSavedFile(tmpPath, filename)
	if err != nil {
		return "", 0, "", err
	}

	// 使用随机 UUID 搭配探测扩展名生成存储键，避免文件名冲突与注入风险。
	key := uuid.NewString() + detected.Ext
	path, err := s.resolve(key)
	if err != nil {
		return "", 0, "", err
	}
	// 将临时文件重命名为最终存储键。
	if err := os.Rename(tmpPath, path); err != nil {
		return "", 0, "", err
	}
	cleanup = false
	// 返回存储键、实际写入字节数与探测出的 MIME 类型。
	return key, written, detected.MIME, nil
}

// Delete 删除已写入的存储文件，用于数据库落库失败时的回滚清理；文件不存在时忽略错误。
func (s *LocalDisk) Delete(key string) error {
	// 解析并校验存储键，阻止路径穿越。
	path, err := s.resolve(key)
	if err != nil {
		return err
	}
	// 删除文件；若文件本就不存在则视为幂等成功。
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Open 按存储键打开只读文件流并返回按扩展名推断的 MIME 类型，拒绝路径穿越。
func (s *LocalDisk) Open(key string) (io.ReadCloser, string, error) {
	// 复用可定位打开逻辑，保持接口兼容。
	file, contentType, err := s.OpenSeekable(key)
	if err != nil {
		return nil, "", err
	}
	return file, contentType, nil
}

// OpenSeekable 按存储键打开可 Seek/Stat 的本地文件，供 Range 分片读取。
func (s *LocalDisk) OpenSeekable(key string) (*os.File, string, error) {
	// 解析并校验存储键合法性。
	path, err := s.resolve(key)
	if err != nil {
		return nil, "", err
	}
	// 以只读模式打开目标文件。
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	// 返回文件句柄与扩展名对应的 MIME 类型。
	return file, mime.TypeByExtension(filepath.Ext(key)), nil
}

// resolve 将存储键安全拼接到根目录，拒绝空键、父目录引用及任何路径分隔符。
func (s *LocalDisk) resolve(key string) (string, error) {
	// 拦截空键、".." 子串以及正反斜杠字符。
	if key == "" || strings.Contains(key, "..") || strings.ContainsAny(key, `/\`) {
		return "", fmt.Errorf("invalid storage key")
	}
	// 拼接得到目标绝对/相对路径。
	path := filepath.Join(s.root, key)
	// 计算目标路径相对根目录的相对路径，二次确认未逃逸出根目录。
	rel, err := filepath.Rel(s.root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("invalid storage key")
	}
	// 校验通过，返回安全文件路径。
	return path, nil
}
