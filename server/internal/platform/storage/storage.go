// Package storage 定义附件存储接口及基于本地磁盘的安全存储实现。
package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// defaultMaxBytes 指定单个附件允许写入的最大字节数（10 MiB）。
const defaultMaxBytes = 10 << 20

// allowedTypes 定义允许上传的图片 MIME 类型与对应文件扩展名的白名单映射。
var allowedTypes = map[string]string{
	// PNG 图片映射为 .png。
	"image/png": ".png",
	// JPEG 图片映射为 .jpg。
	"image/jpeg": ".jpg",
	// GIF 图片映射为 .gif。
	"image/gif": ".gif",
	// WebP 图片映射为 .webp。
	"image/webp": ".webp",
}

// Store 是附件存储接口，后续可替换为 S3 兼容实现。
type Store interface {
	// Save 读取并校验输入流后持久化存储，返回存储键、写入字节数与检测到的 MIME 类型。
	Save(ctx context.Context, r io.Reader, filename, contentType string) (key string, size int64, detectedType string, err error)
	// Open 按存储键打开可读文件流，并返回对应的 MIME 类型字符串。
	Open(key string) (io.ReadCloser, string, error)
	// Delete 按存储键删除已保存的附件，不存在时应视为幂等成功。
	Delete(key string) error
}

// LocalDisk 把附件按 UUID 文件名安全写入本地目录。
type LocalDisk struct {
	// root 为附件落盘的本地根目录路径。
	root string
	// maxBytes 为允许保存的单个文件最大字节数。
	maxBytes int64
}

// NewLocalDisk 创建本地磁盘存储实例，并在根目录不存在时以 0700 权限创建。
func NewLocalDisk(root string) (*LocalDisk, error) {
	// 递归创建存储根目录，仅当前用户具备读写执行权限。
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	// 返回带默认大小限制的 LocalDisk 实例。
	return &LocalDisk{root: root, maxBytes: defaultMaxBytes}, nil
}

// Save 按真实文件魔数校验图片类型与大小后写入本地文件（忽略外部传入的文件名与 Content-Type）。
func (s *LocalDisk) Save(_ context.Context, r io.Reader, _ string, _ string) (string, int64, string, error) {
	// 分配 512 字节缓冲区用于 http.DetectContentType 魔数识别。
	head := make([]byte, 512)
	// 尝试读取前 512 字节；文件不足 512 字节时允许 EOF 或 ErrUnexpectedEOF。
	n, err := io.ReadFull(r, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", 0, "", err
	}
	// 按实际读取长度截断切片。
	head = head[:n]
	// 拒绝空文件。
	if len(head) == 0 {
		return "", 0, "", fmt.Errorf("empty file")
	}
	// 基于魔数嗅探 MIME 类型，去掉分号后的参数并规范化为小写。
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(head), ";")[0]))
	// 校验 MIME 类型是否处于图片白名单中。
	ext, ok := allowedTypes[detected]
	if !ok {
		return "", 0, "", fmt.Errorf("unsupported media type")
	}

	// 使用随机 UUID 搭配白名单扩展名生成存储键，避免文件名冲突与注入风险。
	key := uuid.NewString() + ext
	// 解析并校验目标路径不越界。
	path, err := s.resolve(key)
	if err != nil {
		return "", 0, "", err
	}
	// 以排他创建模式打开文件（0600），防止覆盖既有文件。
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, "", err
	}
	// 函数退出时确保关闭文件描述符。
	defer file.Close()

	// 将已读取的文件头与剩余输入流重新拼回完整流。
	reader := io.MultiReader(bytes.NewReader(head), r)
	// 最多拷贝 maxBytes+1 字节，用于在不全量读入内存的情况下检测超限。
	written, err := io.Copy(file, io.LimitReader(reader, s.maxBytes+1))
	// 拷贝失败时清理已创建的半成品文件并返回错误。
	if err != nil {
		_ = os.Remove(path)
		return "", 0, "", err
	}
	// 写入字节超过上限时删除文件并返回超限错误。
	if written > s.maxBytes {
		_ = os.Remove(path)
		return "", 0, "", fmt.Errorf("file too large")
	}
	// 返回存储键、实际写入字节数与魔数检测到的 MIME 类型。
	return key, written, detected, nil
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
	// 返回文件流与扩展名对应的 MIME 类型。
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
