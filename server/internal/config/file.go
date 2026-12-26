// 文件 file.go 实现 config.json 中数据库连接串的加解密读取与原子写入。

package config

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
)

// fileConfig 对应磁盘上 config.json 的持久化结构。
type fileConfig struct {
	// DatabaseURL 为明文数据库连接串；未配置主密钥写入时使用，序列化为空则省略。
	DatabaseURL string `json:"database_url,omitempty"`
	// DatabaseURLEnc 为 AES-GCM 加密并经十六进制编码的数据库连接串；配置主密钥时优先使用。
	DatabaseURLEnc string `json:"database_url_enc,omitempty"`
}

// ReadDatabaseURL 从 config.json 读取数据库连接串；文件不存在时返回空串。
func ReadDatabaseURL(path string, masterKey []byte) (string, error) {
	// 从指定路径读取 config.json 原始内容。
	raw, err := os.ReadFile(path)
	// 处理文件读取失败情况。
	if err != nil {
		// 文件不存在视为尚未初始化，返回空串且不报错。
		if os.IsNotExist(err) {
			return "", nil
		}
		// 其他 IO 错误直接向上传递。
		return "", err
	}
	// 定义反序列化目标结构体。
	var stored fileConfig
	// 解析 JSON 内容到 fileConfig。
	if err := json.Unmarshal(raw, &stored); err != nil {
		// JSON 格式非法时包装错误返回。
		return "", fmt.Errorf("parse config.json: %w", err)
	}
	// 若存在密文字段，则优先使用主密钥解密还原连接串。
	if stored.DatabaseURLEnc != "" {
		// 校验主密钥长度必须为 32 字节（AES-256）。
		if len(masterKey) != 32 {
			// 缺少有效主密钥时拒绝解密并返回错误。
			return "", fmt.Errorf("SW_MASTER_KEY is required to decrypt config.json")
		}
		// 将十六进制密文字符串解码为原始字节负载。
		payload, err := hex.DecodeString(stored.DatabaseURLEnc)
		// 解码失败时包装错误返回。
		if err != nil {
			return "", fmt.Errorf("decode encrypted database url: %w", err)
		}
		// 调用 AES-GCM 解密数据库 URL 密文。
		plain, err := crypto.DecryptAESGCM(masterKey, payload)
		// 解密或认证标签校验失败时包装错误返回。
		if err != nil {
			return "", fmt.Errorf("decrypt database url: %w", err)
		}
		// 返回解密后的明文连接串。
		return string(plain), nil
	}
	// 未存储密文时直接返回明文字段。
	return stored.DatabaseURL, nil
}

// WriteDatabaseURL 以 0600 权限原子写入 config.json，不在日志中输出连接串。
func WriteDatabaseURL(path, databaseURL string, masterKey []byte) error {
	// 确保父目录存在，并限制目录权限为 0700（仅属主可访问）。
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		// 创建目录失败时直接返回错误。
		return err
	}
	// 初始化待持久化的配置对象。
	stored := fileConfig{}
	// 提供了 32 字节主密钥时对连接串执行 AES-GCM 加密落盘。
	if len(masterKey) == 32 {
		// 使用主密钥加密数据库连接串字节。
		encrypted, err := crypto.EncryptAESGCM(masterKey, []byte(databaseURL))
		// 加密失败时中止写入并返回错误。
		if err != nil {
			return err
		}
		// 将密文编码为十六进制字符串存入加密字段。
		stored.DatabaseURLEnc = hex.EncodeToString(encrypted)
	} else {
		// 未提供有效主密钥时直接保存明文连接串。
		stored.DatabaseURL = databaseURL
	}
	// 将配置结构体格式化为带两个空格缩进的 JSON 字节。
	raw, err := json.MarshalIndent(stored, "", "  ")
	// 序列化失败时返回错误。
	if err != nil {
		return err
	}
	// 构造同目录下的临时文件路径，便于同文件系统原子重命名。
	tmp := path + ".tmp"
	// 先以 0600 权限写入临时文件，避免写入中断损坏目标文件。
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	// 通过 Rename 原子替换正式 config.json。
	if err := os.Rename(tmp, path); err != nil {
		// 替换失败时尽力清理临时文件，防止残留敏感配置。
		_ = os.Remove(tmp)
		return err
	}
	// 显式收紧最终文件权限为 0600，确保仅属主可读写。
	return os.Chmod(path, 0o600)
}
