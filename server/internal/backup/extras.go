// 文件 extras.go 实现备份归档的加解密、定时调度、异地上传（WebDAV/S3）、本地轮转与策略配置接口。

package backup

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"golang.org/x/crypto/argon2"
)

// 加密格式、策略文件及定时调度相关常量。
const (
	// encMagic 为旧版 SWENC1 整包加密格式的文件头魔数（6 字节）。
	encMagic = "SWENC1"
	// encMagicV2 为新版 SWENC2 分块流式加密格式的文件头魔数（6 字节）。
	encMagicV2 = "SWENC2"
	// encStreamChunkSize 为 SWENC2 流式加密默认的明文分块大小（4 MiB）。
	encStreamChunkSize = 4 << 20
	// encSuffix 为加密备份文件追加的扩展名后缀。
	encSuffix = ".enc"
	// policyFileName 为本地备份策略 JSON 文件名（存于 DataDir 下）。
	policyFileName = "backup_policy.json"
	// maxEncryptedRestoreBytes 为恢复旧版 SWENC1 加密归档允许读取的文件大小上限（128 MiB）。
	maxEncryptedRestoreBytes = int64(128) << 20
	// schedulerTickInterval 为定时备份调度器的轮询间隔（15 分钟）。
	schedulerTickInterval = 15 * time.Minute
	// schedulerStartupDelay 为进程启动后首次执行定时备份检查前的延迟时间（1 分钟）。
	schedulerStartupDelay = time.Minute
)

// 加密备份解密相关哨兵错误。
var (
	// ErrPassphraseRequired 表示尝试恢复加密备份但未提供口令。
	ErrPassphraseRequired = errors.New("backup passphrase required")
	// ErrDecryptFailed 表示加密备份解密失败（口令错误或文件损坏）。
	ErrDecryptFailed = errors.New("backup decryption failed")
)

// BackupPolicy 保存定时备份、保留份数与异地推送目标（不回显密码/Secret）。
type BackupPolicy struct {
	// Enabled 表示是否启用定时自动备份。
	Enabled bool `json:"enabled"`
	// IntervalHours 为定时备份间隔小时数（最小 1，默认 24）。
	IntervalHours int `json:"interval_hours"`
	// RetentionCount 为本地保留的最新备份文件份数（最小 1，默认 7）。
	RetentionCount int `json:"retention_count"`
	// IncludeVectors 表示自动备份是否包含向量数据。
	IncludeVectors bool `json:"include_vectors"`
	// RemoteType 为异地存储目标类型：none | webdav | s3。
	RemoteType string `json:"remote_type"` // none | webdav | s3
	// RemoteEndpoint 为 WebDAV 或 S3 兼容服务的访问端点 URL。
	RemoteEndpoint string `json:"remote_endpoint"`
	// RemoteBucket 为对象存储桶名称（仅 s3 模式使用）。
	RemoteBucket string `json:"remote_bucket"`
	// RemoteRegion 为对象存储区域名称（仅 s3 模式使用，空时默认 us-east-1）。
	RemoteRegion string `json:"remote_region"`
	// RemoteAccessKey 为异地存储的用户名（WebDAV）或 AccessKey（S3）。
	RemoteAccessKey string `json:"remote_access_key"`
	// RemoteSecretKey 为异地存储的密码（WebDAV）或 SecretKey（S3），接口读取时不回显。
	RemoteSecretKey string `json:"remote_secret_key,omitempty"`
	// EncryptPass 为可选的备份加密口令，接口读取时不回显。
	EncryptPass string `json:"encrypt_passphrase,omitempty"`
}

// deriveBackupKey 使用 Argon2id 从口令与随机盐派生 32 字节（AES-256）对称密钥。
func deriveBackupKey(passphrase string, salt []byte) []byte {
	// 参数固定为 time=1、memory=64 MiB、threads=2、keyLen=32 字节。
	return argon2.IDKey([]byte(passphrase), salt, 1, 64*1024, 2, 32)
}

// EncryptBackupBytes 使用 Argon2id + AES-256-GCM 加密归档内容。
func EncryptBackupBytes(plain []byte, passphrase string) ([]byte, error) {
	// 拒绝空白加密口令。
	if strings.TrimSpace(passphrase) == "" {
		return nil, errors.New("passphrase required")
	}
	// 生成 16 字节随机盐。
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	// 基于口令与随机盐派生 AES-256 密钥。
	key := deriveBackupKey(passphrase, salt)
	// 初始化 AES 分组密码。
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	// 封装为 GCM 认证加密模式。
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// 生成标准长度的随机 nonce。
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	// 执行认证加密，将魔数 SWENC1 作为 AAD 绑定到密文标签中。
	ct := gcm.Seal(nil, nonce, plain, []byte(encMagic))
	// 按 magic(6) | salt(16) | nonce(12) | ciphertext 格式拼接输出。
	var out bytes.Buffer
	out.WriteString(encMagic)
	out.Write(salt)
	out.Write(nonce)
	out.Write(ct)
	// 返回完整加密字节切片。
	return out.Bytes(), nil
}

// DecryptBackupBytes 解密 .sw-backup.tar.gz.enc。
func DecryptBackupBytes(blob []byte, passphrase string) ([]byte, error) {
	// 计算 SWENC1 头部总长度：magic(6) + salt(16) + nonce(12)。
	headLen := len(encMagic) + 16 + 12
	// 校验密文长度与魔数前缀。
	if len(blob) < headLen || string(blob[:len(encMagic)]) != encMagic {
		return nil, errors.New("invalid encrypted backup format")
	}
	// 切出盐值、nonce 与密文主体。
	salt := blob[len(encMagic) : len(encMagic)+16]
	nonce := blob[len(encMagic)+16 : headLen]
	ct := blob[headLen:]
	// 使用相同 Argon2id 参数派生解密密钥。
	key := deriveBackupKey(passphrase, salt)
	// 初始化 AES 分组密码。
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	// 封装为 GCM 认证解密模式。
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// 校验 AAD（SWENC1）并解密返回明文。
	return gcm.Open(nil, nonce, ct, []byte(encMagic))
}

// EncryptBackupFileStream 使用 SWENC2 分块流式 Argon2id + AES-256-GCM 加密文件（低内存占用，支持大备份）。
func EncryptBackupFileStream(srcPath, dstPath, passphrase string) error {
	// 拒绝空白加密口令。
	if strings.TrimSpace(passphrase) == "" {
		return errors.New("passphrase required")
	}
	// 打开明文源文件。
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	// 函数退出前关闭源文件。
	defer in.Close()

	// 生成 16 字节随机盐与 8 字节分块 nonce 公共前缀。
	salt := make([]byte, 16)
	noncePrefix := make([]byte, 8)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return err
	}
	if _, err := io.ReadFull(rand.Reader, noncePrefix); err != nil {
		return err
	}
	// 派生 AES-256 密钥并初始化 AES-GCM。
	key := deriveBackupKey(passphrase, salt)
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}

	// 以仅属主可读写权限（0600）创建目标加密文件。
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	// 标记加密是否完整成功；若中途出错则清理残余目标文件。
	ok := false
	defer func() {
		_ = out.Close()
		if !ok {
			_ = os.Remove(dstPath)
		}
	}()

	// 组装 34 字节文件头：magic(6) | salt(16) | noncePrefix(8) | chunkSize(4, 大端)。
	var header [6 + 16 + 8 + 4]byte
	copy(header[0:6], encMagicV2)
	copy(header[6:22], salt)
	copy(header[22:30], noncePrefix)
	binary.BigEndian.PutUint32(header[30:34], encStreamChunkSize)
	// 写入加密文件头。
	if _, err := out.Write(header[:]); err != nil {
		return err
	}

	// 分配双缓冲以便预读下一块，从而准确判定当前块是否为最后一块。
	buf := make([]byte, encStreamChunkSize)
	nextBuf := make([]byte, encStreamChunkSize)
	// 当前分块序号（从 0 递增，参与 nonce 与 AAD）。
	var chunkIdx uint32
	// 读取第一块明文数据。
	n, readErr := io.ReadFull(in, buf)
	// EOF 和 ErrUnexpectedEOF 属于正常读到末尾，其余错误直接返回。
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return readErr
	}
	// 循环加密每个分块并写入输出文件。
	for {
		// isLast 标记当前块是否为归档的最后一块（1:是 0:否）。
		var isLast byte
		// 预读下一块数据以判断是否已达文件末尾。
		nextN, nextErr := io.ReadFull(in, nextBuf)
		if errors.Is(nextErr, io.EOF) || errors.Is(nextErr, io.ErrUnexpectedEOF) {
			// 仅当下一块未读出任何字节时，当前块才是最后一块。
			if nextN == 0 {
				isLast = 1
			}
		} else if nextErr != nil {
			// 非 EOF 读错误直接中止。
			return nextErr
		}
		// 构造 12 字节分块 nonce：noncePrefix(8) | chunkIdx(4, 大端)。
		var nonce [12]byte
		copy(nonce[0:8], noncePrefix)
		binary.BigEndian.PutUint32(nonce[8:12], chunkIdx)
		// 构造 11 字节分块 AAD：magic(6) | chunkIdx(4, 大端) | isLast(1)，防止乱序与截断攻击。
		var aad [11]byte
		copy(aad[0:6], encMagicV2)
		binary.BigEndian.PutUint32(aad[6:10], chunkIdx)
		aad[10] = isLast
		// 加密当前明文分块。
		ct := gcm.Seal(nil, nonce[:], buf[:n], aad[:])
		// 先写入 4 字节大端密文长度前缀。
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(ct)))
		if _, err := out.Write(lenBuf[:]); err != nil {
			return err
		}
		// 再写入密文主体（含 GCM 标签）。
		if _, err := out.Write(ct); err != nil {
			return err
		}
		// 若已处理最后一块则结束循环。
		if isLast == 1 {
			break
		}
		// 递增分块序号并交换双缓冲，将预读数据作为下一轮当前块。
		chunkIdx++
		buf, nextBuf = nextBuf, buf
		n = nextN
	}
	// 全部写入完成后标记成功，防止 defer 删除目标文件。
	ok = true
	return nil
}

// DecryptBackupFileStream 流式解密 SWENC2 加密备份并校验分块顺序与结束标记（防截断与篡改）。
func DecryptBackupFileStream(srcPath, dstPath, passphrase string) error {
	// 空口令直接返回 ErrPassphraseRequired。
	if strings.TrimSpace(passphrase) == "" {
		return ErrPassphraseRequired
	}
	// 打开加密源文件。
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	// 函数退出前关闭源文件。
	defer in.Close()

	// 读取并校验 34 字节 SWENC2 文件头。
	var header [6 + 16 + 8 + 4]byte
	if _, err := io.ReadFull(in, header[:]); err != nil {
		return ErrDecryptFailed
	}
	// 核对文件魔数是否为 SWENC2。
	if string(header[0:6]) != encMagicV2 {
		return ErrDecryptFailed
	}
	// 提取盐值、nonce 前缀与分块大小。
	salt := header[6:22]
	noncePrefix := header[22:30]
	chunkSize := binary.BigEndian.Uint32(header[30:34])
	// 限制分块大小在 (0, 16 MiB] 范围内，防止恶意头部触发超大内存分配。
	if chunkSize == 0 || chunkSize > 16<<20 {
		return ErrDecryptFailed
	}
	// 派生解密密钥并初始化 AES-GCM。
	key := deriveBackupKey(passphrase, salt)
	block, err := aes.NewCipher(key)
	if err != nil {
		return ErrDecryptFailed
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return ErrDecryptFailed
	}

	// 以仅属主可读写权限（0600）创建明文输出文件。
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	// 标记解密是否完整成功；失败时删除残余明文文件。
	ok := false
	defer func() {
		_ = out.Close()
		if !ok {
			_ = os.Remove(dstPath)
		}
	}()

	// 按严格递增的分块序号逐块解密并写入。
	var chunkIdx uint32
	for {
		// 读取 4 字节大端密文长度。
		var lenBuf [4]byte
		if _, err := io.ReadFull(in, lenBuf[:]); err != nil {
			return ErrDecryptFailed
		}
		ctLen := binary.BigEndian.Uint32(lenBuf[:])
		// 校验密文长度不少于 GCM 标签开销，且不超过 chunkSize + GCM 标签开销。
		if ctLen < uint32(gcm.Overhead()) || ctLen > chunkSize+uint32(gcm.Overhead()) {
			return ErrDecryptFailed
		}
		// 读取当前块的完整密文。
		ct := make([]byte, ctLen)
		if _, err := io.ReadFull(in, ct); err != nil {
			return ErrDecryptFailed
		}
		// 重建当前分块 nonce：noncePrefix(8) | chunkIdx(4, 大端)。
		var nonce [12]byte
		copy(nonce[0:8], noncePrefix)
		binary.BigEndian.PutUint32(nonce[8:12], chunkIdx)

		// 先按中间块（isLast=0）尝试认证解密。
		var aadMid [11]byte
		copy(aadMid[0:6], encMagicV2)
		binary.BigEndian.PutUint32(aadMid[6:10], chunkIdx)
		aadMid[10] = 0
		if plain, err := gcm.Open(nil, nonce[:], ct, aadMid[:]); err == nil {
			// 中间块解密成功，写入明文并继续处理下一块。
			if _, wErr := out.Write(plain); wErr != nil {
				return wErr
			}
			chunkIdx++
			continue
		}
		// 中间块认证失败时，改按结束块（isLast=1）再次尝试认证解密。
		aadMid[10] = 1
		plain, err := gcm.Open(nil, nonce[:], ct, aadMid[:])
		if err != nil {
			return ErrDecryptFailed
		}
		// 写入最后一块明文。
		if _, wErr := out.Write(plain); wErr != nil {
			return wErr
		}
		// 确认结束后无多余尾随数据。
		var trailing [1]byte
		if n, err := in.Read(trailing[:]); n > 0 || (err != nil && !errors.Is(err, io.EOF)) {
			return ErrDecryptFailed
		}
		// 结束块校验通过并已到达 EOF，退出循环。
		break
	}
	// 全部解密校验通过后标记成功，避免 defer 删除输出文件。
	ok = true
	return nil
}

// encryptedBackupMagic 读取文件头部魔数并识别 SWENC1/SWENC2 格式；非加密文件返回空串。
func encryptedBackupMagic(filePath string) (string, error) {
	// 打开待检测文件。
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	// 函数退出前关闭文件句柄。
	defer f.Close()
	// 读取与魔数等长（6 字节）的文件头。
	buf := make([]byte, len(encMagic))
	n, err := io.ReadFull(f, buf)
	// 文件不足 6 字节时视为非加密文件。
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// 若完整读取到已知魔数则返回对应字符串。
	if n == len(encMagic) {
		m := string(buf)
		if m == encMagic || m == encMagicV2 {
			return m, nil
		}
	}
	// 魔数不匹配时返回空串，表示普通未加密归档。
	return "", nil
}

// IsEncryptedBackup 通过魔数头判断备份文件是否为 SWENC1 / SWENC2 加密格式。
func IsEncryptedBackup(filePath string) (bool, error) {
	// 探测文件头魔数。
	m, err := encryptedBackupMagic(filePath)
	// 返回是否命中任一加密魔数及读取错误。
	return m != "", err
}

// DecryptBackupFileIfNeeded 在恢复前按需解密 SWENC2（流式）或旧版 SWENC1（上限 128 MiB）加密备份。
func DecryptBackupFileIfNeeded(srcPath, passphrase string) (plainPath string, cleanup bool, err error) {
	// 探测源文件是否为加密备份。
	magic, err := encryptedBackupMagic(srcPath)
	if err != nil {
		return "", false, err
	}
	// 未加密文件直接原样返回，无需清理。
	if magic == "" {
		return srcPath, false, nil
	}
	// 加密文件必须提供非空解密口令。
	if strings.TrimSpace(passphrase) == "" {
		return "", false, ErrPassphraseRequired
	}
	// 创建临时明文归档文件路径。
	tmp, err := os.CreateTemp("", "sw-decrypt-*"+BackupFileSuffix)
	if err != nil {
		return "", false, err
	}
	// 记录临时文件名并立即关闭占位句柄，由后续解密函数重新打开写入。
	tmpName := tmp.Name()
	_ = tmp.Close()
	// SWENC2 格式走流式分块解密分支。
	if magic == encMagicV2 {
		if err := DecryptBackupFileStream(srcPath, tmpName, passphrase); err != nil {
			// 解密失败时清理临时文件并返回错误。
			_ = os.Remove(tmpName)
			return "", false, err
		}
		// 返回明文临时路径并通知调用方用后清理。
		return tmpName, true, nil
	}
	// 旧版 SWENC1 走整包内存解密，先删除占位空文件并检查文件大小上限。
	_ = os.Remove(tmpName)
	info, err := os.Stat(srcPath)
	if err != nil {
		return "", false, err
	}
	// 超过 128 MiB 上限时拒绝读入内存，防止 OOM。
	if info.Size() > maxEncryptedRestoreBytes {
		return "", false, fmt.Errorf("%w: legacy SWENC1 archive exceeds 128 MiB limit", ErrDecryptFailed)
	}
	// 读取完整密文并执行内存解密。
	blob, err := os.ReadFile(srcPath)
	if err != nil {
		return "", false, err
	}
	plain, err := DecryptBackupBytes(blob, passphrase)
	if err != nil {
		return "", false, ErrDecryptFailed
	}
	// 将解密后的明文以 0600 权限写回临时路径。
	if err := os.WriteFile(tmpName, plain, 0o600); err != nil {
		_ = os.Remove(tmpName)
		return "", false, err
	}
	// 返回临时明文路径并通知调用方用后清理。
	return tmpName, true, nil
}

// shouldRunScheduled 根据当前时间、上次定时任务时间与策略判断是否到达下次备份周期。
func shouldRunScheduled(now, lastRun time.Time, policy BackupPolicy) bool {
	// 策略未启用或间隔小时数无效时不执行。
	if !policy.Enabled || policy.IntervalHours < 1 {
		return false
	}
	// 从未执行过定时备份时立即触发。
	if lastRun.IsZero() {
		return true
	}
	// 判断距上次执行是否已满配置的间隔小时数。
	return now.Sub(lastRun) >= time.Duration(policy.IntervalHours)*time.Hour
}

// sanitizeBackupErr 脱敏备份错误文本中的敏感值、去除换行并截断至 240 字节。
func sanitizeBackupErr(err error, secrets ...string) string {
	// 空错误直接返回空串。
	if err == nil {
		return ""
	}
	// 去除错误文本首尾空白。
	msg := strings.TrimSpace(err.Error())
	// 将传入的每个非空敏感字符串替换为脱敏占位符。
	for _, sec := range secrets {
		if sec != "" {
			msg = strings.ReplaceAll(msg, sec, "[REDACTED]")
		}
	}
	// 将换行与回车替换为空格，便于单行日志输出。
	msg = strings.ReplaceAll(msg, "\n", " ")
	msg = strings.ReplaceAll(msg, "\r", " ")
	// 超过 240 字节时直接截断。
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
}

// StartScheduler 启动进程内轻量定时备份调度器，按 backup_policy.json 自动入队备份任务。
func (s *Service) StartScheduler(ctx context.Context) {
	// 在独立后台 goroutine 中运行调度循环。
	go func() {
		// 等待启动延迟期间若收到上下文取消信号则直接退出。
		select {
		case <-ctx.Done():
			return
		case <-time.After(schedulerStartupDelay):
		}
		// 延迟结束后先执行一次定时备份检查。
		s.tryScheduledBackup(ctx)
		// 创建周期轮询定时器并在退出时释放。
		ticker := time.NewTicker(schedulerTickInterval)
		defer ticker.Stop()
		// 持续响应轮询滴答与退出信号。
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// 到达轮询周期时尝试入队定时备份。
				s.tryScheduledBackup(ctx)
			}
		}
	}()
}

// tryScheduledBackup 检查运行态、策略与历史记录，并在满足周期条件时入队一条定时备份任务。
func (s *Service) tryScheduledBackup(ctx context.Context) {
	// 运行时或数据库连接池尚未就绪时直接跳过本轮。
	if s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	// 加载当前备份策略，未启用或间隔非法时跳过。
	policy := s.LoadPolicy()
	if !policy.Enabled || policy.IntervalHours < 1 {
		return
	}
	// 查询是否已有 pending 或 running 状态的定时备份，避免重复并发入队。
	var activeCount int64
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FROM backup_records
		WHERE trigger_mode = 'scheduled' AND status IN ('pending', 'running')
	`).Scan(&activeCount); err != nil || activeCount > 0 {
		return
	}
	// 查询最近一次定时备份的创建时间；无记录时回退至公元元年零值时间。
	var lastRun time.Time
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT COALESCE(MAX(created_at), '0001-01-01'::timestamptz)
		FROM backup_records
		WHERE trigger_mode = 'scheduled'
	`).Scan(&lastRun); err != nil {
		return
	}
	// 判断是否到达下一次定时备份时间窗口。
	if !shouldRunScheduled(time.Now().UTC(), lastRun, policy) {
		return
	}
	// 入队定时备份任务，固定生成可读 Markdown 副本并按策略决定是否包含向量。
	if rec, err := s.EnqueueScheduled(ctx, CreateOptions{
		IncludeVectors:    policy.IncludeVectors,
		IncludeReadableMD: true,
	}); err != nil {
		// 入队失败时记录脱敏后的告警日志。
		slog.Warn("scheduled backup enqueue failed", "err", sanitizeBackupErr(err))
	} else {
		// 入队成功时记录备份 ID 与向量选项。
		slog.Info("scheduled backup enqueued", "backup_id", rec.ID, "include_vectors", policy.IncludeVectors)
	}
}

// UploadWebDAV 通过 HTTP PUT 推送备份到 WebDAV 目标。
func UploadWebDAV(ctx context.Context, endpoint, username, password, filename string, data []byte) error {
	// 去除端点尾部斜杠并拼接目标文件名。
	target := strings.TrimRight(endpoint, "/") + "/" + filename
	// 构造绑定上下文的 HTTP PUT 请求。
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, bytes.NewReader(data))
	if err != nil {
		return err
	}
	// 提供用户名时附加 HTTP Basic 认证头。
	if username != "" {
		req.SetBasicAuth(username, password)
	}
	// 将请求内容类型标记为二进制流。
	req.Header.Set("Content-Type", "application/octet-stream")
	// 使用 5 分钟超时的 HTTP 客户端发起上传请求。
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	// 函数退出前关闭响应体。
	defer resp.Body.Close()
	// 非 2xx 响应视为上传失败。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webdav upload status %d", resp.StatusCode)
	}
	return nil
}

// UploadS3SigV4 纯 Go AWS4-HMAC-SHA256 推送备份到 S3 / MinIO / R2 / OSS 兼容对象存储。
func UploadS3SigV4(ctx context.Context, endpoint, bucket, region, accessKey, secretKey, objectKey string, data []byte) error {
	// 未指定区域时默认使用 us-east-1。
	if region == "" {
		region = "us-east-1"
	}
	// 按 path-style 拼接对象存储上传地址并解析 URL。
	base := strings.TrimRight(endpoint, "/") + "/" + strings.Trim(bucket, "/") + "/" + strings.TrimLeft(objectKey, "/")
	u, err := url.Parse(base)
	if err != nil {
		return err
	}
	// 生成 AWS SigV4 所需的 UTC 时间戳与日期串。
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	// 计算请求体数据的 SHA-256 十六进制摘要。
	sum := sha256.Sum256(data)
	payloadHash := hex.EncodeToString(sum[:])

	// 组装规范化请求头、签名头列表与规范化请求字符串。
	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", u.Host, payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalReq := strings.Join([]string{"PUT", u.EscapedPath(), "", canonicalHeaders, signedHeaders, payloadHash}, "\n")
	// 对规范化请求计算 SHA-256，并构造凭证作用域与待签名字符串。
	crHash := sha256.Sum256([]byte(canonicalReq))
	scope := dateStamp + "/" + region + "/s3/aws4_request"
	strToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hex.EncodeToString(crHash[:])}, "\n")

	// 按 AWS SigV4 规范链式派生日期、区域、服务与签名密钥。
	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	// 计算十六进制签名并构造 Authorization 请求头。
	sig := hex.EncodeToString(hmacSHA256(kSigning, strToSign))
	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", accessKey, scope, signedHeaders, sig)

	// 构造绑定上下文的 HTTP PUT 上传请求。
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), bytes.NewReader(data))
	if err != nil {
		return err
	}
	// 设置 SigV4 校验头、授权头与二进制内容类型头。
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/octet-stream")
	// 使用 5 分钟超时的 HTTP 客户端发起请求。
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	// 函数退出前关闭响应体。
	defer resp.Body.Close()
	// 非 2xx 响应视为上传失败。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("s3 upload status %d", resp.StatusCode)
	}
	return nil
}

// hmacSHA256 使用指定密钥对输入字符串计算 HMAC-SHA256 摘要字节。
func hmacSHA256(key []byte, data string) []byte {
	// 创建 HMAC-SHA256 计算器。
	h := hmac.New(sha256.New, key)
	// 写入待签名数据。
	h.Write([]byte(data))
	// 返回计算结果字节切片。
	return h.Sum(nil)
}

// RotateLocalBackups 按保留份数清理最旧的本地备份文件。
func (s *Service) RotateLocalBackups(keep int) {
	// 保留份数非正数时跳过清理。
	if keep <= 0 {
		return
	}
	// 读取本地备份目录条目，失败时静默返回。
	entries, err := os.ReadDir(s.backupDir)
	if err != nil {
		return
	}
	// 筛选非目录且符合未加密或加密备份后缀的文件名。
	files := []string{}
	for _, e := range entries {
		if !e.IsDir() && (strings.HasSuffix(e.Name(), BackupFileSuffix) || strings.HasSuffix(e.Name(), BackupFileSuffix+encSuffix)) {
			files = append(files, e.Name())
		}
	}
	// 按文件名字典序降序排列（保留排在前面的最新文件）。
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	// 删除超出保留份数上限的较旧备份文件。
	for i := keep; i < len(files); i++ {
		_ = os.Remove(filepath.Join(s.backupDir, files[i]))
	}
}

// policyPath 返回本地备份策略 JSON 文件的完整路径。
func (s *Service) policyPath() string { return filepath.Join(s.cfg.DataDir, policyFileName) }

// LoadPolicy 读取本地备份策略（0600 文件）。
func (s *Service) LoadPolicy() BackupPolicy {
	// 初始化默认策略：每天备份、保留 7 份、不推送异地。
	p := BackupPolicy{IntervalHours: 24, RetentionCount: 7, RemoteType: "none"}
	// 读取策略文件，不存在或读取失败时返回默认值。
	raw, err := os.ReadFile(s.policyPath())
	if err != nil {
		return p
	}
	// 解析 JSON 并覆盖默认值（解析错误时保留已填充字段）。
	_ = json.Unmarshal(raw, &p)
	// 对非法或缺失数值字段回填默认下限。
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
	// 先加载当前策略以复用未重新提交的敏感凭证。
	cur := s.LoadPolicy()
	// 密钥字段为空时保留现有值。
	if in.RemoteSecretKey == "" {
		in.RemoteSecretKey = cur.RemoteSecretKey
	}
	// 加密口令为空时保留现有值。
	if in.EncryptPass == "" {
		in.EncryptPass = cur.EncryptPass
	}
	// 对非法或缺失的间隔小时数和保留份数回填默认值。
	if in.IntervalHours < 1 {
		in.IntervalHours = 24
	}
	if in.RetentionCount < 1 {
		in.RetentionCount = 7
	}
	// 序列化为缩进格式 JSON。
	raw, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return err
	}
	// 以仅属主可读写权限（0600）写入策略文件。
	return os.WriteFile(s.policyPath(), raw, 0o600)
}

// GetPolicy 返回脱敏后的备份策略。
func (h *Handler) GetPolicy(w http.ResponseWriter, r *http.Request) {
	// 读取本地备份策略。
	p := h.svc.LoadPolicy()
	// 记录敏感字段是否已配置，供前端回显状态。
	hasSecret := p.RemoteSecretKey != ""
	hasPass := p.EncryptPass != ""
	// 清空敏感字段，禁止通过接口回显明文。
	p.RemoteSecretKey = ""
	p.EncryptPass = ""
	// 返回 200 及脱敏后的策略与凭证存在标志。
	httpx.Data(w, http.StatusOK, map[string]any{
		"policy":            p,
		"has_remote_secret": hasSecret,
		"has_encrypt_pass":  hasPass,
	})
}

// UpdatePolicy 保存定时与异地备份策略。
func (h *Handler) UpdatePolicy(w http.ResponseWriter, r *http.Request) {
	// 解析请求体中的备份策略配置。
	var in BackupPolicy
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 校验异地存储类型仅允许 none、webdav 或 s3。
	if in.RemoteType != "none" && in.RemoteType != "webdav" && in.RemoteType != "s3" {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REMOTE", "仅支持 none / webdav / s3")
		return
	}
	// 持久化策略（内部保留未重填的敏感字段）。
	if err := h.svc.SavePolicy(in); err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "保存备份策略失败")
		return
	}
	// 记录策略更新成功的审计事件（不写入敏感密钥内容）。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.policy_update",
		ResourceType: "backup_policy",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新自动与异地备份策略",
		Details: map[string]any{
			"enabled":         in.Enabled,
			"interval_hours":  in.IntervalHours,
			"retention_count": in.RetentionCount,
			"include_vectors": in.IncludeVectors,
			"remote_type":     in.RemoteType,
		},
	})
	// 返回 200 与成功确认标志。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}
