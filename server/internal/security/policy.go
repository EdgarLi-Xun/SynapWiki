package security

import "encoding/json"

// SpacePolicy 描述空间级安全开关（存储于 spaces.settings JSONB）。
type SpacePolicy struct {
	SecretScanEnabled     bool `json:"secret_scan_enabled"`
	CloudRedactionEnabled bool `json:"cloud_redaction_enabled"`
}

// ParseSpacePolicy 从 spaces.settings 解析安全开关，缺失字段默认开启。
func ParseSpacePolicy(raw []byte) SpacePolicy {
	p := SpacePolicy{
		SecretScanEnabled:     true,
		CloudRedactionEnabled: true,
	}
	if len(raw) == 0 {
		return p
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return p
	}
	if v, ok := m["secret_scan_enabled"].(bool); ok {
		p.SecretScanEnabled = v
	}
	if v, ok := m["cloud_redaction_enabled"].(bool); ok {
		p.CloudRedactionEnabled = v
	}
	return p
}
