package retriever

import (
	"context"
	"fmt"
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

const (
	DefaultMinConfidence = 0.35
	DefaultSearchLimit   = 15
	MaxSearchLimit       = 50
	defaultRRFK          = 60.0
	lexFallbackThreshold = 0.12
)

// ScopeFilter 限定检索范围。
type ScopeFilter struct {
	DocumentID   *uuid.UUID  `json:"document_id,omitempty"`
	SpaceIDs     []uuid.UUID `json:"space_ids,omitempty"`
	PersonalOnly bool        `json:"personal_only,omitempty"`
	DocTypes     []string    `json:"doc_types,omitempty"`
	Tags         []string    `json:"tags,omitempty"`
}

// SearchInput 是混合搜索请求。
type SearchInput struct {
	Query        string      `json:"query"`
	SpaceIDs     []uuid.UUID `json:"space_ids,omitempty"`
	DocTypes     []string    `json:"doc_types,omitempty"`
	Tags         []string    `json:"tags,omitempty"`
	DocumentID   *uuid.UUID  `json:"document_id,omitempty"`
	PersonalOnly bool        `json:"personal_only,omitempty"`
	Mode         string      `json:"mode,omitempty"` // hybrid | lexical
	Limit        int         `json:"limit,omitempty"`
}

// ChunkHit 表示单条命中的文档分块。
type ChunkHit struct {
	ChunkID        uuid.UUID  `json:"chunk_id"`
	DocumentID     uuid.UUID  `json:"doc_id"`
	SpaceID        uuid.UUID  `json:"space_id"`
	SpaceSlug      string     `json:"space_slug"`
	SpaceName      string     `json:"space_name"`
	Title          string     `json:"title"`
	Slug           string     `json:"slug"`
	DocType        string     `json:"doc_type"`
	DocStatus      string     `json:"doc_status"`
	DocNextReview  *time.Time `json:"doc_next_review_at,omitempty"`
	StaleWarning   bool       `json:"stale_warning"`
	HeadingPath    string     `json:"heading_path"`
	Content        string     `json:"content"`
	Snippet        string     `json:"snippet"`
	ChunkKind      string     `json:"chunk_kind"`
	CodeLang       *string    `json:"code_lang,omitempty"`
	VecScore       float64    `json:"vec_score"`
	LexScore       float64    `json:"lex_score"`
	RRFScore       float64    `json:"rrf_score"`
	RerankScore    *float64   `json:"rerank_score,omitempty"`
	FinalScore     float64    `json:"score"`
	ExactTSVMatch  bool       `json:"-"`
}

// DebugTrace 记录检索阶段快照（写入 qa_messages.rag_debug_trace）。
type DebugTrace struct {
	RawQuery         string     `json:"raw_query"`
	Mode             string     `json:"mode"`
	Degraded         bool       `json:"degraded"`
	DegradeReason    string     `json:"degrade_reason,omitempty"`
	RetrievedCount   int        `json:"retrieved_count"`
	FilteredCount    int        `json:"filtered_count"`
	MinConfidence    float64    `json:"min_confidence"`
	UsedReranker     bool       `json:"used_reranker"`
	EmbeddingModelID *uuid.UUID `json:"embedding_model_id,omitempty"`
	Candidates       []ChunkHit `json:"candidates"`
}

// SearchResult 是搜索与 RAG 召回的统一结果。
type SearchResult struct {
	Items         []ChunkHit `json:"items"`
	Mode          string     `json:"mode"`
	Degraded      bool       `json:"degraded"`
	DegradeReason string     `json:"degrade_reason,omitempty"`
	HasStale      bool       `json:"has_stale"`
	Trace         DebugTrace `json:"-"`
}

// Service 提供权限隔离混合检索。
type Service struct {
	rt     *runtime.Runtime
	models *modelcfg.Service
	llmCli *llm.Client
}

// NewService 创建检索服务。
func NewService(rt *runtime.Runtime, models *modelcfg.Service) *Service {
	return &Service{
		rt:     rt,
		models: models,
		llmCli: llm.NewClient(20 * time.Second),
	}
}

// IsChunkAllowed 镜像 SQL accessible_spaces + base_allowed_chunks 的权限规则，供权限矩阵测试复用。
// 注意：personal 空间绝对仅 owner_id 可召回（Admin 也不可越权）。
func IsChunkAllowed(actorID uuid.UUID, spaceType, spaceVis string, spaceOwnerID uuid.UUID, isTeamMember bool, docEffectiveVis string, docOwnerID uuid.UUID) bool {
	spaceOK := false
	switch spaceType {
	case "personal":
		spaceOK = spaceOwnerID == actorID
	case "team":
		spaceOK = isTeamMember || spaceVis == "internal" || spaceVis == "public"
	default:
		spaceOK = false
	}
	if !spaceOK {
		return false
	}
	if docEffectiveVis == "private" && docOwnerID != actorID {
		return false
	}
	return true
}

// IsStale 判断文档是否废弃或超过保鲜复审周期。
func IsStale(docStatus string, nextReviewAt *time.Time, now time.Time) bool {
	if docStatus == "deprecated" {
		return true
	}
	return nextReviewAt != nil && nextReviewAt.Before(now)
}

// BuildSnippet 抽取围绕查询词的简短摘录。
func BuildSnippet(content, query string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 180
	}
	flat := strings.Join(strings.Fields(content), " ")
	runes := []rune(flat)
	if len(runes) <= maxRunes {
		return flat
	}
	lowerFlat := strings.ToLower(flat)
	lowerQ := strings.ToLower(strings.TrimSpace(query))
	pos := -1
	if lowerQ != "" {
		if idx := strings.Index(lowerFlat, lowerQ); idx >= 0 {
			pos = len([]rune(lowerFlat[:idx]))
		} else {
			for _, tok := range strings.Fields(lowerQ) {
				if idx := strings.Index(lowerFlat, tok); idx >= 0 {
					pos = len([]rune(lowerFlat[:idx]))
					break
				}
			}
		}
	}
	if pos < 0 {
		return string(runes[:maxRunes]) + "…"
	}
	start := pos - maxRunes/3
	if start < 0 {
		start = 0
	}
	end := start + maxRunes
	if end > len(runes) {
		end = len(runes)
	}
	prefix := ""
	if start > 0 {
		prefix = "…"
	}
	suffix := ""
	if end < len(runes) {
		suffix = "…"
	}
	return prefix + string(runes[start:end]) + suffix
}

// Search 执行权限隔离混合检索或纯词法检索。
func (s *Service) Search(ctx context.Context, actorID uuid.UUID, input SearchInput) (SearchResult, error) {
	query := strings.TrimSpace(input.Query)
	if query == "" {
		return SearchResult{Items: []ChunkHit{}, Mode: "lexical"}, nil
	}
	limit := input.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}
	mode := strings.ToLower(strings.TrimSpace(input.Mode))
	if mode != "lexical" {
		mode = "hybrid"
	}

	var (
		degraded      bool
		degradeReason string
		candidates    []ChunkHit
		embedModelID  *uuid.UUID
		usedReranker  bool
	)

	if mode == "hybrid" {
		embedModel, hasEmbed, err := s.models.DefaultEmbedding(ctx)
		if err != nil {
			degraded = true
			degradeReason = "读取 Embedding 模型失败，已降级为词法检索"
			mode = "lexical"
		} else if !hasEmbed {
			degraded = true
			degradeReason = "尚未配置默认 Embedding 模型，已降级为词法检索"
			mode = "lexical"
		} else {
			vecs, err := s.llmCli.Embed(ctx, embedModel.Endpoint, []string{query})
			if err != nil || len(vecs) == 0 || len(vecs[0]) == 0 {
				degraded = true
				degradeReason = "查询向量化失败，已降级为词法检索"
				mode = "lexical"
			} else {
				id := embedModel.ID
				embedModelID = &id
				candidates, err = s.queryHybrid(ctx, actorID, query, vecs[0], embedModel.ID, input)
				if err != nil {
					return SearchResult{}, err
				}
			}
		}
	}

	if mode == "lexical" {
		var err error
		candidates, err = s.queryLexical(ctx, actorID, query, input)
		if err != nil {
			return SearchResult{}, err
		}
	}

	// 若配置了默认 Rerank 模型且为混合检索模式，对 Top-20 候选执行精排。
	if mode == "hybrid" && len(candidates) > 0 {
		if rerankModel, hasRerank, err := s.models.DefaultRerank(ctx); err == nil && hasRerank {
			docs := make([]string, len(candidates))
			for i, c := range candidates {
				docs[i] = c.Content
			}
			if ranked, rErr := s.llmCli.Rerank(ctx, rerankModel.Endpoint, query, docs, len(candidates)); rErr == nil && len(ranked) > 0 {
				usedReranker = true
				for _, item := range ranked {
					if item.Index >= 0 && item.Index < len(candidates) {
						sc := item.Score
						candidates[item.Index].RerankScore = &sc
						candidates[item.Index].FinalScore = sc
					}
				}
			}
		}
	}

	now := time.Now()
	for i := range candidates {
		candidates[i].Snippet = BuildSnippet(candidates[i].Content, query, 180)
		candidates[i].StaleWarning = IsStale(candidates[i].DocStatus, candidates[i].DocNextReview, now)
		if !usedReranker {
			// 无 Rerank 时，使用语义与词法可读分值供阈值与展示。
			candidates[i].FinalScore = computeFallbackScore(candidates[i])
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].FinalScore != candidates[j].FinalScore {
			return candidates[i].FinalScore > candidates[j].FinalScore
		}
		return candidates[i].RRFScore > candidates[j].RRFScore
	})

	filtered := FilterCandidates(candidates, usedReranker, DefaultMinConfidence)
	filteredOut := len(candidates) - len(filtered)
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}

	hasStale := false
	for _, item := range filtered {
		if item.StaleWarning {
			hasStale = true
			break
		}
	}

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

func computeFallbackScore(c ChunkHit) float64 {
	if c.RRFScore > 0 {
		// 保留语义与词法直观最大值用于 UI 展示，避免 RRF 0.03 被误读为低置信度。
		best := math.Max(c.VecScore, math.Min(1.0, c.LexScore))
		if best > 0 {
			return best
		}
		return math.Min(1.0, c.RRFScore*30)
	}
	return math.Max(c.VecScore, math.Min(1.0, c.LexScore))
}

// FilterCandidates 执行置信度过滤；词法精确命中（TSV 或较高 Trigram）在无 Rerank 时予以保留。
func FilterCandidates(candidates []ChunkHit, usedReranker bool, minConfidence float64) []ChunkHit {
	out := make([]ChunkHit, 0, len(candidates))
	for _, c := range candidates {
		if usedReranker {
			if c.RerankScore != nil && *c.RerankScore >= minConfidence {
				out = append(out, c)
			}
			continue
		}
		if c.VecScore >= minConfidence || c.ExactTSVMatch || c.LexScore >= lexFallbackThreshold {
			out = append(out, c)
		}
	}
	return out
}

func (s *Service) queryHybrid(ctx context.Context, actorID uuid.UUID, query string, queryVec []float32, embedModelID uuid.UUID, input SearchInput) ([]ChunkHit, error) {
	dim := len(queryVec)
	useHalfVec := dim == 768 || dim == 1024 || dim == 1536

	var (
		distExpr string
		vecParam any
	)
	if useHalfVec {
		distExpr = fmt.Sprintf("embedding::halfvec(%d) <=> $3::halfvec(%d)", dim, dim)
		vecParam = pgvector.NewHalfVector(queryVec)
	} else {
		distExpr = "embedding <=> $3::vector"
		vecParam = pgvector.NewVector(queryVec)
	}

	var spaceIDs []uuid.UUID
	if len(input.SpaceIDs) > 0 {
		spaceIDs = input.SpaceIDs
	}
	var docTypes []string
	if len(input.DocTypes) > 0 {
		docTypes = input.DocTypes
	}
	var tags []string
	if len(input.Tags) > 0 {
		tags = input.Tags
	}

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

	rows, err := s.rt.Pool().Query(ctx, sql,
		actorID, query, vecParam, embedModelID,
		spaceIDs, input.PersonalOnly, input.DocumentID, docTypes, tags,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanHits(rows)
}

func (s *Service) queryLexical(ctx context.Context, actorID uuid.UUID, query string, input SearchInput) ([]ChunkHit, error) {
	var spaceIDs []uuid.UUID
	if len(input.SpaceIDs) > 0 {
		spaceIDs = input.SpaceIDs
	}
	var docTypes []string
	if len(input.DocTypes) > 0 {
		docTypes = input.DocTypes
	}
	var tags []string
	if len(input.Tags) > 0 {
		tags = input.Tags
	}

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

	rows, err := s.rt.Pool().Query(ctx, sql,
		actorID, query, spaceIDs, input.PersonalOnly, input.DocumentID, docTypes, tags,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanHits(rows)
}

type rowScanner interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}

func scanHits(rows rowScanner) ([]ChunkHit, error) {
	out := []ChunkHit{}
	for rows.Next() {
		var h ChunkHit
		if err := rows.Scan(
			&h.ChunkID, &h.DocumentID, &h.SpaceID, &h.SpaceSlug, &h.SpaceName,
			&h.Title, &h.Slug, &h.DocType, &h.DocStatus, &h.DocNextReview,
			&h.HeadingPath, &h.Content, &h.ChunkKind, &h.CodeLang,
			&h.VecScore, &h.LexScore, &h.RRFScore, &h.ExactTSVMatch,
		); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
