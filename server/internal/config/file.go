package config

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
)

type fileConfig struct {
	DatabaseURL    string `json:"database_url,omitempty"`
	DatabaseURLEnc string `json:"database_url_enc,omitempty"`
}

// ReadDatabaseURL 从 config.json 读取数据库连接串；文件不存在时返回空串。
func ReadDatabaseURL(path string, masterKey []byte) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	var stored fileConfig
	if err := json.Unmarshal(raw, &stored); err != nil {
		return "", fmt.Errorf("parse config.json: %w", err)
	}
	if stored.DatabaseURLEnc != "" {
		if len(masterKey) != 32 {
			return "", fmt.Errorf("SW_MASTER_KEY is required to decrypt config.json")
		}
		payload, err := hex.DecodeString(stored.DatabaseURLEnc)
		if err != nil {
			return "", fmt.Errorf("decode encrypted database url: %w", err)
		}
		plain, err := crypto.DecryptAESGCM(masterKey, payload)
		if err != nil {
			return "", fmt.Errorf("decrypt database url: %w", err)
		}
		return string(plain), nil
	}
	return stored.DatabaseURL, nil
}

// WriteDatabaseURL 以 0600 权限原子写入 config.json，不在日志中输出连接串。
func WriteDatabaseURL(path, databaseURL string, masterKey []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	stored := fileConfig{}
	if len(masterKey) == 32 {
		encrypted, err := crypto.EncryptAESGCM(masterKey, []byte(databaseURL))
		if err != nil {
			return err
		}
		stored.DatabaseURLEnc = hex.EncodeToString(encrypted)
	} else {
		stored.DatabaseURL = databaseURL
	}
	raw, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Chmod(path, 0o600)
}
