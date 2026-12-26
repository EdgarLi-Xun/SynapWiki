// Package modelcfg 提供 AI 模型配置管理、API Key 加解密、内置预设模板、任务路由规则与连通性探活能力。
package modelcfg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
)

// 模型配置领域哨兵错误定义。
var (
	// ErrNotFound 表示目标模型或路由记录不存在。
	ErrNotFound = errors.New("model not found")
	// ErrInvalid 表示模型配置、类型或扩展参数校验未通过。
	ErrInvalid = errors.New("invalid model configuration")
)

// validModelTypes 定义系统支持的模型能力类型及规范排序顺序。
var validModelTypes = []string{"chat", "embedding", "rerank", "vlm"}

// indexedEmbedDims 记录数据库已预建 halfvec HNSW 部分索引的 Embedding 向量维度集合。
var indexedEmbedDims = map[int]bool{
	// 768 维向量已预建部分索引。
	768: true,
	// 1024 维向量已预建部分索引。
	1024: true,
	// 1536 维向量已预建部分索引。
	1536: true,
}

// PublicModel 对外返回脱敏模型配置，永不暴露 api_key_encrypted 或明文 Key。
// ModelType 与 IsDefault 为兼容旧调用方的派生字段，权威数据以 ModelTypes 与 DefaultFor 为准。
type PublicModel struct {
	// ID 模型配置主键 UUID。
	ID uuid.UUID `json:"id"`
	// Name 模型配置展示名称。
	Name string `json:"name"`
	// ModelTypes 模型已启用的能力类型列表（取值来自 validModelTypes）。
	ModelTypes []string `json:"model_types"`
	// DefaultFor 该模型作为默认模型生效的能力类型列表（ModelTypes 的子集）。
	DefaultFor []string `json:"default_for"`
	// ModelType 兼容旧版调用方的派生主类型（取 ModelTypes 首项）。
	ModelType string `json:"model_type"`
	// Provider 模型服务提供商标识（如 openai、ollama、siliconflow）。
	Provider string `json:"provider"`
	// BaseURL 规范化后的模型服务基础地址。
	BaseURL string `json:"base_url"`
	// ModelIdentifier 远端或本地服务端点对应的模型名称标识。
	ModelIdentifier string `json:"model_identifier"`
	// HasAPIKey 标识数据库中是否保存有非空加密 API Key。
	HasAPIKey bool `json:"has_api_key"`
	// EmbeddingDim 向量模型输出维度；为 nil 表示未配置或尚未探活回填。
	EmbeddingDim *int `json:"embedding_dim"`
	// DimWarning 非预建索引 Embedding 维度的性能告警提示，无告警时省略序列化。
	DimWarning string `json:"dim_warning,omitempty"`
	// IsLocal 标识是否为本地或内网私有部署模型。
	IsLocal bool `json:"is_local"`
	// IsDefault 兼容旧版调用方的派生默认标记（DefaultFor 非空时为 true）。
	IsDefault bool `json:"is_default"`
	// ExtraConfig 端点扩展配置 JSON（如 reasoning_effort、max_tokens）。
	ExtraConfig json.RawMessage `json:"extra_config"`
	// CreatedAt 模型配置创建时间。
	CreatedAt time.Time `json:"created_at"`
}

// CreateInput 新建模型请求；优先使用 ModelTypes/DefaultFor，兼容旧版单值 ModelType/IsDefault。
type CreateInput struct {
	// Name 模型配置展示名称。
	Name string `json:"name"`
	// ModelTypes 启用的模型能力类型列表（优先字段）。
	ModelTypes []string `json:"model_types"`
	// DefaultFor 需要设为默认的能力类型列表（优先字段）。
	DefaultFor []string `json:"default_for"`
	// ModelType 兼容旧版单类型字段，仅在 ModelTypes 为空时生效。
	ModelType string `json:"model_type"`
	// Provider 模型服务提供商标识。
	Provider string `json:"provider"`
	// BaseURL 模型服务基础 URL。
	BaseURL string `json:"base_url"`
	// ModelIdentifier 实际调用使用的模型标识符。
	ModelIdentifier string `json:"model_identifier"`
	// APIKey 明文 API Key；入库前经 AES-GCM 加密，空白字符串表示不存储密钥。
	APIKey string `json:"api_key"`
	// EmbeddingDim 可选向量维度，非 nil 时必须大于 0。
	EmbeddingDim *int `json:"embedding_dim"`
	// IsLocal 标识是否为本地或内网私有模型服务。
	IsLocal bool `json:"is_local"`
	// IsDefault 兼容旧版默认标记，仅在 DefaultFor 为 nil 时生效。
	IsDefault bool `json:"is_default"`
	// ExtraConfig 可选端点扩展配置 JSON；为空时默认 `{}`。
	ExtraConfig json.RawMessage `json:"extra_config"`
}

// UpdateInput 更新模型请求；APIKey 为 nil 时保留原密文，为空串时清空。
// 传入 DefaultType 可原子切换单个类型的默认状态，避免覆盖其他类型的默认设置。
type UpdateInput struct {
	// Name 待更新展示名称；为 nil 时保留原值。
	Name *string `json:"name"`
	// ModelTypes 待更新能力类型列表；为 nil 时按 ModelType 或原值处理。
	ModelTypes *[]string `json:"model_types"`
	// DefaultFor 待更新默认类型列表；为 nil 时保留原默认中仍有效的项。
	DefaultFor *[]string `json:"default_for"`
	// ModelType 兼容旧版单类型更新字段，仅在 ModelTypes 为 nil 时生效。
	ModelType *string `json:"model_type"`
	// DefaultType 指定单独切换默认状态的能力类型，配合 IsDefault 使用。
	DefaultType *string `json:"default_type"`
	// Provider 待更新提供商标识；为 nil 时保留原值。
	Provider *string `json:"provider"`
	// BaseURL 待更新基础地址；为 nil 时保留原值。
	BaseURL *string `json:"base_url"`
	// ModelIdentifier 待更新模型标识；为 nil 时保留原值。
	ModelIdentifier *string `json:"model_identifier"`
	// APIKey 待更新 API Key；nil 保留原密文，空白串清空，非空串重新加密覆盖。
	APIKey *string `json:"api_key"`
	// EmbeddingDim 待更新向量维度；为 nil 时保留原值，非 nil 时必须大于 0。
	EmbeddingDim *int `json:"embedding_dim"`
	// IsLocal 待更新本地私有标记；为 nil 时保留原值。
	IsLocal *bool `json:"is_local"`
	// IsDefault 默认开关；配合 DefaultType 或旧版单类型字段使用，为 nil 时默认置 true（仅 DefaultType 分支）。
	IsDefault *bool `json:"is_default"`
	// ExtraConfig 待更新扩展配置 JSON；为空切片时保留原值。
	ExtraConfig json.RawMessage `json:"extra_config"`
}

// ProtocolTestResult 描述单一协议类型的探活结果。
type ProtocolTestResult struct {
	// OK 表示当前协议探活是否成功。
	OK bool `json:"ok"`
	// LatencyMs 本次探活请求耗时（单位：毫秒）。
	LatencyMs int64 `json:"latency_ms"`
	// DetectedDim 向量探活自动检测到的输出维度，未检测时省略。
	DetectedDim int `json:"detected_dim,omitempty"`
	// DimWarning 检测维度未预建部分索引时的告警文案，无告警时省略。
	DimWarning string `json:"dim_warning,omitempty"`
	// Message 探活失败时的错误详情，成功时为空。
	Message string `json:"message,omitempty"`
}

// TestResult 模型探活返回结构；顶层字段保留兼容，Results 记录每个被测协议明细。
type TestResult struct {
	// OK 表示全部被测协议是否均探活成功。
	OK bool `json:"ok"`
	// LatencyMs 全部被测协议中的最大耗时（单位：毫秒）。
	LatencyMs int64 `json:"latency_ms"`
	// DetectedDim 本次探活检测到的 Embedding 向量维度。
	DetectedDim int `json:"detected_dim,omitempty"`
	// DimWarning Embedding 维度索引告警信息。
	DimWarning string `json:"dim_warning,omitempty"`
	// Message 探活失败协议的聚合错误消息（多协议用 "; " 拼接）。
	Message string `json:"message,omitempty"`
	// Results 按协议类型索引的各协议探活明细映射。
	Results map[string]ProtocolTestResult `json:"results,omitempty"`
}

// ResolvedModel 仅在服务端内部使用，含解密后 API Key。
type ResolvedModel struct {
	// ID 模型配置主键 UUID。
	ID uuid.UUID
	// EmbeddingDim 模型向量维度，未配置时为 0。
	EmbeddingDim int
	// Endpoint 可直接交给 llm.Client 调用的模型端点配置（含明文 APIKey）。
	Endpoint llm.Endpoint
}

// Service 管理 ai_models 表与连通性探活。
type Service struct {
	// rt 平台运行时，提供数据库连接池。
	rt *runtime.Runtime
	// cfg 系统配置，提供 AES-GCM 加解密主密钥。
	cfg config.Config
	// client 底层 LLM/Embedding/Rerank 探活 HTTP 客户端。
	client *llm.Client
}

// NewService 创建模型配置服务。
func NewService(rt *runtime.Runtime, cfg config.Config) *Service {
	// 组装运行时、配置及默认 20 秒超时的探活客户端。
	return &Service{
		rt:     rt,
		cfg:    cfg,
		client: llm.NewClient(20 * time.Second),
	}
}

// DimWarning 对非 768/1024/1536 维度的 Embedding 模型给出告警（对应 D-09）。
func DimWarning(modelType string, dim *int) string {
	// 仅对配置了正整数维度的 embedding 模型检查预建索引覆盖情况。
	if modelType != "embedding" || dim == nil || *dim <= 0 {
		return ""
	}
	// 命中预建 HNSW 部分索引维度时无需告警。
	if indexedEmbedDims[*dim] {
		return ""
	}
	// 返回包含实际维度与预建维度清单的告警说明。
	return fmt.Sprintf("当前维度 %d 未预建 halfvec HNSW 部分索引（预建维度：768/1024/1536），检索性能可能受影响。", *dim)
}

// DimWarningForTypes 在模型包含 embedding 能力时检查维度索引告警。
func DimWarningForTypes(modelTypes []string, dim *int) string {
	// 不包含 embedding 能力时直接返回空串。
	if !containsType(modelTypes, "embedding") {
		return ""
	}
	// 复用单类型维度告警检查逻辑。
	return DimWarning("embedding", dim)
}

// isValidModelType 判断给定字符串是否为合法模型能力类型。
func isValidModelType(v string) bool {
	// 仅允许 chat、embedding、rerank、vlm 四种能力类型。
	return v == "chat" || v == "embedding" || v == "rerank" || v == "vlm"
}

// containsType 判断切片中是否包含目标模型能力类型。
func containsType(types []string, target string) bool {
	// 线性扫描匹配目标类型。
	for _, t := range types {
		if t == target {
			return true
		}
	}
	// 未找到匹配项返回 false。
	return false
}

// NormalizeModelTypes 校验、去重并按固定顺序返回非空模型类型列表。
func NormalizeModelTypes(types []string) ([]string, error) {
	// 使用集合记录已出现的合法类型实现去重。
	seen := make(map[string]bool, len(types))
	// 遍历输入类型列表执行去空白与合法性校验。
	for _, raw := range types {
		t := strings.TrimSpace(raw)
		// 遇到非法能力类型立即返回 ErrInvalid。
		if !isValidModelType(t) {
			return nil, ErrInvalid
		}
		seen[t] = true
	}
	// 按 validModelTypes 定义的规范顺序输出去重后的切片。
	out := make([]string, 0, len(seen))
	for _, canonical := range validModelTypes {
		if seen[canonical] {
			out = append(out, canonical)
		}
	}
	// 至少需要启用一种模型能力类型。
	if len(out) == 0 {
		return nil, ErrInvalid
	}
	// 返回规范化后的类型切片。
	return out, nil
}

// NormalizeDefaultFor 校验默认类型列表必须是已启用 modelTypes 的子集并去重排序。
func NormalizeDefaultFor(modelTypes []string, defaultFor []string) ([]string, error) {
	// 构建当前模型已启用能力类型的允许集合。
	allowed := make(map[string]bool, len(modelTypes))
	for _, t := range modelTypes {
		allowed[t] = true
	}
	// 校验每个默认类型既合法又属于已启用集合并记录去重。
	seen := make(map[string]bool, len(defaultFor))
	for _, raw := range defaultFor {
		t := strings.TrimSpace(raw)
		// 拒绝未知类型或未在 modelTypes 中启用的默认类型。
		if !isValidModelType(t) || !allowed[t] {
			return nil, ErrInvalid
		}
		seen[t] = true
	}
	// 按 validModelTypes 规范顺序组装输出切片（允许为空）。
	out := make([]string, 0, len(seen))
	for _, canonical := range validModelTypes {
		if seen[canonical] {
			out = append(out, canonical)
		}
	}
	// 返回规范化后的默认类型切片。
	return out, nil
}

// resolveCreateTypes 从创建请求中解析最终的能力类型列表与默认类型列表，兼容新旧字段。
func resolveCreateTypes(input CreateInput) ([]string, []string, error) {
	// 声明解析后的能力类型切片、错误与是否走旧版单类型分支标记。
	var (
		modelTypes []string
		err        error
		legacyOnly bool
	)
	// 优先读取多值 ModelTypes，其次回退单值 ModelType。
	switch {
	// 新版多值能力列表非空时直接规范化。
	case len(input.ModelTypes) > 0:
		modelTypes, err = NormalizeModelTypes(input.ModelTypes)
	// 旧版单值 ModelType 非空时包装为单元素切片规范化。
	case strings.TrimSpace(input.ModelType) != "":
		legacyOnly = true
		modelTypes, err = NormalizeModelTypes([]string{input.ModelType})
	// 两者均未提供时参数非法。
	default:
		return nil, nil, ErrInvalid
	}
	// 能力类型校验失败直接返回错误。
	if err != nil {
		return nil, nil, err
	}

	// 声明最终生效的默认类型列表。
	var defaultFor []string
	// 优先读取显式 DefaultFor，否则根据旧版 IsDefault 推导。
	switch {
	// 显式传入 DefaultFor 时校验其为 modelTypes 子集。
	case input.DefaultFor != nil:
		defaultFor, err = NormalizeDefaultFor(modelTypes, input.DefaultFor)
		if err != nil {
			return nil, nil, err
		}
	// 未传 DefaultFor 但 IsDefault 为 true 时按兼容策略展开默认列表。
	case input.IsDefault:
		// 仅使用旧版单类型字段时只将首项设为默认。
		if legacyOnly {
			defaultFor = []string{modelTypes[0]}
		} else {
			// 多能力创建时拷贝全部已启用能力设为默认。
			defaultFor = append([]string(nil), modelTypes...)
		}
	// 其余情况默认不设为任何能力的默认模型。
	default:
		defaultFor = []string{}
	}
	// 返回解析完成的能力类型与默认类型列表。
	return modelTypes, defaultFor, nil
}

// resolveUpdateTypes 结合数据库原有配置与更新载荷计算最终能力类型与默认类型列表。
func resolveUpdateTypes(rawTypes, rawDefaults []string, input UpdateInput) ([]string, []string, error) {
	// 声明目标能力类型切片与错误变量。
	var (
		modelTypes []string
		err        error
	)
	// 优先使用 ModelTypes，其次回退单值 ModelType，均未传入时保留原值。
	switch {
	case input.ModelTypes != nil:
		modelTypes, err = NormalizeModelTypes(*input.ModelTypes)
	case input.ModelType != nil:
		modelTypes, err = NormalizeModelTypes([]string{*input.ModelType})
	default:
		modelTypes, err = NormalizeModelTypes(rawTypes)
	}
	// 能力类型不合法时返回错误。
	if err != nil {
		return nil, nil, err
	}

	// 计算基础默认类型集合。
	var defaultFor []string
	if input.DefaultFor != nil {
		// 显式传入 DefaultFor 时严格校验子集关系并规范化。
		defaultFor, err = NormalizeDefaultFor(modelTypes, *input.DefaultFor)
		if err != nil {
			return nil, nil, err
		}
	} else {
		// 保留仍属于最新 modelTypes 的默认标记，自动移除被取消类型的默认身份。
		kept := make([]string, 0, len(rawDefaults))
		for _, t := range rawDefaults {
			if containsType(modelTypes, t) {
				kept = append(kept, t)
			}
		}
		// 对保留项执行子集校验与规范排序。
		defaultFor, err = NormalizeDefaultFor(modelTypes, kept)
		if err != nil {
			return nil, nil, err
		}
	}

	// 若指定 DefaultType，则仅原子切换该单个能力类型的默认状态。
	if input.DefaultType != nil {
		// 去除空白并校验目标类型合法且已启用。
		dt := strings.TrimSpace(*input.DefaultType)
		if !isValidModelType(dt) || !containsType(modelTypes, dt) {
			return nil, nil, ErrInvalid
		}
		// 未显式传递 IsDefault 时默认视为设为默认（true）。
		want := true
		if input.IsDefault != nil {
			want = *input.IsDefault
		}
		if want {
			// 开启默认且尚未包含该类型时追加。
			if !containsType(defaultFor, dt) {
				defaultFor = append(defaultFor, dt)
			}
		} else {
			// 关闭默认时过滤掉该目标类型，保留其他类型默认状态。
			filtered := make([]string, 0, len(defaultFor))
			for _, t := range defaultFor {
				if t != dt {
					filtered = append(filtered, t)
				}
			}
			defaultFor = filtered
		}
		// 按规范顺序返回结果。
		return modelTypes, orderTypes(defaultFor), nil
	}

	// 兼容旧版仅传 IsDefault 且未传 DefaultFor 的更新方式。
	if input.DefaultFor == nil && input.IsDefault != nil {
		// 同时传入单值 ModelType 时仅切换该类型对应的默认标记。
		if input.ModelType != nil {
			target := modelTypes[0]
			if *input.IsDefault {
				if !containsType(defaultFor, target) {
					defaultFor = append(defaultFor, target)
				}
			} else {
				filtered := make([]string, 0, len(defaultFor))
				for _, t := range defaultFor {
					if t != target {
						filtered = append(filtered, t)
					}
				}
				defaultFor = filtered
			}
			// 按规范顺序返回更新后的能力与默认列表。
			return modelTypes, orderTypes(defaultFor), nil
		}
		// 未指定单类型时对模型全部能力整体开启或清空默认状态。
		if *input.IsDefault {
			defaultFor = append([]string(nil), modelTypes...)
		} else {
			defaultFor = []string{}
		}
	}
	// 返回规范排序后的能力类型与默认类型切片。
	return modelTypes, orderTypes(defaultFor), nil
}

// orderTypes 对已校验的模型类型切片去重并按 validModelTypes 固定顺序排列。
func orderTypes(types []string) []string {
	// 构建去重集合。
	seen := make(map[string]bool, len(types))
	for _, t := range types {
		seen[t] = true
	}
	// 按规范顺序收集存在项。
	out := make([]string, 0, len(seen))
	for _, canonical := range validModelTypes {
		if seen[canonical] {
			out = append(out, canonical)
		}
	}
	// 返回有序且无重复的类型切片。
	return out
}

// validateBaseURL 校验模型服务基础地址是否为合法的 http/https URL 且包含主机名。
func validateBaseURL(raw string) error {
	// 去除空白后解析 URL 结构。
	parsed, err := url.Parse(strings.TrimSpace(raw))
	// 解析失败、协议非 http/https 或主机名为空均视为无效地址。
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ErrInvalid
	}
	// 校验通过返回 nil。
	return nil
}

// List 返回脱敏后的模型列表；指定 modelType 时按包含该能力筛选。
func (s *Service) List(ctx context.Context, modelType string) ([]PublicModel, error) {
	// 构建基础查询 SQL，仅返回是否存在非空密文 Key 而绝不返回密文字节。
	query := `
		SELECT id, name, model_types, default_for, provider, base_url, model_identifier,
		       (api_key_encrypted IS NOT NULL AND octet_length(api_key_encrypted) > 0),
		       embedding_dim, is_local, extra_config, created_at
		FROM ai_models`
	// 声明动态查询参数切片。
	var args []any
	if modelType != "" {
		// 校验传入的能力筛选参数是否合法。
		if !isValidModelType(modelType) {
			return nil, ErrInvalid
		}
		// 按包含指定能力筛选，并将该能力的默认模型排在最前。
		query += ` WHERE $1 = ANY(model_types) ORDER BY ($1 = ANY(default_for)) DESC, created_at DESC`
		args = append(args, modelType)
	} else {
		// 全量查询时按默认能力数量降序、能力数组与创建时间倒序排列。
		query += ` ORDER BY cardinality(default_for) DESC, model_types, created_at DESC`
	}

	// 执行数据库查询获取模型行集。
	rows, err := s.rt.Pool().Query(ctx, query, args...)
	// 查询异常时直接向上返回。
	if err != nil {
		return nil, err
	}
	// 退出函数前关闭结果集释放连接。
	defer rows.Close()

	// 初始化空切片确保无记录时 JSON 输出为 []。
	out := []PublicModel{}
	// 逐行扫描并转换为脱敏模型结构。
	for rows.Next() {
		item, err := scanPublicModel(rows)
		// 扫描失败立即中止并返回错误。
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	// 返回结果列表与迭代错误。
	return out, rows.Err()
}

// Create 新增模型配置；设为某类型默认时同事务仅移除其他模型在该类型上的默认标记。
func (s *Service) Create(ctx context.Context, input CreateInput) (PublicModel, error) {
	// 去除各文本字段首尾空白并对 BaseURL 做规范化处理。
	name := strings.TrimSpace(input.Name)
	provider := strings.TrimSpace(input.Provider)
	baseURL := llm.NormalizeBaseURL(input.BaseURL)
	identifier := strings.TrimSpace(input.ModelIdentifier)
	// 解析并校验能力类型与默认类型列表。
	modelTypes, defaultFor, err := resolveCreateTypes(input)
	// 必填字段为空或地址非法时统一返回 ErrInvalid。
	if err != nil || name == "" || provider == "" || identifier == "" || validateBaseURL(baseURL) != nil {
		return PublicModel{}, ErrInvalid
	}
	// 若传入向量维度则校验必须为正整数。
	if input.EmbeddingDim != nil && *input.EmbeddingDim <= 0 {
		return PublicModel{}, ErrInvalid
	}
	// 未提供扩展配置时默认填入空 JSON 对象。
	extra := input.ExtraConfig
	if len(extra) == 0 {
		extra = json.RawMessage(`{}`)
	}
	// 预先校验扩展配置中的 reasoning_effort 与 max_tokens 格式合法性。
	if _, _, err := parseEndpointExtra(extra); err != nil {
		return PublicModel{}, ErrInvalid
	}
	// 声明待入库的加密 API Key 字节切片。
	var encrypted []byte
	// 仅在提供非空白 API Key 时使用 AES-GCM 加密存储。
	if strings.TrimSpace(input.APIKey) != "" {
		encrypted, err = crypto.EncryptAESGCM(s.cfg.EncryptionKey, []byte(strings.TrimSpace(input.APIKey)))
		if err != nil {
			return PublicModel{}, err
		}
	}

	// 开启事务确保默认标记切换与插入操作原子生效。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return PublicModel{}, err
	}
	// 提交前任一路径退出均回滚事务。
	defer tx.Rollback(ctx)

	// 对新模型设为默认的每个能力类型，移除其他模型中对应的默认标记。
	for _, mt := range defaultFor {
		if _, err := tx.Exec(ctx, `UPDATE ai_models SET default_for = array_remove(default_for, $1) WHERE $1 = ANY(default_for)`, mt); err != nil {
			return PublicModel{}, err
		}
	}

	// 插入新模型配置并返回脱敏后的完整记录。
	row := tx.QueryRow(ctx, `
		INSERT INTO ai_models (
			name, model_types, default_for, provider, base_url, model_identifier,
			api_key_encrypted, embedding_dim, is_local, extra_config
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id, name, model_types, default_for, provider, base_url, model_identifier,
		          (api_key_encrypted IS NOT NULL AND octet_length(api_key_encrypted) > 0),
		          embedding_dim, is_local, extra_config, created_at
	`, name, modelTypes, defaultFor, provider, baseURL, identifier, encrypted, input.EmbeddingDim, input.IsLocal, extra)

	// 扫描返回行构造 PublicModel。
	item, err := scanPublicModel(row)
	if err != nil {
		return PublicModel{}, err
	}
	// 提交数据库事务。
	if err := tx.Commit(ctx); err != nil {
		return PublicModel{}, err
	}
	// 返回创建成功的脱敏模型对象。
	return item, nil
}

// Update 更新模型配置；在事务内锁定目标行，避免并发切换不同默认类型时互相覆盖。
func (s *Service) Update(ctx context.Context, id uuid.UUID, input UpdateInput) (PublicModel, error) {
	// 开启数据库事务。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return PublicModel{}, err
	}
	// 提交失败或提前返回时自动回滚。
	defer tx.Rollback(ctx)

	// 以 FOR UPDATE 行锁读取目标模型当前完整记录。
	raw, err := getRawForUpdate(ctx, tx, id)
	if err != nil {
		return PublicModel{}, err
	}
	// 按需覆盖展示名称。
	name := raw.name
	if input.Name != nil {
		name = strings.TrimSpace(*input.Name)
	}
	// 合并并校验更新后的能力类型与默认类型列表。
	modelTypes, defaultFor, err := resolveUpdateTypes(raw.modelTypes, raw.defaultFor, input)
	if err != nil {
		return PublicModel{}, ErrInvalid
	}
	// 按需覆盖提供商标识。
	provider := raw.provider
	if input.Provider != nil {
		provider = strings.TrimSpace(*input.Provider)
	}
	// 按需覆盖并规范化服务基础地址。
	baseURL := raw.baseURL
	if input.BaseURL != nil {
		baseURL = llm.NormalizeBaseURL(*input.BaseURL)
	}
	// 按需覆盖模型标识符。
	identifier := raw.modelIdentifier
	if input.ModelIdentifier != nil {
		identifier = strings.TrimSpace(*input.ModelIdentifier)
	}
	// 校验合并后的关键字段非空且地址合法。
	if name == "" || provider == "" || identifier == "" || validateBaseURL(baseURL) != nil {
		return PublicModel{}, ErrInvalid
	}
	// 默认保留原有 API Key 密文。
	encrypted := raw.apiKeyEncrypted
	// 显式传入 APIKey 时：空串清空密钥，非空串重新加密覆盖。
	if input.APIKey != nil {
		trimmed := strings.TrimSpace(*input.APIKey)
		if trimmed == "" {
			encrypted = nil
		} else {
			encrypted, err = crypto.EncryptAESGCM(s.cfg.EncryptionKey, []byte(trimmed))
			if err != nil {
				return PublicModel{}, err
			}
		}
	}
	// 默认保留原有向量维度；传入新值时校验必须大于 0。
	dim := raw.embeddingDim
	if input.EmbeddingDim != nil {
		if *input.EmbeddingDim <= 0 {
			return PublicModel{}, ErrInvalid
		}
		v := *input.EmbeddingDim
		dim = &v
	}
	// 按需覆盖本地私有部署标记。
	isLocal := raw.isLocal
	if input.IsLocal != nil {
		isLocal = *input.IsLocal
	}
	// 按需校验并覆盖端点扩展配置 JSON。
	extra := raw.extraConfig
	if len(input.ExtraConfig) > 0 {
		if _, _, err := parseEndpointExtra(input.ExtraConfig); err != nil {
			return PublicModel{}, ErrInvalid
		}
		extra = input.ExtraConfig
	}

	// 同事务内从其他模型移除当前模型新设为默认的各能力标记（排除自身 ID）。
	for _, mt := range defaultFor {
		if _, err := tx.Exec(ctx, `UPDATE ai_models SET default_for = array_remove(default_for, $1) WHERE $1 = ANY(default_for) AND id <> $2`, mt, id); err != nil {
			return PublicModel{}, err
		}
	}

	// 执行更新并返回脱敏后的最新模型记录。
	row := tx.QueryRow(ctx, `
		UPDATE ai_models
		SET name = $2, model_types = $3, default_for = $4, provider = $5, base_url = $6,
		    model_identifier = $7, api_key_encrypted = $8, embedding_dim = $9,
		    is_local = $10, extra_config = $11
		WHERE id = $1
		RETURNING id, name, model_types, default_for, provider, base_url, model_identifier,
		          (api_key_encrypted IS NOT NULL AND octet_length(api_key_encrypted) > 0),
		          embedding_dim, is_local, extra_config, created_at
	`, id, name, modelTypes, defaultFor, provider, baseURL, identifier, encrypted, dim, isLocal, extra)

	// 扫描返回行构造 PublicModel。
	item, err := scanPublicModel(row)
	if err != nil {
		return PublicModel{}, err
	}
	// 提交事务使更新与默认切换同时生效。
	if err := tx.Commit(ctx); err != nil {
		return PublicModel{}, err
	}
	// 返回更新后的脱敏模型配置。
	return item, nil
}

// Delete 删除模型配置。
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	// 按主键执行 DELETE 语句。
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM ai_models WHERE id = $1`, id)
	// 数据库异常直接向上返回。
	if err != nil {
		return err
	}
	// 未删除任何行说明目标模型不存在。
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// 删除成功返回 nil。
	return nil
}

// Test 实际发起轻量探活；targetType 非空时仅测指定协议，为空时探测全部已启用协议。
func (s *Service) Test(ctx context.Context, id uuid.UUID, targetType string) (TestResult, error) {
	// 读取目标模型含密文 Key 的完整记录。
	raw, err := s.getRaw(ctx, id)
	if err != nil {
		return TestResult{}, err
	}
	// 规范化模型已启用的能力类型列表。
	types, err := NormalizeModelTypes(raw.modelTypes)
	if err != nil {
		return TestResult{}, ErrInvalid
	}
	// 默认探测该模型启用的全部协议类型。
	probeTypes := types
	trimmed := strings.TrimSpace(targetType)
	// 若指定了单协议目标，则校验其合法且属于该模型已启用能力。
	if trimmed != "" {
		if !isValidModelType(trimmed) || !containsType(types, trimmed) {
			return TestResult{}, ErrInvalid
		}
		probeTypes = []string{trimmed}
	}

	// 若数据库存有密文 Key 则先解密为明文供探活请求使用。
	apiKey := ""
	if len(raw.apiKeyEncrypted) > 0 {
		plain, err := crypto.DecryptAESGCM(s.cfg.EncryptionKey, raw.apiKeyEncrypted)
		if err != nil {
			return TestResult{}, fmt.Errorf("decrypt api key: %w", err)
		}
		apiKey = string(plain)
	}
	// 读取当前已落库的向量维度，供 Embedding 探活判断是否自动回填。
	existingDim := 0
	if raw.embeddingDim != nil {
		existingDim = *raw.embeddingDim
	}

	// 初始化各协议探活明细映射与顶层汇总字段。
	results := make(map[string]ProtocolTestResult, len(probeTypes))
	allOK := true
	var maxLatency int64
	var detectedDim int
	var dimWarning string
	var errMsgs []string

	// 依次针对待测协议构造端点并发起探活（此处不加载 extra_config）。
	for _, pt := range probeTypes {
		ep := llm.Endpoint{
			Provider:        raw.provider,
			BaseURL:         raw.baseURL,
			ModelIdentifier: raw.modelIdentifier,
			APIKey:          apiKey,
			ModelType:       pt,
			IsLocal:         raw.isLocal,
		}
		// 执行单协议探活并记录结果。
		pr := s.probeProtocol(ctx, id, existingDim, ep)
		results[pt] = pr
		// 顶层延迟取所有被测协议的最大耗时。
		if pr.LatencyMs > maxLatency {
			maxLatency = pr.LatencyMs
		}
		// 若检测到向量维度则透出至顶层兼容字段。
		if pr.DetectedDim > 0 {
			detectedDim = pr.DetectedDim
			dimWarning = pr.DimWarning
		}
		// 任一协议失败即将总结果标记为 false 并收集错误消息。
		if !pr.OK {
			allOK = false
			if pr.Message != "" {
				// 单协议直接保留原错误文案，多协议追加协议前缀便于排查。
				if len(probeTypes) == 1 {
					errMsgs = append(errMsgs, pr.Message)
				} else {
					errMsgs = append(errMsgs, fmt.Sprintf("%s: %s", pt, pr.Message))
				}
			}
		}
	}

	// 汇总并返回兼容顶层字段及按协议拆分的探活结果。
	return TestResult{
		OK:          allOK,
		LatencyMs:   maxLatency,
		DetectedDim: detectedDim,
		DimWarning:  dimWarning,
		Message:     strings.Join(errMsgs, "; "),
		Results:     results,
	}, nil
}

// probeProtocol 根据端点协议类型分发对应的轻量探活请求。
func (s *Service) probeProtocol(ctx context.Context, id uuid.UUID, existingDim int, ep llm.Endpoint) ProtocolTestResult {
	// 按模型能力协议选择探活实现。
	switch ep.ModelType {
	// Embedding 协议探测向量生成耗时与实际输出维度。
	case "embedding":
		latency, dim, err := s.client.TestEmbedding(ctx, ep)
		if err != nil {
			return ProtocolTestResult{OK: false, Message: err.Error()}
		}
		// 若数据库尚未记录维度则自动回填探测值。
		if existingDim == 0 && dim > 0 {
			_, _ = s.rt.Pool().Exec(ctx, `UPDATE ai_models SET embedding_dim = $2 WHERE id = $1`, id, dim)
		}
		// 返回 Embedding 成功结果与维度索引告警信息。
		return ProtocolTestResult{
			OK:          true,
			LatencyMs:   latency,
			DetectedDim: dim,
			DimWarning:  DimWarning("embedding", &dim),
		}
	// Rerank 协议探测重排接口连通性与耗时。
	case "rerank":
		latency, err := s.client.TestRerank(ctx, ep)
		if err != nil {
			return ProtocolTestResult{OK: false, Message: err.Error()}
		}
		return ProtocolTestResult{OK: true, LatencyMs: latency}
	// chat 与 vlm 协议统一走 TestChat 探活。
	default:
		latency, err := s.client.TestChat(ctx, ep)
		if err != nil {
			return ProtocolTestResult{OK: false, Message: err.Error()}
		}
		return ProtocolTestResult{OK: true, LatencyMs: latency}
	}
}

// DefaultEmbedding 返回当前默认 Embedding 模型及其解密凭据，供后台 Worker 与检索使用。
func (s *Service) DefaultEmbedding(ctx context.Context) (ResolvedModel, bool, error) {
	// 委托通用按类型查询方法解析 embedding 模型。
	return s.defaultByType(ctx, "embedding")
}

// DefaultChat 返回当前默认 Chat 模型及其解密凭据。
func (s *Service) DefaultChat(ctx context.Context) (ResolvedModel, bool, error) {
	// 委托通用按类型查询方法解析 chat 模型。
	return s.defaultByType(ctx, "chat")
}

// DefaultRerank 返回当前默认 Rerank 模型及其解密凭据。
func (s *Service) DefaultRerank(ctx context.Context) (ResolvedModel, bool, error) {
	// 委托通用按类型查询方法解析 rerank 模型。
	return s.defaultByType(ctx, "rerank")
}

// DefaultVLM 返回当前默认视觉多模态模型及其解密凭据。
func (s *Service) DefaultVLM(ctx context.Context) (ResolvedModel, bool, error) {
	// 委托通用按类型查询方法解析 vlm 模型。
	return s.defaultByType(ctx, "vlm")
}

// defaultByType 查询指定能力的默认模型 ID 并解析完整凭据；无显式默认时回退至最新创建的同能力模型。
func (s *Service) defaultByType(ctx context.Context, modelType string) (ResolvedModel, bool, error) {
	// 声明命中的模型主键变量。
	var id uuid.UUID
	// 筛选包含目标能力的模型，优先取 default_for 命中的记录，其次按创建时间倒序兜底。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id FROM ai_models
		WHERE $1 = ANY(model_types)
		ORDER BY ($1 = ANY(default_for)) DESC, created_at DESC
		LIMIT 1
	`, modelType).Scan(&id)
	// 无匹配记录时返回 (零值, false, nil)。
	if errors.Is(err, pgx.ErrNoRows) {
		return ResolvedModel{}, false, nil
	}
	// 数据库查询失败时向上返回错误。
	if err != nil {
		return ResolvedModel{}, false, err
	}
	// 解密 API Key 并解析扩展配置组装内部调用端点。
	resolved, err := s.resolveByID(ctx, id, modelType)
	if err != nil {
		return ResolvedModel{}, false, err
	}
	// 返回解析完成的模型对象及命中标记 true。
	return resolved, true, nil
}

// rawModel 对应 ai_models 表内部完整记录（含加密后的 API Key 密文）。
type rawModel struct {
	// id 模型主键 UUID。
	id uuid.UUID
	// name 模型配置展示名称。
	name string
	// modelTypes 模型已启用的能力类型数组。
	modelTypes []string
	// defaultFor 该模型设为默认的能力类型数组。
	defaultFor []string
	// provider 模型服务提供商标识。
	provider string
	// baseURL 规范化后的模型服务基础 URL。
	baseURL string
	// modelIdentifier 调用端点使用的模型标识。
	modelIdentifier string
	// apiKeyEncrypted AES-GCM 加密后的 API Key 密文字节。
	apiKeyEncrypted []byte
	// embeddingDim 可选向量维度指针。
	embeddingDim *int
	// isLocal 是否为本地或内网私有部署模型。
	isLocal bool
	// extraConfig 扩展配置原始 JSON。
	extraConfig json.RawMessage
}

// getRaw 按主键读取 ai_models 完整内部记录（不加行锁）。
func (s *Service) getRaw(ctx context.Context, id uuid.UUID) (rawModel, error) {
	// 声明内部记录接收变量。
	var r rawModel
	// 查询目标模型全部内部字段并逐列扫描。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, name, model_types, default_for, provider, base_url, model_identifier,
		       api_key_encrypted, embedding_dim, is_local, extra_config
		FROM ai_models WHERE id = $1
	`, id).Scan(
		&r.id, &r.name, &r.modelTypes, &r.defaultFor, &r.provider, &r.baseURL, &r.modelIdentifier,
		&r.apiKeyEncrypted, &r.embeddingDim, &r.isLocal, &r.extraConfig,
	)
	// 未查到记录时转换为领域错误 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return rawModel{}, ErrNotFound
	}
	// 返回记录与可能的扫描/数据库错误。
	return r, err
}

// getRawForUpdate 在事务内以 FOR UPDATE 行锁读取 ai_models 完整内部记录。
func getRawForUpdate(ctx context.Context, tx pgx.Tx, id uuid.UUID) (rawModel, error) {
	// 声明内部记录接收变量。
	var r rawModel
	// 加行级排他锁查询记录，防止并发更新互相覆盖默认标记。
	err := tx.QueryRow(ctx, `
		SELECT id, name, model_types, default_for, provider, base_url, model_identifier,
		       api_key_encrypted, embedding_dim, is_local, extra_config
		FROM ai_models WHERE id = $1
		FOR UPDATE
	`, id).Scan(
		&r.id, &r.name, &r.modelTypes, &r.defaultFor, &r.provider, &r.baseURL, &r.modelIdentifier,
		&r.apiKeyEncrypted, &r.embeddingDim, &r.isLocal, &r.extraConfig,
	)
	// 未找到记录时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return rawModel{}, ErrNotFound
	}
	// 返回记录与可能的数据库错误。
	return r, err
}

// resolveByID 按主键加载模型并解密 API Key、解析 extra_config 生成内部调用端点。
func (s *Service) resolveByID(ctx context.Context, id uuid.UUID, modelType string) (ResolvedModel, error) {
	// 加载内部完整记录。
	raw, err := s.getRaw(ctx, id)
	if err != nil {
		return ResolvedModel{}, err
	}
	// 仅在密文非空时执行 AES-GCM 解密。
	apiKey := ""
	if len(raw.apiKeyEncrypted) > 0 {
		plain, err := crypto.DecryptAESGCM(s.cfg.EncryptionKey, raw.apiKeyEncrypted)
		if err != nil {
			return ResolvedModel{}, fmt.Errorf("decrypt api key: %w", err)
		}
		apiKey = string(plain)
	}
	// 将可空向量维度转换为整型值（缺失时为 0）。
	dim := 0
	if raw.embeddingDim != nil {
		dim = *raw.embeddingDim
	}
	// 未指定目标端点类型时回退使用模型首项能力类型。
	epType := modelType
	if epType == "" && len(raw.modelTypes) > 0 {
		epType = raw.modelTypes[0]
	}
	// 解析可选的 reasoning_effort 与 max_tokens 扩展参数。
	reasoningEffort, maxTokens, err := parseEndpointExtra(raw.extraConfig)
	if err != nil {
		return ResolvedModel{}, fmt.Errorf("parse extra_config: %w", err)
	}
	// 返回可供服务端调用的完整 ResolvedModel。
	return ResolvedModel{
		ID:           raw.id,
		EmbeddingDim: dim,
		Endpoint: llm.Endpoint{
			Provider:        raw.provider,
			BaseURL:         raw.baseURL,
			ModelIdentifier: raw.modelIdentifier,
			APIKey:          apiKey,
			ModelType:       epType,
			IsLocal:         raw.isLocal,
			ReasoningEffort: reasoningEffort,
			MaxTokens:       maxTokens,
		},
	}, nil
}

// parseEndpointExtra 解析并校验 extra_config 中的 reasoning_effort 与 max_tokens 字段。
func parseEndpointExtra(raw json.RawMessage) (string, int, error) {
	// 空内容或全空白时直接返回默认零值。
	if len(strings.TrimSpace(string(raw))) == 0 {
		return "", 0, nil
	}
	// 将 JSON 反序列化为顶层对象映射。
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return "", 0, ErrInvalid
	}
	// 声明待提取的扩展参数返回值。
	var (
		effort    string
		maxTokens int
	)
	// 解析并校验可选 reasoning_effort 字符串（非 null 时长度 <= 32 且不含空白字符）。
	if v, ok := obj["reasoning_effort"]; ok {
		trimmed := strings.TrimSpace(string(v))
		if trimmed != "" && trimmed != "null" {
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				return "", 0, ErrInvalid
			}
			s = strings.TrimSpace(s)
			if len(s) > 32 || strings.ContainsAny(s, " \t\r\n") {
				return "", 0, ErrInvalid
			}
			effort = s
		}
	}
	// 解析并校验可选 max_tokens 正整数（非 null 时必须 > 0）。
	if v, ok := obj["max_tokens"]; ok {
		trimmed := strings.TrimSpace(string(v))
		if trimmed != "" && trimmed != "null" {
			var n int64
			if err := json.Unmarshal(v, &n); err != nil || n <= 0 {
				return "", 0, ErrInvalid
			}
			maxTokens = int(n)
		}
	}
	// 返回解析通过的 reasoning_effort 与 max_tokens。
	return effort, maxTokens, nil
}

// scanner 抽象 pgx.Row 与 pgx.Rows 的公共 Scan 方法以便复用行扫描逻辑。
type scanner interface {
	// Scan 将当前结果行各列读取至目标指针参数。
	Scan(dest ...any) error
}

// scanPublicModel 从数据库行扫描脱敏模型字段并补齐兼容派生字段与维度告警。
func scanPublicModel(row scanner) (PublicModel, error) {
	// 声明目标脱敏模型结构。
	var m PublicModel
	// 按 SELECT / RETURNING 列顺序扫描全部字段。
	err := row.Scan(
		&m.ID, &m.Name, &m.ModelTypes, &m.DefaultFor, &m.Provider, &m.BaseURL, &m.ModelIdentifier,
		&m.HasAPIKey, &m.EmbeddingDim, &m.IsLocal, &m.ExtraConfig, &m.CreatedAt,
	)
	// 扫描失败时返回零值与原始错误。
	if err != nil {
		return PublicModel{}, err
	}
	// 将 nil 数组归一化为空切片，保证 JSON 输出为 []。
	if m.ModelTypes == nil {
		m.ModelTypes = []string{}
	}
	if m.DefaultFor == nil {
		m.DefaultFor = []string{}
	}
	// 填充兼容旧调用方的单值派生主类型字段。
	if len(m.ModelTypes) > 0 {
		m.ModelType = m.ModelTypes[0]
	}
	// 只要任一能力设为默认即标记派生字段 IsDefault 为 true。
	m.IsDefault = len(m.DefaultFor) > 0
	// 空扩展配置归一化为空 JSON 对象 `{}`。
	if len(m.ExtraConfig) == 0 {
		m.ExtraConfig = json.RawMessage(`{}`)
	}
	// 当包含 embedding 能力时按需计算维度索引告警文案。
	m.DimWarning = DimWarningForTypes(m.ModelTypes, m.EmbeddingDim)
	// 返回补齐完成后的脱敏模型对象。
	return m, nil
}
