// Package crypto 提供 SHA-256 摘要计算与随机令牌生成能力。
package crypto

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

// SHA256Hex 返回输入字符串的 SHA-256 小写十六进制摘要。
func SHA256Hex(value string) string {
	// 对 UTF-8 字节序列计算 32 字节 SHA-256 摘要。
	sum := sha256.Sum256([]byte(value))
	// 将定长数组切片后编码为十六进制字符串并返回。
	return hex.EncodeToString(sum[:])
}

// RandomToken 生成指定随机字节数的十六进制令牌（仅含 [0-9a-f]，天然 URL 安全，输出长度为 2*nbytes）。
func RandomToken(nbytes int) (string, error) {
	// 分配待填充随机字节的缓冲区。
	buf := make([]byte, nbytes)
	// 使用密码学安全随机源填充缓冲区。
	if _, err := rand.Read(buf); err != nil {
		// 读取随机源失败时返回空串与错误。
		return "", err
	}
	// 编码为十六进制字符串并返回。
	return hex.EncodeToString(buf), nil
}
