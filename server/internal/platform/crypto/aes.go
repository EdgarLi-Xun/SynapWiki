// Package crypto 提供对称加密、摘要、随机令牌与密码哈希等安全原语。
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
	"io"
)

// EncryptAESGCM 使用 AES-GCM 加密明文（传入 32 字节密钥时为 AES-256-GCM），返回 nonce+ciphertext。
func EncryptAESGCM(key, plaintext []byte) ([]byte, error) {
	// 根据密钥长度创建 AES 分组密码实例。
	block, err := aes.NewCipher(key)
	// 密钥长度非法等错误直接返回。
	if err != nil {
		return nil, err
	}
	// 将 AES 分组密码包装为 GCM 认证加密模式。
	gcm, err := cipher.NewGCM(block)
	// 包装失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 分配与 GCM 要求等长的随机 nonce 缓冲区。
	nonce := make([]byte, gcm.NonceSize())
	// 从密码学安全随机源填满 nonce，避免复用导致安全性退化。
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	// 以 nonce 作为输出前缀，追加加密密文与认证标签后返回。
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// DecryptAESGCM 解密 EncryptAESGCM 生成的 nonce+ciphertext 负载。
func DecryptAESGCM(key, payload []byte) ([]byte, error) {
	// 根据密钥创建 AES 分组密码实例。
	block, err := aes.NewCipher(key)
	// 密钥长度非法等错误直接返回。
	if err != nil {
		return nil, err
	}
	// 将 AES 分组密码包装为 GCM 认证加密模式。
	gcm, err := cipher.NewGCM(block)
	// 包装失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 校验密文负载长度是否至少能容纳前置 nonce。
	if len(payload) < gcm.NonceSize() {
		return nil, fmt.Errorf("ciphertext too short")
	}
	// 切分前置 nonce 与后续密文（含认证标签）。
	nonce, ciphertext := payload[:gcm.NonceSize()], payload[gcm.NonceSize():]
	// 执行解密并验证 GCM 认证标签，失败时返回错误。
	return gcm.Open(nil, nonce, ciphertext, nil)
}
