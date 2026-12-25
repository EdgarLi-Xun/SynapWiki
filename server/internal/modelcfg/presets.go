package modelcfg

// Preset 描述内置的云端或本地私有模型配置模板。
type Preset struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	Provider        string `json:"provider"`
	BaseURL         string `json:"base_url"`
	IsLocal         bool   `json:"is_local"`
	DefaultChat     string `json:"default_chat"`
	DefaultEmbed    string `json:"default_embed"`
	DefaultEmbedDim int    `json:"default_embed_dim,omitempty"`
	DefaultRerank   string `json:"default_rerank,omitempty"`
	DefaultVLM      string `json:"default_vlm,omitempty"`
}

// Presets 返回内置主流云端与本地私有推理预设列表。
func Presets() []Preset {
	return []Preset{
		{
			ID:              "openai",
			Label:           "OpenAI 兼容",
			Provider:        "openai",
			BaseURL:         "https://api.openai.com/v1",
			IsLocal:         false,
			DefaultChat:     "gpt-4o-mini",
			DefaultEmbed:    "text-embedding-3-small",
			DefaultEmbedDim: 1536,
			DefaultVLM:      "gpt-4o-mini",
		},
		{
			ID:          "deepseek",
			Label:       "DeepSeek",
			Provider:    "deepseek",
			BaseURL:     "https://api.deepseek.com/v1",
			IsLocal:     false,
			DefaultChat: "deepseek-chat",
		},
		{
			ID:              "siliconflow",
			Label:           "硅基流动 (SiliconFlow)",
			Provider:        "siliconflow",
			BaseURL:         "https://api.siliconflow.cn/v1",
			IsLocal:         false,
			DefaultChat:     "Qwen/Qwen2.5-Coder-32B-Instruct",
			DefaultEmbed:    "BAAI/bge-m3",
			DefaultEmbedDim: 1024,
			DefaultRerank:   "BAAI/bge-reranker-v2-m3",
			DefaultVLM:      "Qwen/Qwen2.5-VL-7B-Instruct",
		},
		{
			ID:              "qwen",
			Label:           "通义千问 (DashScope 兼容)",
			Provider:        "qwen",
			BaseURL:         "https://dashscope.aliyuncs.com/compatible-mode/v1",
			IsLocal:         false,
			DefaultChat:     "qwen-plus",
			DefaultEmbed:    "text-embedding-v3",
			DefaultEmbedDim: 1024,
			DefaultVLM:      "qwen-vl-plus",
		},
		{
			ID:              "ollama",
			Label:           "Ollama (本地私有)",
			Provider:        "ollama",
			BaseURL:         "http://127.0.0.1:11434",
			IsLocal:         true,
			DefaultChat:     "qwen2.5-coder:7b",
			DefaultEmbed:    "bge-m3",
			DefaultEmbedDim: 1024,
			DefaultVLM:      "qwen2.5vl:7b",
		},
		{
			ID:              "lmstudio",
			Label:           "LM Studio (本地 OpenAI 兼容)",
			Provider:        "lmstudio",
			BaseURL:         "http://127.0.0.1:1234/v1",
			IsLocal:         true,
			DefaultChat:     "qwen2.5-coder-7b-instruct",
			DefaultEmbed:    "text-embedding-bge-m3",
			DefaultEmbedDim: 1024,
		},
		{
			ID:          "vllm",
			Label:       "vLLM (内网推理)",
			Provider:    "vllm",
			BaseURL:     "http://127.0.0.1:8000/v1",
			IsLocal:     true,
			DefaultChat: "deepseek-ai/DeepSeek-R1-Distill-Qwen-7B",
		},
		{
			ID:              "xinference",
			Label:           "Xinference (内网推理)",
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
