// 文件说明：定义内置主流云端与本地私有推理模型配置模板预设。

package modelcfg

import "github.com/synapwiki/synapwiki/server/internal/httpx"

// Preset 描述内置的云端或本地私有模型配置模板。
type Preset struct {
	// ID 预设唯一标识（如 openai、ollama）。
	ID string `json:"id"`
	// Label 前端展示名称。
	Label string `json:"label"`
	// Provider 模型服务提供商标识。
	Provider string `json:"provider"`
	// BaseURL 服务默认 API 基础地址。
	BaseURL string `json:"base_url"`
	// IsLocal 标识是否为本地或内网私有推理服务。
	IsLocal bool `json:"is_local"`
	// DefaultChat 预设推荐的默认对话模型标识。
	DefaultChat string `json:"default_chat"`
	// DefaultEmbed 预设推荐的默认 Embedding 向量模型标识。
	DefaultEmbed string `json:"default_embed"`
	// DefaultEmbedDim 预设默认 Embedding 模型向量维度，为空时省略 JSON 输出。
	DefaultEmbedDim int `json:"default_embed_dim,omitempty"`
	// DefaultRerank 预设推荐的默认重排模型标识，为空时省略 JSON 输出。
	DefaultRerank string `json:"default_rerank,omitempty"`
	// DefaultVLM 预设推荐的默认视觉多模态模型标识，为空时省略 JSON 输出。
	DefaultVLM string `json:"default_vlm,omitempty"`
}

// Presets 返回内置主流云端与本地私有推理预设列表。
func Presets() []Preset {
	return PresetsForLocale(httpx.LocaleZH)
}

// PresetsForLocale 按请求语言返回内置模型配置预设列表。
func PresetsForLocale(locale string) []Preset {
	isEN := httpx.NormalizeLocale(locale) == httpx.LocaleEN
	label := func(zh, en string) string {
		if isEN {
			return en
		}
		return zh
	}
	// 返回固定顺序的内置预设模板切片供管理端快速填充表单。
	return []Preset{
		// OpenAI 官方及兼容协议的云端预设。
		{
			ID:              "openai",
			Label:           label("OpenAI 兼容", "OpenAI Compatible"),
			Provider:        "openai",
			BaseURL:         "https://api.openai.com/v1",
			IsLocal:         false,
			DefaultChat:     "gpt-4o-mini",
			DefaultEmbed:    "text-embedding-3-small",
			DefaultEmbedDim: 1536,
			DefaultVLM:      "gpt-4o-mini",
		},
		// DeepSeek 云端对话模型预设。
		{
			ID:          "deepseek",
			Label:       "DeepSeek",
			Provider:    "deepseek",
			BaseURL:     "https://api.deepseek.com/v1",
			IsLocal:     false,
			DefaultChat: "deepseek-chat",
		},
		// 硅基流动云端多能力模型预设（覆盖对话、向量、重排与视觉）。
		{
			ID:              "siliconflow",
			Label:           label("硅基流动 (SiliconFlow)", "SiliconFlow"),
			Provider:        "siliconflow",
			BaseURL:         "https://api.siliconflow.cn/v1",
			IsLocal:         false,
			DefaultChat:     "Qwen/Qwen2.5-Coder-32B-Instruct",
			DefaultEmbed:    "BAAI/bge-m3",
			DefaultEmbedDim: 1024,
			DefaultRerank:   "BAAI/bge-reranker-v2-m3",
			DefaultVLM:      "Qwen/Qwen2.5-VL-7B-Instruct",
		},
		// 阿里云通义千问 DashScope OpenAI 兼容接口预设。
		{
			ID:              "qwen",
			Label:           label("通义千问 (DashScope 兼容)", "Qwen (DashScope Compatible)"),
			Provider:        "qwen",
			BaseURL:         "https://dashscope.aliyuncs.com/compatible-mode/v1",
			IsLocal:         false,
			DefaultChat:     "qwen-plus",
			DefaultEmbed:    "text-embedding-v3",
			DefaultEmbedDim: 1024,
			DefaultVLM:      "qwen-vl-plus",
		},
		// Ollama 本地私有部署预设（使用原生地址，不带 /v1 后缀）。
		{
			ID:              "ollama",
			Label:           label("Ollama (本地私有)", "Ollama (Local)"),
			Provider:        "ollama",
			BaseURL:         "http://127.0.0.1:11434",
			IsLocal:         true,
			DefaultChat:     "qwen2.5-coder:7b",
			DefaultEmbed:    "bge-m3",
			DefaultEmbedDim: 1024,
			DefaultVLM:      "qwen2.5vl:7b",
		},
		// LM Studio 本地 OpenAI 兼容服务预设。
		{
			ID:              "lmstudio",
			Label:           label("LM Studio (本地 OpenAI 兼容)", "LM Studio (Local OpenAI Compatible)"),
			Provider:        "lmstudio",
			BaseURL:         "http://127.0.0.1:1234/v1",
			IsLocal:         true,
			DefaultChat:     "qwen2.5-coder-7b-instruct",
			DefaultEmbed:    "text-embedding-bge-m3",
			DefaultEmbedDim: 1024,
		},
		// vLLM 内网推理服务预设（默认提供对话模型示例）。
		{
			ID:          "vllm",
			Label:       label("vLLM (内网推理)", "vLLM (Self-hosted)"),
			Provider:    "vllm",
			BaseURL:     "http://127.0.0.1:8000/v1",
			IsLocal:     true,
			DefaultChat: "deepseek-ai/DeepSeek-R1-Distill-Qwen-7B",
		},
		// Xinference 内网推理服务预设（覆盖对话、向量与重排）。
		{
			ID:              "xinference",
			Label:           label("Xinference (内网推理)", "Xinference (Self-hosted)"),
			Provider:        "xinference",
			BaseURL:         "http://127.0.0.1:9997/v1",
			IsLocal:         true,
			DefaultChat:     "qwen2.5-instruct",
			DefaultEmbed:    "bge-m3",
			DefaultEmbedDim: 1024,
			DefaultRerank:   "bge-reranker-v2-m3",
		},
	}
}
