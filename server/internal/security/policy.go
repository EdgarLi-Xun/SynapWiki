// 本文件定义空间级安全开关策略结构及 spaces.settings JSONB 解析逻辑。
package security

import "encoding/json"

// SpacePolicy 描述空间级安全开关（存储于 spaces.settings JSONB）。
type SpacePolicy struct {
	// SecretScanEnabled 表示是否启用敏感信息扫描；true 为启用，false 为关闭，缺失时默认 true。
	SecretScanEnabled bool `json:"secret_scan_enabled"`
	// CloudRedactionEnabled 表示发往云端模型前是否启用动态脱敏；true 为启用，false 为关闭，缺失时默认 true。
	CloudRedactionEnabled bool `json:"cloud_redaction_enabled"`
}

// ParseSpacePolicy 从 spaces.settings 解析安全开关，缺失字段默认开启。
func ParseSpacePolicy(raw []byte) SpacePolicy {
	// 初始化默认策略，确保未配置或异常配置时均保持最严格的安全开关开启状态。
	p := SpacePolicy{
		// 默认开启敏感信息扫描。
		SecretScanEnabled: true,
		// 默认开启云端调用脱敏。
		CloudRedactionEnabled: true,
	}
	// 配置为空切片时直接返回默认策略。
	if len(raw) == 0 {
		return p
	}
	// 定义通用键值映射用于按字段读取布尔开关。
	var m map[string]any
	// 解析 JSONB 字节内容，解析失败时回退到默认安全策略。
	if err := json.Unmarshal(raw, &m); err != nil {
		return p
	}
	// 若存在 secret_scan_enabled 且类型为 bool，则覆盖默认扫描开关。
	if v, ok := m["secret_scan_enabled"].(bool); ok {
		p.SecretScanEnabled = v
	}
	// 若存在 cloud_redaction_enabled 且类型为 bool，则覆盖默认脱敏开关。
	if v, ok := m["cloud_redaction_enabled"].(bool); ok {
		p.CloudRedactionEnabled = v
	}
	// 返回合并默认兜底值后的空间安全策略。
	return p
}
