// Package crypto 提供基于 Argon2id 的密码哈希生成与校验功能。
package crypto

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2id 默认参数配置，兼顾抗暴力破解强度与登录响应耗时。
const (
	// argonTime 指定 Argon2id 迭代次数。
	argonTime = 1
	// argonMemory 指定 Argon2id 内存开销（单位：KiB，64*1024 即 64 MiB）。
	argonMemory = 64 * 1024
	// argonThreads 指定 Argon2id 并行度（线程数）。
	argonThreads = 4
	// argonKeyLen 指定派生哈希密钥的字节长度。
	argonKeyLen = 32
	// argonSaltLen 指定每份密码独立随机盐的字节长度。
	argonSaltLen = 16
)

// HashPassword 使用 Argon2id 生成 PHC 编码格式的密码哈希字符串。
func HashPassword(password string) (string, error) {
	// 分配随机盐缓冲区。
	salt := make([]byte, argonSaltLen)
	// 从密码学安全随机源生成盐值，防止彩虹表攻击。
	if _, err := rand.Read(salt); err != nil {
		// 随机源异常时返回空串和错误。
		return "", err
	}
	// 使用预设 Argon2id 参数对密码字节和盐派生定长哈希。
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	// 按 PHC 字符串格式拼接算法标识、版本、参数、无填充 Base64 盐与哈希。
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory,
		argonTime,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// VerifyPassword 校验明文密码与 PHC 编码的 Argon2id 哈希是否匹配。
func VerifyPassword(password, encoded string) bool {
	// 以 $ 分隔符拆解 PHC 字符串，期望格式为 "" / "argon2id" / "v=19" / 参数 / 盐 / 哈希。
	parts := strings.Split(encoded, "$")
	// 校验分段数量和算法名，非法格式直接拒绝。
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}

	// memory 记录从哈希串解析出的内存开销（KiB）。
	var memory uint32
	// timeCost 记录从哈希串解析出的迭代次数。
	var timeCost uint32
	// threads 记录从哈希串解析出的并行度。
	var threads uint8
	// 解析参数段 m=<memory>,t=<time>,p=<threads>，失败则判定不匹配。
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); err != nil {
		return false
	}

	// 解码无填充 Base64 编码的盐值。
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	// 盐值解码失败时返回 false。
	if err != nil {
		return false
	}
	// 解码无填充 Base64 编码的目标哈希值。
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	// 目标哈希解码失败时返回 false。
	if err != nil {
		return false
	}

	// 使用存储的参数、盐值和目标长度重新计算候选密码的 Argon2id 哈希。
	got := argon2.IDKey([]byte(password), salt, timeCost, memory, threads, uint32(len(want)))
	// 采用常量时间比较防止时序侧信道泄露，返回 1 表示完全相等。
	return subtle.ConstantTimeCompare(got, want) == 1
}
