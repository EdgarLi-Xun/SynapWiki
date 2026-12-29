// Package retriever 实现基于空间与文档权限隔离的混合检索（向量 + 词法 + RRF + 可选 Rerank）与纯词法降级检索。
package retriever

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
)

// 检索默认阈值与召回参数常量。
const (
	// DefaultMinConfidence 默认最小置信度阈值，用于过滤低分候选分块。
	DefaultMinConfidence = 0.35
	// DefaultSearchLimit 未指定或传入非正数 Limit 时默认返回的最大条数。
	DefaultSearchLimit   = 15
	// MaxSearchLimit 单次检索允许返回的最大条数上限。
	MaxSearchLimit       = 50
	// defaultRRFK 倒数排名融合（RRF）平滑常数 k，用于抑制头部排名权重过陡。
	defaultRRFK          = 60.0
	// lexFallbackThreshold 无 Rerank 时纯词法得分保留候选的最低阈值。
	lexFallbackThreshold = 0.12
)

// ScopeFilter 限定检索范围的可选过滤条件。
type ScopeFilter struct {
	// DocumentID 可选的目标文档 ID；为 nil 时不限制单个文档。
	DocumentID   *uuid.UUID  `json:"document_id,omitempty"`
	// SpaceIDs 可选的空间 ID 白名单；为空时不按空间列表进一步缩小范围。
	SpaceIDs     []uuid.UUID `json:"space_ids,omitempty"`
	// PersonalOnly 为 true 时仅检索当前用户的 personal 空间。
	PersonalOnly bool        `json:"personal_only,omitempty"`
	// DocTypes 可选的文档类型过滤列表；为空时不限制文档类型。
	DocTypes     []string    `json:"doc_types,omitempty"`
	// Tags 可选的文档标签过滤列表，命中任意一个标签即符合条件。
	Tags         []string    `json:"tags,omitempty"`
}

// SearchInput 是混合搜索或词法搜索的请求参数。
type SearchInput struct {
	// Query 用户输入的检索查询文本；去除首尾空白后为空时直接返回空列表。
	Query        string      `json:"query"`
	// SpaceIDs 可选的空间 ID 过滤列表；为空时覆盖全部可访问空间。
	SpaceIDs     []uuid.UUID `json:"space_ids,omitempty"`
	// DocTypes 可选的文档类型过滤列表。
	DocTypes     []string    `json:"doc_types,omitempty"`
	// Tags 可选的标签过滤列表，采用数组重叠匹配语义。
	Tags         []string    `json:"tags,omitempty"`
	// DocumentID 可选的单一文档 ID 限定；为 nil 时跨文档检索。
	DocumentID   *uuid.UUID  `json:"document_id,omitempty"`
	// PersonalOnly 为 true 时仅在个人空间内检索。
	PersonalOnly bool        `json:"personal_only,omitempty"`
	// Mode 检索模式，支持 hybrid（默认）或 lexical。
	Mode         string      `json:"mode,omitempty"` // hybrid | lexical
	// Limit 期望返回的最大命中条数；非正数取默认值，超出上限将被截断。
	Limit        int         `json:"limit,omitempty"`
}

// ChunkHit 表示单条命中的文档分块及其元数据与多阶段打分。
type ChunkHit struct {
	// ChunkID 命中的文档分块主键 ID。
	ChunkID        uuid.UUID  `json:"chunk_id"`
	// DocumentID 分块所属文档 ID。
	DocumentID     uuid.UUID  `json:"doc_id"`
	// SpaceID 分块所属空间 ID。
	SpaceID        uuid.UUID  `json:"space_id"`
	// SpaceSlug 所属空间短标识 slug。
	SpaceSlug      string     `json:"space_slug"`
	// SpaceName 所属空间展示名称。
	SpaceName      string     `json:"space_name"`
	// Title 所属文档标题。
	Title          string     `json:"title"`
	// Slug 所属文档短标识 slug。
	Slug           string     `json:"slug"`
	// DocType 所属文档类型标识。
	DocType        string     `json:"doc_type"`
	// DocStatus 所属文档状态（如 deprecated 表示已废弃）。
	DocStatus      string     `json:"doc_status"`
	// DocNextReview 所属文档下次保鲜复审时间；为 nil 表示未设置复审期限。
	DocNextReview  *time.Time `json:"doc_next_review_at,omitempty"`
	// StaleWarning 为 true 表示文档已废弃或超过复审期限，需要向用户提示保鲜风险。
	StaleWarning   bool       `json:"stale_warning"`
	// HeadingPath 分块所在的标题层级路径。
	HeadingPath    string     `json:"heading_path"`
	// Content 分块完整正文内容。
	Content        string     `json:"content"`
	// Snippet 围绕查询词截取的简短摘要文本。
	Snippet        string     `json:"snippet"`
	// ChunkKind 分块类型（如正文、代码块等）。
	ChunkKind      string     `json:"chunk_kind"`
	// CodeLang 代码分块的语言标识；非代码分块时为 nil。
	CodeLang       *string    `json:"code_lang,omitempty"`
	// VecScore 向量余弦相似度分值（范围通常为 0 到 1）。
	VecScore       float64    `json:"vec_score"`
	// LexScore 词法综合得分（融合 TSV 排序分、Trigram 相似度及子串命中加分）。
	LexScore       float64    `json:"lex_score"`
	// RRFScore 向量排名与词法排名的 RRF 融合分值；纯词法模式下为 0。
	RRFScore       float64    `json:"rrf_score"`
	// RerankScore 精排模型打分；未启用或精排失败时为 nil。
	RerankScore    *float64   `json:"rerank_score,omitempty"`
	// FinalScore 最终用于排序和前端展示的分值。
	FinalScore     float64    `json:"score"`
	// ExactTSVMatch 是否命中全文检索 TSV 或大小写不敏感子串精确匹配（仅内部过滤使用，不序列化输出）。
	ExactTSVMatch  bool       `json:"-"`
}

// DebugTrace 记录检索各阶段快照信息（写入 qa_messages.rag_debug_trace）。
type DebugTrace struct {
	// RawQuery 去除首尾空白后的原始查询词。
	RawQuery         string     `json:"raw_query"`
	// Mode 实际执行的检索模式（hybrid 或 lexical）。
	Mode             string     `json:"mode"`
	// Degraded 是否因 Embedding 缺失或失败而从混合模式降级为词法模式。
	Degraded         bool       `json:"degraded"`
	// DegradeReason 降级原因中文说明；未降级时为空字符串。
	DegradeReason    string     `json:"degrade_reason,omitempty"`
	// RetrievedCount 过滤前召回的候选分块总数。
	RetrievedCount   int        `json:"retrieved_count"`
	// FilteredCount 被置信度阈值过滤淘汰的候选数量。
	FilteredCount    int        `json:"filtered_count"`
	// MinConfidence 本次过滤使用的最小置信度阈值。
	MinConfidence    float64    `json:"min_confidence"`
	// UsedReranker 本次检索是否成功应用了 Rerank 精排模型。
	UsedReranker     bool       `json:"used_reranker"`
	// EmbeddingModelID 本次混合检索使用的默认 Embedding 模型 ID；未调用时为 nil。
	EmbeddingModelID *uuid.UUID `json:"embedding_model_id,omitempty"`
	// Candidates 过滤前的全量候选分块列表及各阶段打分快照。
	Candidates       []ChunkHit `json:"candidates"`
}

// SearchResult 是搜索接口与 RAG 召回流程共用的统一结果结构。
type SearchResult struct {
	// Items 经过打分、排序、置信度过滤与 Limit 截断后的命中结果列表。
	Items         []ChunkHit `json:"items"`
	// Mode 实际执行的检索模式（hybrid 或 lexical）。
	Mode          string     `json:"mode"`
	// Degraded 是否发生过降级（如从混合检索降级至纯词法检索）。
	Degraded      bool       `json:"degraded"`
	// DegradeReason 降级原因描述；未降级时为空。
	DegradeReason string     `json:"degrade_reason,omitempty"`
	// HasStale 最终返回的结果集中是否包含至少一条过期或废弃文档分块。
	HasStale      bool       `json:"has_stale"`
	// Trace 内部检索调试追踪快照（不直接通过搜索 API JSON 序列化）。
	Trace         DebugTrace `json:"-"`
}

// Service 提供权限隔离的混合检索与词法检索服务。
type Service struct {
	// rt 运行时依赖，提供数据库连接池访问。
	rt     *runtime.Runtime
	// models 模型配置服务，用于读取默认 Embedding 与 Rerank 模型。
	models *modelcfg.Service
	// llmCli 外部模型 HTTP 客户端，用于调用 Embedding 和 Rerank 接口。
	llmCli *llm.Client
}

// NewService 创建检索服务并初始化带 20 秒超时的模型客户端。
func NewService(rt *runtime.Runtime, models *modelcfg.Service) *Service {
	// 组装运行时依赖、模型配置服务和 LLM 客户端。
	return &Service{
		rt:     rt,
		models: models,
		llmCli: llm.NewClient(20 * time.Second),
	}
}

// IsChunkAllowed 镜像 SQL accessible_spaces + base_allowed_chunks 的权限规则，供权限矩阵测试复用。
// 注意：personal 空间绝对仅 owner_id 可召回（Admin 也不可越权）。
func IsChunkAllowed(actorID uuid.UUID, spaceType, spaceVis string, spaceOwnerID uuid.UUID, isTeamMember bool, docEffectiveVis string, docOwnerID uuid.UUID) bool {
	// 先初始化空间级可访问标记为 false。
	spaceOK := false
	// 根据空间类型判断当前操作者是否有权进入该空间。
	switch spaceType {
	case "personal":
		// 个人空间严格仅允许空间所有者访问，不向管理员豁免。
		spaceOK = spaceOwnerID == actorID
	case "team":
		// 团队空间允许团队成员访问，或空间可见性为 internal / public 时全员可读。
		spaceOK = isTeamMember || spaceVis == "internal" || spaceVis == "public"
	default:
		// 未知空间类型按最小权限原则拒绝访问。
		spaceOK = false
	}
	// 空间不可访问时直接拒绝该分块。
	if !spaceOK {
		return false
	}
	// 文档有效可见性为 private 时，仅允许文档所有者召回。
	if docEffectiveVis == "private" && docOwnerID != actorID {
		return false
	}
	// 空间与文档权限校验均通过，允许召回。
	return true
}

// IsStale 判断文档是否已废弃或已超过保鲜复审周期。
func IsStale(docStatus string, nextReviewAt *time.Time, now time.Time) bool {
	// 文档状态标记为 deprecated 时直接视为过期。
	if docStatus == "deprecated" {
		return true
	}
	// 若设置了下次复审时间且早于当前时间，则判定为已超期。
	return nextReviewAt != nil && nextReviewAt.Before(now)
}

// stripBreadcrumbPrefix 剥离分块顶部由 chunker 注入的 "[heading_path]\n" 前缀，避免摘要重复展示面包屑。
func stripBreadcrumbPrefix(content, headingPath string) string {
	// 缺少标题路径时直接返回原文。
	if headingPath == "" {
		return content
	}
	prefix := "[" + headingPath + "]"
	// 仅在前缀完全匹配且紧跟换行符时剥离，避免误删正文开头方括号文本。
	if !strings.HasPrefix(content, prefix) {
		return content
	}
	rest := content[len(prefix):]
	if strings.HasPrefix(rest, "\r\n") {
		rest = strings.TrimLeft(rest[2:], " \t\r\n")
	} else if strings.HasPrefix(rest, "\n") {
		rest = strings.TrimLeft(rest[1:], " \t\r\n")
	} else {
		return content
	}
	// 剥离后若正文为空则回退原文，避免返回空摘要。
	if rest == "" {
		return content
	}
	return rest
}

// BuildSnippet 抽取围绕查询词的简短摘录，并在首尾截断处添加省略号。
func BuildSnippet(content, query string, maxRunes int) string {
	// 未传入合法最大字符数时回退到默认 180 个字符。
	if maxRunes <= 0 {
		maxRunes = 180
	}
	// 将连续空白与换行折叠为单个空格，生成单行文本。
	flat := strings.Join(strings.Fields(content), " ")
	// 按 Unicode 码点切片，避免截断多字节中文字符。
	runes := []rune(flat)
	// 若总长度不超过上限则直接返回完整单行文本。
	if len(runes) <= maxRunes {
		return flat
	}
	// 统一转为小写用于大小写不敏感匹配。
	lowerFlat := strings.ToLower(flat)
	// 去除查询词首尾空白并转小写。
	lowerQ := strings.ToLower(strings.TrimSpace(query))
	// pos 记录命中词在 rune 切片中的起始偏移，-1 表示未命中。
	pos := -1
	// 仅在查询词非空时尝试定位匹配位置。
	if lowerQ != "" {
		// 优先尝试完整查询短语的子串匹配。
		if idx := strings.Index(lowerFlat, lowerQ); idx >= 0 {
			// 将字节偏移换算为 rune 字符偏移。
			pos = len([]rune(lowerFlat[:idx]))
		} else {
			// 完整短语未命中时，按空白切分词项依次查找首个命中词。
			for _, tok := range strings.Fields(lowerQ) {
				if idx := strings.Index(lowerFlat, tok); idx >= 0 {
					// 记录首个命中词的 rune 起始位置并结束遍历。
					pos = len([]rune(lowerFlat[:idx]))
					break
				}
			}
		}
	}
	// 若未找到任何查询词，则从文本开头截取指定长度并附加省略号。
	if pos < 0 {
		return string(runes[:maxRunes]) + "…"
	}
	// 将截取窗口起点设在命中位置前方约三分之一窗口处以保留上文。
	start := pos - maxRunes/3
	// 防止起始下标越界小于 0。
	if start < 0 {
		start = 0
	}
	// 计算截取窗口终点下标。
	end := start + maxRunes
	// 防止终点下标超过总长度。
	if end > len(runes) {
		end = len(runes)
	}
	// 起点大于 0 时前置省略号标记左侧被截断。
	prefix := ""
	if start > 0 {
		prefix = "…"
	}
	// 终点小于总长度时后置省略号标记右侧被截断。
	suffix := ""
	if end < len(runes) {
		suffix = "…"
	}
	// 拼接前后省略号与截取窗口文本并返回。
	return prefix + string(runes[start:end]) + suffix
}

// Search 执行权限隔离混合检索或纯词法检索，并支持降级、Rerank 精排、保鲜标记与置信度过滤。
func (s *Service) Search(ctx context.Context, actorID uuid.UUID, input SearchInput) (SearchResult, error) {
	// 去除查询词首尾空白。
	query := strings.TrimSpace(input.Query)
	// 空查询直接返回空结果且使用词法模式，避免无效查库和向量化调用。
	if query == "" {
		return SearchResult{Items: []ChunkHit{}, Mode: "lexical"}, nil
	}
	// 读取调用方期望的返回条数。
	limit := input.Limit
	// 非正数 Limit 回退为默认条数。
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	// 超出最大限制时钳制到上限，防止过大结果集。
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}
	// 规范化检索模式字符串（去空白并转小写）。
	mode := strings.ToLower(strings.TrimSpace(input.Mode))
	// 除显式指定 lexical 外，默认统一走 hybrid 混合检索。
	if mode != "lexical" {
		mode = "hybrid"
	}

	// 声明检索过程状态变量与调试追踪字段。
	var (
		// degraded 标记是否发生混合检索到词法检索的降级。
		degraded      bool
		// degradeReason 记录降级原因提示文案。
		degradeReason string
		// candidates 存放召回阶段得到的候选分块切片。
		candidates    []ChunkHit
		// embedModelID 记录本次向量化所使用的模型 ID 指针。
		embedModelID  *uuid.UUID
		// usedReranker 标记本次是否成功执行了 Rerank 精排。
		usedReranker  bool
	)

	// 混合检索分支：优先获取默认 Embedding 模型并执行向量化与混合召回。
	if mode == "hybrid" {
		// 读取系统配置的默认 Embedding 模型。
		embedModel, hasEmbed, err := s.models.DefaultEmbedding(ctx)
		// 读取模型配置报错时降级为纯词法检索。
		if err != nil {
			slog.Warn("rag search load default embedding model failed; degrading to lexical", "err", err)
			degraded = true
			degradeReason = "读取 Embedding 模型失败，已降级为词法检索"
			mode = "lexical"
		} else if !hasEmbed {
			// 未配置默认 Embedding 模型时同样降级为词法检索。
			degraded = true
			degradeReason = "尚未配置默认 Embedding 模型，已降级为词法检索"
			mode = "lexical"
		} else {
			// 调用 Embedding 接口将查询文本转换为向量。
			vecs, err := s.llmCli.Embed(ctx, embedModel.Endpoint, []string{query})
			// 接口失败或返回空向量时降级为词法检索。
			if err != nil || len(vecs) == 0 || len(vecs[0]) == 0 {
				if err != nil {
					slog.Warn("rag search query embedding failed; degrading to lexical",
						"provider", embedModel.Endpoint.Provider,
						"model", embedModel.Endpoint.ModelIdentifier,
						"err", err,
					)
				} else {
					slog.Warn("rag search query embedding returned empty vector; degrading to lexical",
						"provider", embedModel.Endpoint.Provider,
						"model", embedModel.Endpoint.ModelIdentifier,
					)
				}
				degraded = true
				degradeReason = "查询向量化失败，已降级为词法检索"
				mode = "lexical"
			} else {
				// 拷贝模型 ID 并记录指针用于调试追踪。
				id := embedModel.ID
				embedModelID = &id
				// 执行 SQL 权限隔离混合检索（向量 + 词法 + RRF）。
				candidates, err = s.queryHybrid(ctx, actorID, query, vecs[0], embedModel.ID, input)
				// 数据库查询错误直接向上返回，不再吞错降级。
				if err != nil {
					return SearchResult{}, err
				}
			}
		}
	}

	// 纯词法检索分支（主动指定 lexical 或混合检索降级后触发）。
	if mode == "lexical" {
		// 声明局部错误变量避免遮蔽外层状态。
		var err error
		// 执行 SQL 权限隔离词法检索。
		candidates, err = s.queryLexical(ctx, actorID, query, input)
		// 查询异常时返回空结果及错误。
		if err != nil {
			return SearchResult{}, err
		}
	}

	// 若配置了默认 Rerank 模型且为混合检索模式，对 Top-20 候选执行精排。
	if mode == "hybrid" && len(candidates) > 0 {
		// 查询默认 Rerank 模型；未配置或读取失败时静默跳过精排。
		if rerankModel, hasRerank, err := s.models.DefaultRerank(ctx); err == nil && hasRerank {
			// 组装待精排的候选正文列表，顺序与 candidates 一一对应。
			docs := make([]string, len(candidates))
			for i, c := range candidates {
				docs[i] = c.Content
			}
			// 调用 Rerank 接口对候选重新打分；失败或结果为空时保留原排序逻辑。
			if ranked, rErr := s.llmCli.Rerank(ctx, rerankModel.Endpoint, query, docs, len(candidates)); rErr == nil && len(ranked) > 0 {
				// 标记已成功应用精排得分。
				usedReranker = true
				// 按返回索引回填每个候选的精排分与最终分。
				for _, item := range ranked {
					// 防止外部模型返回越界索引导致 panic。
					if item.Index >= 0 && item.Index < len(candidates) {
						sc := item.Score
						candidates[item.Index].RerankScore = &sc
						candidates[item.Index].FinalScore = sc
					}
				}
			}
		}
	}

	// 捕获当前时间用于统一判断全部候选文档的保鲜状态。
	now := time.Now()
	// 遍历候选分块补全摘录、过期警示与无精排时的回退综合分。
	for i := range candidates {
		// 剥离分块顶部重复的面包屑前缀后，围绕查询词生成最多 180 字符的摘录。
		candidates[i].Snippet = BuildSnippet(stripBreadcrumbPrefix(candidates[i].Content, candidates[i].HeadingPath), query, 180)
		// 根据文档状态与复审期限标记是否需要保鲜预警。
		candidates[i].StaleWarning = IsStale(candidates[i].DocStatus, candidates[i].DocNextReview, now)
		if !usedReranker {
			// 无 Rerank 时，使用语义与词法可读分值供阈值与展示。
			candidates[i].FinalScore = computeFallbackScore(candidates[i])
		}
	}

	// 按最终得分降序稳定排序；得分相同时再按 RRF 融合分降序打破平局。
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].FinalScore != candidates[j].FinalScore {
			return candidates[i].FinalScore > candidates[j].FinalScore
		}
		return candidates[i].RRFScore > candidates[j].RRFScore
	})

	// 根据是否启用精排及默认置信度阈值过滤低置信候选。
	filtered := FilterCandidates(candidates, usedReranker, DefaultMinConfidence)
	// 计算被阈值过滤剔除的候选条数用于调试追踪。
	filteredOut := len(candidates) - len(filtered)
	// 按请求 Limit 截断最终返回切片。
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}

	// 检查最终返回结果中是否存在过期或废弃文档。
	hasStale := false
	for _, item := range filtered {
		if item.StaleWarning {
			// 命中任意一条保鲜警告即置位并提前退出循环。
			hasStale = true
			break
		}
	}

	// 组装统一搜索结果及完整调试追踪快照并返回。
	return SearchResult{
		Items:         filtered,
		Mode:          mode,
		Degraded:      degraded,
		DegradeReason: degradeReason,
		HasStale:      hasStale,
		Trace: DebugTrace{
			RawQuery:         query,
			Mode:             mode,
			Degraded:         degraded,
			DegradeReason:    degradeReason,
			RetrievedCount:   len(candidates),
			FilteredCount:    filteredOut,
			MinConfidence:    DefaultMinConfidence,
			UsedReranker:     usedReranker,
			EmbeddingModelID: embedModelID,
			Candidates:       candidates,
		},
	}, nil
}

// computeFallbackScore 在未启用 Rerank 精排时计算适合展示与阈值对比的可读综合分值。
func computeFallbackScore(c ChunkHit) float64 {
	// 混合检索存在 RRF 融合分时优先取向量与截断后词法分的最大值。
	if c.RRFScore > 0 {
		// 保留语义与词法直观最大值用于 UI 展示，避免 RRF 0.03 被误读为低置信度。
		best := math.Max(c.VecScore, math.Min(1.0, c.LexScore))
		// 任意单项分值大于 0 时直接返回。
		if best > 0 {
			return best
		}
		// 两者均为 0 时将 RRF 分按经验系数放大并钳制在 1.0 内。
		return math.Min(1.0, c.RRFScore*30)
	}
	// 无 RRF 分时直接返回向量分与截断至 [0,1] 区间词法分的较大值。
	return math.Max(c.VecScore, math.Min(1.0, c.LexScore))
}

// FilterCandidates 执行置信度过滤；词法精确命中（TSV 或较高 Trigram）在无 Rerank 时予以保留。
func FilterCandidates(candidates []ChunkHit, usedReranker bool, minConfidence float64) []ChunkHit {
	// 预分配与候选等容量的结果切片减少扩容。
	out := make([]ChunkHit, 0, len(candidates))
	// 逐条判断是否满足置信度或词法保底条件。
	for _, c := range candidates {
		// 启用精排时严格要求存在 RerankScore 且不低于最小置信度阈值。
		if usedReranker {
			if c.RerankScore != nil && *c.RerankScore >= minConfidence {
				out = append(out, c)
			}
			// 继续处理下一条候选，不再走无精排回退条件。
			continue
		}
		// 未启用精排时，向量达标、精确 TSV/子串命中或词法分达保底阈值均予保留。
		if c.VecScore >= minConfidence || c.ExactTSVMatch || c.LexScore >= lexFallbackThreshold {
			out = append(out, c)
		}
	}
	// 返回通过筛选的候选列表。
	return out
}

// queryHybrid 执行基于 pgvector 向量召回与 PostgreSQL 全文/Trigram 词法召回的 RRF 融合查询（严格权限隔离）。
func (s *Service) queryHybrid(ctx context.Context, actorID uuid.UUID, query string, queryVec []float32, embedModelID uuid.UUID, input SearchInput) ([]ChunkHit, error) {
	// 获取查询向量维度以匹配存储列与索引类型。
	dim := len(queryVec)
	// 768/1024/1536 维使用 halfvec 表达式命中半精度 HNSW 索引。
	useHalfVec := dim == 768 || dim == 1024 || dim == 1536

	// 根据是否启用 halfvec 选择距离计算 SQL 片段与参数类型。
	var (
		// distExpr 嵌入 SQL 中的向量距离表达式。
		distExpr string
		// vecParam 传递给 pgx 的向量查询参数。
		vecParam any
	)
	if useHalfVec {
		// 构造半精度余弦距离表达式并包装为 HalfVector。
		distExpr = fmt.Sprintf("embedding::halfvec(%d) <=> $3::halfvec(%d)", dim, dim)
		vecParam = pgvector.NewHalfVector(queryVec)
	} else {
		// 其余维度回退为标准 vector 余弦距离表达式。
		distExpr = "embedding <=> $3::vector"
		vecParam = pgvector.NewVector(queryVec)
	}

	// 将空切片保持为 nil，以便 SQL 中 `$N IS NULL` 正确识别为“未传过滤条件”。
	var spaceIDs []uuid.UUID
	if len(input.SpaceIDs) > 0 {
		spaceIDs = input.SpaceIDs
	}
	// 同理规范化文档类型过滤数组。
	var docTypes []string
	if len(input.DocTypes) > 0 {
		docTypes = input.DocTypes
	}
	// 同理规范化标签过滤数组。
	var tags []string
	if len(input.Tags) > 0 {
		tags = input.Tags
	}

	// 构造多 CTE 混合检索 SQL：
	// 1. accessible_spaces 计算当前用户可访问空间（personal 严格仅所有者）；
	// 2. base_allowed_chunks 过滤软删、排除 AI 文档、私有文档与模型维度；
	// 3. vector_candidates 与 lexical_candidates 各自召回 Top-40；
	// 4. rrf_fused 全外连接并计算 RRF 分，最终按 RRF 降序取 Top-20。
	sql := fmt.Sprintf(`
WITH accessible_spaces AS (
    SELECT s.id, s.slug AS space_slug, s.name AS space_name
    FROM spaces s
    LEFT JOIN space_members sm ON sm.space_id = s.id AND sm.user_id = $1
    WHERE (
        (s.space_type = 'personal' AND s.owner_id = $1)
        OR (s.space_type = 'team' AND (sm.user_id IS NOT NULL OR s.visibility IN ('internal', 'public')))
    )
    AND ($5::uuid[] IS NULL OR s.id = ANY($5::uuid[]))
    AND ($6::boolean = false OR s.space_type = 'personal')
),
base_allowed_chunks AS (
    SELECT c.*, a.space_slug, a.space_name, d.title AS doc_title, d.slug AS doc_slug, d.tags AS doc_tags
    FROM document_chunks c
    JOIN accessible_spaces a ON a.id = c.space_id
    JOIN documents d ON d.id = c.document_id
    WHERE d.deleted_at IS NULL
      AND d.exclude_from_ai = false
      AND c.embedding_model_id = $4
      AND c.embedding_dim = %d
      AND (c.effective_vis <> 'private' OR c.doc_owner_id = $1)
      AND ($7::uuid IS NULL OR c.document_id = $7::uuid)
      AND ($8::text[] IS NULL OR c.doc_type = ANY($8::text[]))
      AND ($9::text[] IS NULL OR d.tags && $9::text[])
),
vector_candidates AS (
    SELECT id,
           GREATEST(0, 1 - (%s)) AS vec_score,
           ROW_NUMBER() OVER (ORDER BY %s) AS vec_rank
    FROM base_allowed_chunks
    ORDER BY %s
    LIMIT 40
),
lexical_candidates AS (
    SELECT id,
           (ts_rank_cd(search_tsv, websearch_to_tsquery('simple', $2)) * 0.6 + similarity(content, $2) * 0.4) AS lex_score,
           (search_tsv @@ websearch_to_tsquery('simple', $2)) AS tsv_hit,
           ROW_NUMBER() OVER (
               ORDER BY (ts_rank_cd(search_tsv, websearch_to_tsquery('simple', $2)) * 0.6 + similarity(content, $2) * 0.4) DESC
           ) AS lex_rank
    FROM base_allowed_chunks
    WHERE search_tsv @@ websearch_to_tsquery('simple', $2)
       OR content %% $2
       OR position(lower($2) in lower(content)) > 0
    LIMIT 40
),
rrf_fused AS (
    SELECT COALESCE(v.id, l.id) AS chunk_id,
           COALESCE(v.vec_score, 0)::float8 AS vec_score,
           COALESCE(l.lex_score, 0)::float8 AS lex_score,
           COALESCE(l.tsv_hit, false) AS tsv_hit,
           (COALESCE(1.0 / (%.1f + v.vec_rank), 0) + COALESCE(1.0 / (%.1f + l.lex_rank), 0))::float8 AS rrf_score
    FROM vector_candidates v
    FULL OUTER JOIN lexical_candidates l ON v.id = l.id
)
SELECT c.id, c.document_id, c.space_id, c.space_slug, c.space_name,
       c.doc_title, c.doc_slug, c.doc_type, c.doc_status, c.doc_next_review_at,
       c.heading_path, c.content, c.chunk_kind, c.code_lang,
       r.vec_score, r.lex_score, r.rrf_score, r.tsv_hit
FROM rrf_fused r
JOIN base_allowed_chunks c ON c.id = r.chunk_id
ORDER BY r.rrf_score DESC
LIMIT 20`, dim, distExpr, distExpr, distExpr, defaultRRFK, defaultRRFK)

	// 通过连接池执行参数化查询。
	rows, err := s.rt.Pool().Query(ctx, sql,
		actorID, query, vecParam, embedModelID,
		spaceIDs, input.PersonalOnly, input.DocumentID, docTypes, tags,
	)
	// 查询失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 确保查询结果集及时关闭释放连接。
	defer rows.Close()
	// 扫描所有命中行并返回 ChunkHit 列表。
	return scanHits(rows)
}

// queryLexical 执行纯词法权限隔离检索（结合 TSV、Trigram 相似度与子串匹配加权）。
func (s *Service) queryLexical(ctx context.Context, actorID uuid.UUID, query string, input SearchInput) ([]ChunkHit, error) {
	// 空过滤列表保持 nil，以适配 SQL `$N IS NULL` 可选条件判断。
	var spaceIDs []uuid.UUID
	if len(input.SpaceIDs) > 0 {
		spaceIDs = input.SpaceIDs
	}
	// 规范化文档类型过滤列表。
	var docTypes []string
	if len(input.DocTypes) > 0 {
		docTypes = input.DocTypes
	}
	// 规范化标签过滤列表。
	var tags []string
	if len(input.Tags) > 0 {
		tags = input.Tags
	}

	// 声明纯词法检索 SQL：先计算 accessible_spaces 权限范围，再按 TSV/Trigram/子串得分降序取 Top-20。
	const sql = `
WITH accessible_spaces AS (
    SELECT s.id, s.slug AS space_slug, s.name AS space_name
    FROM spaces s
    LEFT JOIN space_members sm ON sm.space_id = s.id AND sm.user_id = $1
    WHERE (
        (s.space_type = 'personal' AND s.owner_id = $1)
        OR (s.space_type = 'team' AND (sm.user_id IS NOT NULL OR s.visibility IN ('internal', 'public')))
    )
    AND ($3::uuid[] IS NULL OR s.id = ANY($3::uuid[]))
    AND ($4::boolean = false OR s.space_type = 'personal')
)
SELECT c.id, c.document_id, c.space_id, a.space_slug, a.space_name,
       d.title, d.slug, c.doc_type, c.doc_status, c.doc_next_review_at,
       c.heading_path, c.content, c.chunk_kind, c.code_lang,
       0::float8 AS vec_score,
       (ts_rank_cd(c.search_tsv, websearch_to_tsquery('simple', $2)) * 0.6 + similarity(c.content, $2) * 0.4 +
        CASE WHEN position(lower($2) in lower(c.content)) > 0 THEN 0.35 ELSE 0 END)::float8 AS lex_score,
       0::float8 AS rrf_score,
       (c.search_tsv @@ websearch_to_tsquery('simple', $2) OR position(lower($2) in lower(c.content)) > 0) AS tsv_hit
FROM document_chunks c
JOIN accessible_spaces a ON a.id = c.space_id
JOIN documents d ON d.id = c.document_id
WHERE d.deleted_at IS NULL
  AND d.exclude_from_ai = false
  AND (c.effective_vis <> 'private' OR c.doc_owner_id = $1)
  AND ($5::uuid IS NULL OR c.document_id = $5::uuid)
  AND ($6::text[] IS NULL OR c.doc_type = ANY($6::text[]))
  AND ($7::text[] IS NULL OR d.tags && $7::text[])
  AND (
      c.search_tsv @@ websearch_to_tsquery('simple', $2)
      OR c.content % $2
      OR position(lower($2) in lower(c.content)) > 0
  )
ORDER BY lex_score DESC
LIMIT 20`

	// 执行词法检索参数化查询。
	rows, err := s.rt.Pool().Query(ctx, sql,
		actorID, query, spaceIDs, input.PersonalOnly, input.DocumentID, docTypes, tags,
	)
	// 查询失败时返回错误。
	if err != nil {
		return nil, err
	}
	// 函数退出前关闭结果集释放连接。
	defer rows.Close()
	// 扫描命中行并返回分块列表。
	return scanHits(rows)
}

// rowScanner 抽象多行查询结果集接口，便于复用扫描逻辑与单元测试替换。
type rowScanner interface {
	// Next 推进游标至下一行；无更多行或发生错误时返回 false。
	Next() bool
	// Scan 将当前行各列值按顺序写入目标指针。
	Scan(dest ...any) error
	// Err 返回迭代过程中遇到的错误（若无则为 nil）。
	Err() error
}

// scanHits 遍历结果集并将每行记录映射为 ChunkHit 切片。
func scanHits(rows rowScanner) ([]ChunkHit, error) {
	// 初始化非 nil 空切片，保证无命中时 JSON 序列化为空数组 [] 而非 null。
	out := []ChunkHit{}
	// 逐行读取并解码检索命中记录。
	for rows.Next() {
		// 声明单条命中结果结构体。
		var h ChunkHit
		// 按 SQL SELECT 列顺序扫描分块元数据与各阶段得分。
		if err := rows.Scan(
			&h.ChunkID, &h.DocumentID, &h.SpaceID, &h.SpaceSlug, &h.SpaceName,
			&h.Title, &h.Slug, &h.DocType, &h.DocStatus, &h.DocNextReview,
			&h.HeadingPath, &h.Content, &h.ChunkKind, &h.CodeLang,
			&h.VecScore, &h.LexScore, &h.RRFScore, &h.ExactTSVMatch,
		); err != nil {
			// 单行扫描失败立即中断并返回错误。
			return nil, err
		}
		// 将解析完成的命中分块追加至输出切片。
		out = append(out, h)
	}
	// 返回扫描结果及迭代结束时可能出现的游标错误。
	return out, rows.Err()
}
