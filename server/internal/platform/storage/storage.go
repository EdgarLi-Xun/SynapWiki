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

const defaultMaxBytes = 10 << 20

var allowedTypes = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// Store 是附件存储接口，后续可替换为 S3 兼容实现。
type Store interface {
	Save(ctx context.Context, r io.Reader, filename, contentType string) (key string, size int64, detectedType string, err error)
	Open(key string) (io.ReadCloser, string, error)
	Delete(key string) error
}

// LocalDisk 把附件按 UUID 文件名写入本地目录。
type LocalDisk struct {
	root     string
	maxBytes int64
}

// NewLocalDisk 创建本地磁盘存储。
func NewLocalDisk(root string) (*LocalDisk, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	return &LocalDisk{root: root, maxBytes: defaultMaxBytes}, nil
}

// Save 按真实文件魔数校验图片类型与大小后写入文件。
func (s *LocalDisk) Save(_ context.Context, r io.Reader, _ string, _ string) (string, int64, string, error) {
	head := make([]byte, 512)
	n, err := io.ReadFull(r, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", 0, "", err
	}
	head = head[:n]
	if len(head) == 0 {
		return "", 0, "", fmt.Errorf("empty file")
	}
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(head), ";")[0]))
	ext, ok := allowedTypes[detected]
	if !ok {
		return "", 0, "", fmt.Errorf("unsupported media type")
	}

	key := uuid.NewString() + ext
	path, err := s.resolve(key)
	if err != nil {
		return "", 0, "", err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, "", err
	}
	defer file.Close()

	reader := io.MultiReader(bytes.NewReader(head), r)
	written, err := io.Copy(file, io.LimitReader(reader, s.maxBytes+1))
	if err != nil {
		_ = os.Remove(path)
		return "", 0, "", err
	}
	if written > s.maxBytes {
		_ = os.Remove(path)
		return "", 0, "", fmt.Errorf("file too large")
	}
	return key, written, detected, nil
}

// Delete 删除已写入的存储文件，用于数据库落库失败时的回滚清理。
func (s *LocalDisk) Delete(key string) error {
	path, err := s.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Open 按存储键读取文件，拒绝路径穿越。
func (s *LocalDisk) Open(key string) (io.ReadCloser, string, error) {
	path, err := s.resolve(key)
	if err != nil {
		return nil, "", err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	return file, mime.TypeByExtension(filepath.Ext(key)), nil
}

func (s *LocalDisk) resolve(key string) (string, error) {
	if key == "" || strings.Contains(key, "..") || strings.ContainsAny(key, `/\`) {
		return "", fmt.Errorf("invalid storage key")
	}
	path := filepath.Join(s.root, key)
	rel, err := filepath.Rel(s.root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("invalid storage key")
	}
	return path, nil
}
