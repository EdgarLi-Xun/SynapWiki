package backup

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"golang.org/x/crypto/argon2"
)

const (
	encMagic       = "SWENC1"
	encSuffix      = ".enc"
	policyFileName = "backup_policy.json"
)

// BackupPolicy 保存定时备份、保留份数与异地推送目标（不回显密码/Secret）。
type BackupPolicy struct {
	Enabled         bool   `json:"enabled"`
	IntervalHours   int    `json:"interval_hours"`
	RetentionCount  int    `json:"retention_count"`
	IncludeVectors  bool   `json:"include_vectors"`
	RemoteType      string `json:"remote_type"` // none | webdav | s3
	RemoteEndpoint  string `json:"remote_endpoint"`
	RemoteBucket    string `json:"remote_bucket"`
	RemoteRegion    string `json:"remote_region"`
	RemoteAccessKey string `json:"remote_access_key"`
	RemoteSecretKey string `json:"remote_secret_key,omitempty"`
	EncryptPass     string `json:"encrypt_passphrase,omitempty"`
}

func deriveBackupKey(passphrase string, salt []byte) []byte {
	return argon2.IDKey([]byte(passphrase), salt, 1, 64*1024, 2, 32)
}

// EncryptBackupBytes 使用 Argon2id + AES-256-GCM 加密归档内容。
func EncryptBackupBytes(plain []byte, passphrase string) ([]byte, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, errors.New("passphrase required")
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	key := deriveBackupKey(passphrase, salt)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plain, []byte(encMagic))
	var out bytes.Buffer
	out.WriteString(encMagic)
	out.Write(salt)
	out.Write(nonce)
	out.Write(ct)
	return out.Bytes(), nil
}

// DecryptBackupBytes 解密 .sw-backup.tar.gz.enc。
func DecryptBackupBytes(blob []byte, passphrase string) ([]byte, error) {
	headLen := len(encMagic) + 16 + 12
	if len(blob) < headLen || string(blob[:len(encMagic)]) != encMagic {
		return nil, errors.New("invalid encrypted backup format")
	}
	salt := blob[len(encMagic) : len(encMagic)+16]
	nonce := blob[len(encMagic)+16 : headLen]
	ct := blob[headLen:]
	key := deriveBackupKey(passphrase, salt)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ct, []byte(encMagic))
}

// UploadWebDAV 通过 HTTP PUT 推送备份到 WebDAV 目标。
func UploadWebDAV(ctx context.Context, endpoint, username, password, filename string, data []byte) error {
	target := strings.TrimRight(endpoint, "/") + "/" + filename
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if username != "" {
		req.SetBasicAuth(username, password)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webdav upload status %d", resp.StatusCode)
	}
	return nil
}

// UploadS3SigV4 纯 Go AWS4-HMAC-SHA256 推送备份到 S3 / MinIO / R2 / OSS 兼容对象存储。
func UploadS3SigV4(ctx context.Context, endpoint, bucket, region, accessKey, secretKey, objectKey string, data []byte) error {
	if region == "" {
		region = "us-east-1"
	}
	base := strings.TrimRight(endpoint, "/") + "/" + strings.Trim(bucket, "/") + "/" + strings.TrimLeft(objectKey, "/")
	u, err := url.Parse(base)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	sum := sha256.Sum256(data)
	payloadHash := hex.EncodeToString(sum[:])

	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", u.Host, payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalReq := strings.Join([]string{"PUT", u.EscapedPath(), "", canonicalHeaders, signedHeaders, payloadHash}, "\n")
	crHash := sha256.Sum256([]byte(canonicalReq))
	scope := dateStamp + "/" + region + "/s3/aws4_request"
	strToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hex.EncodeToString(crHash[:])}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(kSigning, strToSign))
	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", accessKey, scope, signedHeaders, sig)

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("s3 upload status %d", resp.StatusCode)
	}
	return nil
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

// RotateLocalBackups 按保留份数清理最旧的本地备份文件。
func (s *Service) RotateLocalBackups(keep int) {
	if keep <= 0 {
		return
	}
	entries, err := os.ReadDir(s.backupDir)
	if err != nil {
		return
	}
	files := []string{}
	for _, e := range entries {
		if !e.IsDir() && (strings.HasSuffix(e.Name(), BackupFileSuffix) || strings.HasSuffix(e.Name(), BackupFileSuffix+encSuffix)) {
			files = append(files, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	for i := keep; i < len(files); i++ {
		_ = os.Remove(filepath.Join(s.backupDir, files[i]))
	}
}

func (s *Service) policyPath() string { return filepath.Join(s.cfg.DataDir, policyFileName) }

// LoadPolicy 读取本地备份策略（0600 文件）。
func (s *Service) LoadPolicy() BackupPolicy {
	p := BackupPolicy{IntervalHours: 24, RetentionCount: 7, RemoteType: "none"}
	raw, err := os.ReadFile(s.policyPath())
	if err != nil {
		return p
	}
	_ = json.Unmarshal(raw, &p)
	if p.IntervalHours < 1 {
		p.IntervalHours = 24
	}
	if p.RetentionCount < 1 {
		p.RetentionCount = 7
	}
	if p.RemoteType == "" {
		p.RemoteType = "none"
	}
	return p
}

// SavePolicy 写入本地备份策略（保留未重填的敏感字段）。
func (s *Service) SavePolicy(in BackupPolicy) error {
	cur := s.LoadPolicy()
	if in.RemoteSecretKey == "" {
		in.RemoteSecretKey = cur.RemoteSecretKey
	}
	if in.EncryptPass == "" {
		in.EncryptPass = cur.EncryptPass
	}
	if in.IntervalHours < 1 {
		in.IntervalHours = 24
	}
	if in.RetentionCount < 1 {
		in.RetentionCount = 7
	}
	raw, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.policyPath(), raw, 0o600)
}

// GetPolicy 返回脱敏后的备份策略。
func (h *Handler) GetPolicy(w http.ResponseWriter, r *http.Request) {
	p := h.svc.LoadPolicy()
	hasSecret := p.RemoteSecretKey != ""
	hasPass := p.EncryptPass != ""
	p.RemoteSecretKey = ""
	p.EncryptPass = ""
	httpx.Data(w, http.StatusOK, map[string]any{
		"policy":           p,
		"has_remote_secret": hasSecret,
		"has_encrypt_pass":  hasPass,
	})
}

// UpdatePolicy 保存定时与异地备份策略。
func (h *Handler) UpdatePolicy(w http.ResponseWriter, r *http.Request) {
	var in BackupPolicy
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	if in.RemoteType != "none" && in.RemoteType != "webdav" && in.RemoteType != "s3" {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REMOTE", "仅支持 none / webdav / s3")
		return
	}
	if err := h.svc.SavePolicy(in); err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "保存备份策略失败")
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}
