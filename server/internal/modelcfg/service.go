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

var (
	ErrNotFound = errors.New("model not found")
	ErrInvalid  = errors.New("invalid model configuration")
)

var validModelTypes = []string{"chat", "embedding", "rerank", "vlm"}

var indexedEmbedDims = map[int]bool{
	768:  true,
	1024: true,
	1536: true,
}

// PublicModel 对外返回脱敏模型配置，永不暴露 api_key_encrypted 或明文 Key。
// ModelType 与 IsDefault 为兼容旧调用方的派生字段，权威数据以 ModelTypes 与 DefaultFor 为准。
type PublicModel struct {
	ID              uuid.UUID       `json:"id"`
	Name            string          `json:"name"`
	ModelTypes      []string        `json:"model_types"`
	DefaultFor      []string        `json:"default_for"`
	ModelType       string          `json:"model_type"`
	Provider        string          `json:"provider"`
	BaseURL         string          `json:"base_url"`
	ModelIdentifier string          `json:"model_identifier"`
	HasAPIKey       bool            `json:"has_api_key"`
	EmbeddingDim    *int            `json:"embedding_dim"`
	DimWarning      string          `json:"dim_warning,omitempty"`
	IsLocal         bool            `json:"is_local"`
	IsDefault       bool            `json:"is_default"`
	ExtraConfig     json.RawMessage `json:"extra_config"`
	CreatedAt       time.Time       `json:"created_at"`
}

// CreateInput 新建模型请求；优先使用 ModelTypes/DefaultFor，兼容旧版单值 ModelType/IsDefault。
type CreateInput struct {
	Name            string          `json:"name"`
	ModelTypes      []string        `json:"model_types"`
	DefaultFor      []string        `json:"default_for"`
	ModelType       string          `json:"model_type"`
	Provider        string          `json:"provider"`
	BaseURL         string          `json:"base_url"`
	ModelIdentifier string          `json:"model_identifier"`
	APIKey          string          `json:"api_key"`
	EmbeddingDim    *int            `json:"embedding_dim"`
	IsLocal         bool            `json:"is_local"`
	IsDefault       bool            `json:"is_default"`
	ExtraConfig     json.RawMessage `json:"extra_config"`
}

// UpdateInput 更新模型请求；APIKey 为 nil 时保留原密文，为空串时清空。
// 传入 DefaultType 可原子切换单个类型的默认状态，避免覆盖其他类型的默认设置。
type UpdateInput struct {
	Name            *string         `json:"name"`
	ModelTypes      *[]string       `json:"model_types"`
	DefaultFor      *[]string       `json:"default_for"`
	ModelType       *string         `json:"model_type"`
	DefaultType     *string         `json:"default_type"`
	Provider        *string         `json:"provider"`
	BaseURL         *string         `json:"base_url"`
	ModelIdentifier *string         `json:"model_identifier"`
	APIKey          *string         `json:"api_key"`
	EmbeddingDim    *int            `json:"embedding_dim"`
	IsLocal         *bool           `json:"is_local"`
	IsDefault       *bool           `json:"is_default"`
	ExtraConfig     json.RawMessage `json:"extra_config"`
}

// ProtocolTestResult 描述单一协议类型的探活结果。
type ProtocolTestResult struct {
	OK          bool   `json:"ok"`
	LatencyMs   int64  `json:"latency_ms"`
	DetectedDim int    `json:"detected_dim,omitempty"`
	DimWarning  string `json:"dim_warning,omitempty"`
	Message     string `json:"message,omitempty"`
}

// TestResult 模型探活返回结构；顶层字段保留兼容，Results 记录每个被测协议明细。
type TestResult struct {
	OK          bool                          `json:"ok"`
	LatencyMs   int64                         `json:"latency_ms"`
	DetectedDim int                           `json:"detected_dim,omitempty"`
	DimWarning  string                        `json:"dim_warning,omitempty"`
	Message     string                        `json:"message,omitempty"`
	Results     map[string]ProtocolTestResult `json:"results,omitempty"`
}

// ResolvedModel 仅在服务端内部使用，含解密后 API Key。
type ResolvedModel struct {
	ID           uuid.UUID
	EmbeddingDim int
	Endpoint     llm.Endpoint
}

// Service 管理 ai_models 表与连通性探活。
type Service struct {
	rt     *runtime.Runtime
	cfg    config.Config
	client *llm.Client
}

// NewService 创建模型配置服务。
func NewService(rt *runtime.Runtime, cfg config.Config) *Service {
	return &Service{
		rt:     rt,
		cfg:    cfg,
		client: llm.NewClient(20 * time.Second),
	}
}

// DimWarning 对非 768/1024/1536 维度的 Embedding 模型给出告警（对应 D-09）。
func DimWarning(modelType string, dim *int) string {
	if modelType != "embedding" || dim == nil || *dim <= 0 {
		return ""
	}
	if indexedEmbedDims[*dim] {
		return ""
	}
	return fmt.Sprintf("当前维度 %d 未预建 halfvec HNSW 部分索引（预建维度：768/1024/1536），检索性能可能受影响。", *dim)
}

// DimWarningForTypes 在模型包含 embedding 能力时检查维度索引告警。
func DimWarningForTypes(modelTypes []string, dim *int) string {
	if !containsType(modelTypes, "embedding") {
		return ""
	}
	return DimWarning("embedding", dim)
}

func isValidModelType(v string) bool {
	return v == "chat" || v == "embedding" || v == "rerank" || v == "vlm"
}

func containsType(types []string, target string) bool {
	for _, t := range types {
		if t == target {
			return true
		}
	}
	return false
}

// NormalizeModelTypes 校验、去重并按固定顺序返回非空模型类型列表。
func NormalizeModelTypes(types []string) ([]string, error) {
	seen := make(map[string]bool, len(types))
	for _, raw := range types {
		t := strings.TrimSpace(raw)
		if !isValidModelType(t) {
			return nil, ErrInvalid
		}
		seen[t] = true
	}
	out := make([]string, 0, len(seen))
	for _, canonical := range validModelTypes {
		if seen[canonical] {
			out = append(out, canonical)
		}
	}
	if len(out) == 0 {
		return nil, ErrInvalid
	}
	return out, nil
}

// NormalizeDefaultFor 校验默认类型列表必须是已启用 modelTypes 的子集并去重排序。
func NormalizeDefaultFor(modelTypes []string, defaultFor []string) ([]string, error) {
	allowed := make(map[string]bool, len(modelTypes))
	for _, t := range modelTypes {
		allowed[t] = true
	}
	seen := make(map[string]bool, len(defaultFor))
	for _, raw := range defaultFor {
		t := strings.TrimSpace(raw)
		if !isValidModelType(t) || !allowed[t] {
			return nil, ErrInvalid
		}
		seen[t] = true
	}
	out := make([]string, 0, len(seen))
	for _, canonical := range validModelTypes {
		if seen[canonical] {
			out = append(out, canonical)
		}
	}
	return out, nil
}

func resolveCreateTypes(input CreateInput) ([]string, []string, error) {
	var (
		modelTypes []string
		err        error
		legacyOnly bool
	)
	switch {
	case len(input.ModelTypes) > 0:
		modelTypes, err = NormalizeModelTypes(input.ModelTypes)
	case strings.TrimSpace(input.ModelType) != "":
		legacyOnly = true
		modelTypes, err = NormalizeModelTypes([]string{input.ModelType})
	default:
		return nil, nil, ErrInvalid
	}
	if err != nil {
		return nil, nil, err
	}

	var defaultFor []string
	switch {
	case input.DefaultFor != nil:
		defaultFor, err = NormalizeDefaultFor(modelTypes, input.DefaultFor)
		if err != nil {
			return nil, nil, err
		}
	case input.IsDefault:
		if legacyOnly {
			defaultFor = []string{modelTypes[0]}
		} else {
			defaultFor = append([]string(nil), modelTypes...)
		}
	default:
		defaultFor = []string{}
	}
	return modelTypes, defaultFor, nil
}

func resolveUpdateTypes(rawTypes, rawDefaults []string, input UpdateInput) ([]string, []string, error) {
	var (
		modelTypes []string
		err        error
	)
	switch {
	case input.ModelTypes != nil:
		modelTypes, err = NormalizeModelTypes(*input.ModelTypes)
	case input.ModelType != nil:
		modelTypes, err = NormalizeModelTypes([]string{*input.ModelType})
	default:
		modelTypes, err = NormalizeModelTypes(rawTypes)
	}
	if err != nil {
		return nil, nil, err
	}

	var defaultFor []string
	if input.DefaultFor != nil {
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
		defaultFor, err = NormalizeDefaultFor(modelTypes, kept)
		if err != nil {
			return nil, nil, err
		}
	}

	if input.DefaultType != nil {
		dt := strings.TrimSpace(*input.DefaultType)
		if !isValidModelType(dt) || !containsType(modelTypes, dt) {
			return nil, nil, ErrInvalid
		}
		want := true
		if input.IsDefault != nil {
			want = *input.IsDefault
		}
		if want {
			if !containsType(defaultFor, dt) {
				defaultFor = append(defaultFor, dt)
			}
		} else {
			filtered := make([]string, 0, len(defaultFor))
			for _, t := range defaultFor {
				if t != dt {
					filtered = append(filtered, t)
				}
			}
			defaultFor = filtered
		}
		return modelTypes, orderTypes(defaultFor), nil
	}

	if input.DefaultFor == nil && input.IsDefault != nil {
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
			return modelTypes, orderTypes(defaultFor), nil
		}
		if *input.IsDefault {
			defaultFor = append([]string(nil), modelTypes...)
		} else {
			defaultFor = []string{}
		}
	}
	return modelTypes, orderTypes(defaultFor), nil
}

func orderTypes(types []string) []string {
	seen := make(map[string]bool, len(types))
	for _, t := range types {
		seen[t] = true
	}
	out := make([]string, 0, len(seen))
	for _, canonical := range validModelTypes {
		if seen[canonical] {
			out = append(out, canonical)
		}
	}
	return out
}

func validateBaseURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ErrInvalid
	}
	return nil
}

// List 返回脱敏后的模型列表；指定 modelType 时按包含该能力筛选。
func (s *Service) List(ctx context.Context, modelType string) ([]PublicModel, error) {
	query := `
		SELECT id, name, model_types, default_for, provider, base_url, model_identifier,
		       (api_key_encrypted IS NOT NULL AND octet_length(api_key_encrypted) > 0),
		       embedding_dim, is_local, extra_config, created_at
		FROM ai_models`
	var args []any
	if modelType != "" {
		if !isValidModelType(modelType) {
			return nil, ErrInvalid
		}
		query += ` WHERE $1 = ANY(model_types) ORDER BY ($1 = ANY(default_for)) DESC, created_at DESC`
		args = append(args, modelType)
	} else {
		query += ` ORDER BY cardinality(default_for) DESC, model_types, created_at DESC`
	}

	rows, err := s.rt.Pool().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []PublicModel{}
	for rows.Next() {
		item, err := scanPublicModel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Create 新增模型配置；设为某类型默认时同事务仅移除其他模型在该类型上的默认标记。
func (s *Service) Create(ctx context.Context, input CreateInput) (PublicModel, error) {
	name := strings.TrimSpace(input.Name)
	provider := strings.TrimSpace(input.Provider)
	baseURL := llm.NormalizeBaseURL(input.BaseURL)
	identifier := strings.TrimSpace(input.ModelIdentifier)
	modelTypes, defaultFor, err := resolveCreateTypes(input)
	if err != nil || name == "" || provider == "" || identifier == "" || validateBaseURL(baseURL) != nil {
		return PublicModel{}, ErrInvalid
	}
	if input.EmbeddingDim != nil && *input.EmbeddingDim <= 0 {
		return PublicModel{}, ErrInvalid
	}
	extra := input.ExtraConfig
	if len(extra) == 0 {
		extra = json.RawMessage(`{}`)
	}
	if _, _, err := parseEndpointExtra(extra); err != nil {
		return PublicModel{}, ErrInvalid
	}
	var encrypted []byte
	if strings.TrimSpace(input.APIKey) != "" {
		encrypted, err = crypto.EncryptAESGCM(s.cfg.EncryptionKey, []byte(strings.TrimSpace(input.APIKey)))
		if err != nil {
			return PublicModel{}, err
		}
	}

	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return PublicModel{}, err
	}
	defer tx.Rollback(ctx)

	for _, mt := range defaultFor {
		if _, err := tx.Exec(ctx, `UPDATE ai_models SET default_for = array_remove(default_for, $1) WHERE $1 = ANY(default_for)`, mt); err != nil {
			return PublicModel{}, err
		}
	}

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

	item, err := scanPublicModel(row)
	if err != nil {
		return PublicModel{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PublicModel{}, err
	}
	return item, nil
}

// Update 更新模型配置；在事务内锁定目标行，避免并发切换不同默认类型时互相覆盖。
func (s *Service) Update(ctx context.Context, id uuid.UUID, input UpdateInput) (PublicModel, error) {
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return PublicModel{}, err
	}
	defer tx.Rollback(ctx)

	raw, err := getRawForUpdate(ctx, tx, id)
	if err != nil {
		return PublicModel{}, err
	}
	name := raw.name
	if input.Name != nil {
		name = strings.TrimSpace(*input.Name)
	}
	modelTypes, defaultFor, err := resolveUpdateTypes(raw.modelTypes, raw.defaultFor, input)
	if err != nil {
		return PublicModel{}, ErrInvalid
	}
	provider := raw.provider
	if input.Provider != nil {
		provider = strings.TrimSpace(*input.Provider)
	}
	baseURL := raw.baseURL
	if input.BaseURL != nil {
		baseURL = llm.NormalizeBaseURL(*input.BaseURL)
	}
	identifier := raw.modelIdentifier
	if input.ModelIdentifier != nil {
		identifier = strings.TrimSpace(*input.ModelIdentifier)
	}
	if name == "" || provider == "" || identifier == "" || validateBaseURL(baseURL) != nil {
		return PublicModel{}, ErrInvalid
	}
	encrypted := raw.apiKeyEncrypted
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
	dim := raw.embeddingDim
	if input.EmbeddingDim != nil {
		if *input.EmbeddingDim <= 0 {
			return PublicModel{}, ErrInvalid
		}
		v := *input.EmbeddingDim
		dim = &v
	}
	isLocal := raw.isLocal
	if input.IsLocal != nil {
		isLocal = *input.IsLocal
	}
	extra := raw.extraConfig
	if len(input.ExtraConfig) > 0 {
		if _, _, err := parseEndpointExtra(input.ExtraConfig); err != nil {
			return PublicModel{}, ErrInvalid
		}
		extra = input.ExtraConfig
	}

	for _, mt := range defaultFor {
		if _, err := tx.Exec(ctx, `UPDATE ai_models SET default_for = array_remove(default_for, $1) WHERE $1 = ANY(default_for) AND id <> $2`, mt, id); err != nil {
			return PublicModel{}, err
		}
	}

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

	item, err := scanPublicModel(row)
	if err != nil {
		return PublicModel{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PublicModel{}, err
	}
	return item, nil
}

// Delete 删除模型配置。
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM ai_models WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Test 实际发起轻量探活；targetType 非空时仅测指定协议，为空时探测全部已启用协议。
func (s *Service) Test(ctx context.Context, id uuid.UUID, targetType string) (TestResult, error) {
	raw, err := s.getRaw(ctx, id)
	if err != nil {
		return TestResult{}, err
	}
	types, err := NormalizeModelTypes(raw.modelTypes)
	if err != nil {
		return TestResult{}, ErrInvalid
	}
	probeTypes := types
	trimmed := strings.TrimSpace(targetType)
	if trimmed != "" {
		if !isValidModelType(trimmed) || !containsType(types, trimmed) {
			return TestResult{}, ErrInvalid
		}
		probeTypes = []string{trimmed}
	}

	apiKey := ""
	if len(raw.apiKeyEncrypted) > 0 {
		plain, err := crypto.DecryptAESGCM(s.cfg.EncryptionKey, raw.apiKeyEncrypted)
		if err != nil {
			return TestResult{}, fmt.Errorf("decrypt api key: %w", err)
		}
		apiKey = string(plain)
	}
	existingDim := 0
	if raw.embeddingDim != nil {
		existingDim = *raw.embeddingDim
	}

	results := make(map[string]ProtocolTestResult, len(probeTypes))
	allOK := true
	var maxLatency int64
	var detectedDim int
	var dimWarning string
	var errMsgs []string

	for _, pt := range probeTypes {
		ep := llm.Endpoint{
			Provider:        raw.provider,
			BaseURL:         raw.baseURL,
			ModelIdentifier: raw.modelIdentifier,
			APIKey:          apiKey,
			ModelType:       pt,
			IsLocal:         raw.isLocal,
		}
		pr := s.probeProtocol(ctx, id, existingDim, ep)
		results[pt] = pr
		if pr.LatencyMs > maxLatency {
			maxLatency = pr.LatencyMs
		}
		if pr.DetectedDim > 0 {
			detectedDim = pr.DetectedDim
			dimWarning = pr.DimWarning
		}
		if !pr.OK {
			allOK = false
			if pr.Message != "" {
				if len(probeTypes) == 1 {
					errMsgs = append(errMsgs, pr.Message)
				} else {
					errMsgs = append(errMsgs, fmt.Sprintf("%s: %s", pt, pr.Message))
				}
			}
		}
	}

	return TestResult{
		OK:          allOK,
		LatencyMs:   maxLatency,
		DetectedDim: detectedDim,
		DimWarning:  dimWarning,
		Message:     strings.Join(errMsgs, "; "),
		Results:     results,
	}, nil
}

func (s *Service) probeProtocol(ctx context.Context, id uuid.UUID, existingDim int, ep llm.Endpoint) ProtocolTestResult {
	switch ep.ModelType {
	case "embedding":
		latency, dim, err := s.client.TestEmbedding(ctx, ep)
		if err != nil {
			return ProtocolTestResult{OK: false, Message: err.Error()}
		}
		// 若数据库尚未记录维度则自动回填探测值。
		if existingDim == 0 && dim > 0 {
			_, _ = s.rt.Pool().Exec(ctx, `UPDATE ai_models SET embedding_dim = $2 WHERE id = $1`, id, dim)
		}
		return ProtocolTestResult{
			OK:          true,
			LatencyMs:   latency,
			DetectedDim: dim,
			DimWarning:  DimWarning("embedding", &dim),
		}
	case "rerank":
		latency, err := s.client.TestRerank(ctx, ep)
		if err != nil {
			return ProtocolTestResult{OK: false, Message: err.Error()}
		}
		return ProtocolTestResult{OK: true, LatencyMs: latency}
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
	return s.defaultByType(ctx, "embedding")
}

// DefaultChat 返回当前默认 Chat 模型及其解密凭据。
func (s *Service) DefaultChat(ctx context.Context) (ResolvedModel, bool, error) {
	return s.defaultByType(ctx, "chat")
}

// DefaultRerank 返回当前默认 Rerank 模型及其解密凭据。
func (s *Service) DefaultRerank(ctx context.Context) (ResolvedModel, bool, error) {
	return s.defaultByType(ctx, "rerank")
}

// DefaultVLM 返回当前默认视觉多模态模型及其解密凭据。
func (s *Service) DefaultVLM(ctx context.Context) (ResolvedModel, bool, error) {
	return s.defaultByType(ctx, "vlm")
}

func (s *Service) defaultByType(ctx context.Context, modelType string) (ResolvedModel, bool, error) {
	var id uuid.UUID
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id FROM ai_models
		WHERE $1 = ANY(model_types)
		ORDER BY ($1 = ANY(default_for)) DESC, created_at DESC
		LIMIT 1
	`, modelType).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResolvedModel{}, false, nil
	}
	if err != nil {
		return ResolvedModel{}, false, err
	}
	resolved, err := s.resolveByID(ctx, id, modelType)
	if err != nil {
		return ResolvedModel{}, false, err
	}
	return resolved, true, nil
}

type rawModel struct {
	id              uuid.UUID
	name            string
	modelTypes      []string
	defaultFor      []string
	provider        string
	baseURL         string
	modelIdentifier string
	apiKeyEncrypted []byte
	embeddingDim    *int
	isLocal         bool
	extraConfig     json.RawMessage
}

func (s *Service) getRaw(ctx context.Context, id uuid.UUID) (rawModel, error) {
	var r rawModel
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, name, model_types, default_for, provider, base_url, model_identifier,
		       api_key_encrypted, embedding_dim, is_local, extra_config
		FROM ai_models WHERE id = $1
	`, id).Scan(
		&r.id, &r.name, &r.modelTypes, &r.defaultFor, &r.provider, &r.baseURL, &r.modelIdentifier,
		&r.apiKeyEncrypted, &r.embeddingDim, &r.isLocal, &r.extraConfig,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return rawModel{}, ErrNotFound
	}
	return r, err
}

func getRawForUpdate(ctx context.Context, tx pgx.Tx, id uuid.UUID) (rawModel, error) {
	var r rawModel
	err := tx.QueryRow(ctx, `
		SELECT id, name, model_types, default_for, provider, base_url, model_identifier,
		       api_key_encrypted, embedding_dim, is_local, extra_config
		FROM ai_models WHERE id = $1
		FOR UPDATE
	`, id).Scan(
		&r.id, &r.name, &r.modelTypes, &r.defaultFor, &r.provider, &r.baseURL, &r.modelIdentifier,
		&r.apiKeyEncrypted, &r.embeddingDim, &r.isLocal, &r.extraConfig,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return rawModel{}, ErrNotFound
	}
	return r, err
}

func (s *Service) resolveByID(ctx context.Context, id uuid.UUID, modelType string) (ResolvedModel, error) {
	raw, err := s.getRaw(ctx, id)
	if err != nil {
		return ResolvedModel{}, err
	}
	apiKey := ""
	if len(raw.apiKeyEncrypted) > 0 {
		plain, err := crypto.DecryptAESGCM(s.cfg.EncryptionKey, raw.apiKeyEncrypted)
		if err != nil {
			return ResolvedModel{}, fmt.Errorf("decrypt api key: %w", err)
		}
		apiKey = string(plain)
	}
	dim := 0
	if raw.embeddingDim != nil {
		dim = *raw.embeddingDim
	}
	epType := modelType
	if epType == "" && len(raw.modelTypes) > 0 {
		epType = raw.modelTypes[0]
	}
	reasoningEffort, maxTokens, err := parseEndpointExtra(raw.extraConfig)
	if err != nil {
		return ResolvedModel{}, fmt.Errorf("parse extra_config: %w", err)
	}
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

func parseEndpointExtra(raw json.RawMessage) (string, int, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return "", 0, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return "", 0, ErrInvalid
	}
	var (
		effort    string
		maxTokens int
	)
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
	return effort, maxTokens, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanPublicModel(row scanner) (PublicModel, error) {
	var m PublicModel
	err := row.Scan(
		&m.ID, &m.Name, &m.ModelTypes, &m.DefaultFor, &m.Provider, &m.BaseURL, &m.ModelIdentifier,
		&m.HasAPIKey, &m.EmbeddingDim, &m.IsLocal, &m.ExtraConfig, &m.CreatedAt,
	)
	if err != nil {
		return PublicModel{}, err
	}
	if m.ModelTypes == nil {
		m.ModelTypes = []string{}
	}
	if m.DefaultFor == nil {
		m.DefaultFor = []string{}
	}
	if len(m.ModelTypes) > 0 {
		m.ModelType = m.ModelTypes[0]
	}
	m.IsDefault = len(m.DefaultFor) > 0
	if len(m.ExtraConfig) == 0 {
		m.ExtraConfig = json.RawMessage(`{}`)
	}
	m.DimWarning = DimWarningForTypes(m.ModelTypes, m.EmbeddingDim)
	return m, nil
}
