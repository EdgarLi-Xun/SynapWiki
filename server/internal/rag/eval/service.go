// Package eval 提供 RAG 检索评测用例的管理、纯逻辑指标评估（Hit@K、MRR、拒答准确率、通过率）
// 及对应的 HTTP 路由处理器。
package eval

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 评测业务哨兵错误定义。
var (
	// ErrNotFound 表示目标评测用例或关联空间不存在（或当前调用者无权访问该空间）。
	ErrNotFound = errors.New("eval case not found")
	// ErrInvalid 表示评测用例输入参数非法（如问题内容为空）。
	ErrInvalid = errors.New("invalid eval case")
)

// EvalCase 描述一条 RAG 检索评测用例。
type EvalCase struct {
	// ID 评测用例唯一标识（UUID）。
	ID uuid.UUID `json:"id"`
	// SpaceID 绑定的知识库空间标识；为 nil 表示全局通用用例。
	SpaceID *uuid.UUID `json:"space_id"`
	// Question 评测时提交给检索器的查询问题。
	Question string `json:"question"`
	// ExpectedDocIDs 期望命中的文档 UUID 列表（为空时不按文档 ID 判定）。
	ExpectedDocIDs []uuid.UUID `json:"expected_doc_ids"`
	// ExpectedKeywords 期望在命中结果文本中出现的关键词列表（大小写不敏感）。
	ExpectedKeywords []string `json:"expected_keywords"`
	// ExpectNoAnswer 是否期望检索拒答（true 表示无命中才算通过）。
	ExpectNoAnswer bool `json:"expect_no_answer"`
	// LastRunAt 最近一次执行该用例的时间戳（未执行过为 nil）。
	LastRunAt *time.Time `json:"last_run_at"`
	// LastResult 最近一次执行结果的 JSON 快照（为空时在 JSON 中省略）。
	LastResult json.RawMessage `json:"last_result,omitempty"`
	// CreatedAt 用例创建时间。
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt 用例最后更新时间。
	UpdatedAt time.Time `json:"updated_at"`
}

// CaseRunResult 描述单条用例的评测输出。
type CaseRunResult struct {
	// CaseID 对应评测用例的 UUID。
	CaseID uuid.UUID `json:"case_id"`
	// Question 执行时的查询问题文本。
	Question string `json:"question"`
	// Mode 实际执行的检索模式（如 hybrid 或 lexical）。
	Mode string `json:"mode"`
	// TopK 本次评测截断评估的候选结果上限数量。
	TopK int `json:"top_k"`
	// ExpectNoAnswer 用例是否期望拒答。
	ExpectNoAnswer bool `json:"expect_no_answer"`
	// IsNoAnswer 实际检索过滤后是否无任何命中（true 表示判定为拒答）。
	IsNoAnswer bool `json:"is_no_answer"`
	// MatchedRank 首个满足匹配条件的结果排名（从 1 开始；0 表示未命中）。
	MatchedRank int `json:"matched_rank"` // 0 表示未命中
	// ReciprocalRank 倒数排名指标（1/MatchedRank，未命中为 0）。
	ReciprocalRank float64 `json:"reciprocal_rank"`
	// FoundKeywords 在 TopK 命中文本中实际检出的期望关键词（按首次命中顺序去重）。
	FoundKeywords []string `json:"found_keywords"`
	// HitCount 参与评估的实际命中分块数量（不超过 TopK）。
	HitCount int `json:"hit_count"`
	// TopDocTitles 命中结果中最多前 3 个不重复的文档标题。
	TopDocTitles []string `json:"top_doc_titles"`
	// Passed 该条用例是否满足判定标准。
	Passed bool `json:"passed"`
}

// EvalSummary 汇总整批评测报告指标。
type EvalSummary struct {
	// Mode 本批评测使用的检索模式（hybrid 或 lexical）。
	Mode string `json:"mode"`
	// TopK 本批评测使用的 TopK 截断值。
	TopK int `json:"top_k"`
	// TotalCases 参与评测的用例总数。
	TotalCases int `json:"total_cases"`
	// PassedCases 通过判定标准的用例数。
	PassedCases int `json:"passed_cases"`
	// PassRate 总体通过率（0~1）。
	PassRate float64 `json:"pass_rate"`
	// HitAtK 需回答用例的 Hit@K 命中率（0~1）。
	HitAtK float64 `json:"hit_at_k"`
	// MRR 需回答用例的平均倒数排名（0~1）。
	MRR float64 `json:"mrr"`
	// NoAnswerAccuracy 期望拒答用例的拒答准确率（无拒答用例时记为 1）。
	NoAnswerAccuracy float64 `json:"no_answer_accuracy"`
	// Results 每条评测用例的详细运行结果切片。
	Results []CaseRunResult `json:"results"`
}

// EvaluateCase 纯逻辑评估单条检索结果是否满足期望文档、期望关键词或拒答条件。
func EvaluateCase(c EvalCase, hits []retriever.ChunkHit, mode string, topK int) CaseRunResult {
	// 非正数 TopK 回退为默认值 5。
	if topK <= 0 {
		topK = 5
	}
	// 仅保留前 topK 条命中结果参与评估。
	if len(hits) > topK {
		hits = hits[:topK]
	}
	// 初始化单条用例运行结果结构，确保切片字段不为 nil 以便 JSON 输出为 []。
	res := CaseRunResult{
		CaseID:         c.ID,
		Question:       c.Question,
		Mode:           mode,
		TopK:           topK,
		ExpectNoAnswer: c.ExpectNoAnswer,
		IsNoAnswer:     len(hits) == 0,
		FoundKeywords:  []string{},
		HitCount:       len(hits),
		TopDocTitles:   []string{},
	}
	// 用于对展示的文档标题去重。
	seenTitle := map[string]bool{}
	// 提取最多前 3 个不重复的非空文档标题。
	for _, h := range hits {
		if h.Title != "" && !seenTitle[h.Title] && len(res.TopDocTitles) < 3 {
			seenTitle[h.Title] = true
			res.TopDocTitles = append(res.TopDocTitles, h.Title)
		}
	}
	// 若用例期望拒答，则以实际是否无命中直接决定通过状态并提前返回。
	if c.ExpectNoAnswer {
		res.Passed = res.IsNoAnswer
		return res
	}
	// 构建期望文档 ID 集合以便 O(1) 查找。
	wantDocs := make(map[uuid.UUID]bool, len(c.ExpectedDocIDs))
	for _, id := range c.ExpectedDocIDs {
		wantDocs[id] = true
	}
	// 记录已检出的关键词，防止跨分块重复计入。
	kwSeen := map[string]bool{}
	// 按排名顺序逐个检查命中分块。
	for i, h := range hits {
		// 判断是否指定了期望文档且当前分块命中其中之一。
		docMatch := len(wantDocs) > 0 && wantDocs[h.DocumentID]
		// 合并标题、面包屑、正文与摘要并统一转小写，用于不区分大小写的关键词匹配。
		textLower := strings.ToLower(h.Title + "\n" + h.HeadingPath + "\n" + h.Content + "\n" + h.Snippet)
		// 标记当前分块是否命中至少一个期望关键词。
		kwHit := false
		// 逐个检查期望关键词是否出现在合并文本中。
		for _, kw := range c.ExpectedKeywords {
			// 去除关键词首尾空白，跳过空串。
			k := strings.TrimSpace(kw)
			if k == "" {
				continue
			}
			// 命中子串时标记 kwHit 并按原始去空白形态去重记录。
			if strings.Contains(textLower, strings.ToLower(k)) {
				kwHit = true
				if !kwSeen[k] {
					kwSeen[k] = true
					res.FoundKeywords = append(res.FoundKeywords, k)
				}
			}
		}
		// 记录首次命中的排名与倒数排名（有期望文档时优先看文档匹配，否则看关键词匹配）。
		if res.MatchedRank == 0 && (docMatch || (len(wantDocs) == 0 && kwHit)) {
			res.MatchedRank = i + 1
			res.ReciprocalRank = 1.0 / float64(i+1)
		}
	}
	// 无任何期望文档与关键词约束时，只要有命中即视为通过并按排名第 1 计分。
	if len(wantDocs) == 0 && len(c.ExpectedKeywords) == 0 {
		res.Passed = len(hits) > 0
		if res.Passed && res.MatchedRank == 0 {
			res.MatchedRank = 1
			res.ReciprocalRank = 1
		}
	} else if len(wantDocs) > 0 {
		// 指定了期望文档时，只要命中任一期望文档即通过。
		res.Passed = res.MatchedRank > 0
	} else {
		// 仅指定了期望关键词时，要求去重后的全部期望关键词均被检出。
		res.Passed = len(res.FoundKeywords) == len(cleanStrings(c.ExpectedKeywords))
	}
	// 返回单条用例的评估结果。
	return res
}

// AggregateSummary 汇总多条用例指标（Hit@K、MRR、NoAnswerAccuracy 与 PassRate）。
func AggregateSummary(mode string, topK int, results []CaseRunResult) EvalSummary {
	// 初始化汇总报告对象。
	sum := EvalSummary{
		Mode:       mode,
		TopK:       topK,
		TotalCases: len(results),
		Results:    results,
	}
	// 无用例结果时直接返回零值汇总，避免除零。
	if len(results) == 0 {
		return sum
	}
	// 分别统计需回答用例与期望拒答用例的数量及命中情况。
	var (
		ansCases, ansHits  int     // 需回答用例总数与命中数
		noAnsCases, noHits int     // 期望拒答用例总数与成功拒答数
		rrSum              float64 // 需回答用例的倒数排名累加值
	)
	// 遍历全部单条评测结果进行指标累计。
	for _, r := range results {
		// 统计总体通过用例数。
		if r.Passed {
			sum.PassedCases++
		}
		// 区分拒答类用例与正常检索类用例分别统计。
		if r.ExpectNoAnswer {
			noAnsCases++
			if r.IsNoAnswer {
				noHits++
			}
		} else {
			ansCases++
			// 仅对命中用例累加 Hit@K 计数与倒数排名。
			if r.MatchedRank > 0 {
				ansHits++
				rrSum += r.ReciprocalRank
			}
		}
	}
	// 计算总体通过率。
	sum.PassRate = float64(sum.PassedCases) / float64(sum.TotalCases)
	// 存在需回答用例时计算 Hit@K 与 MRR。
	if ansCases > 0 {
		sum.HitAtK = float64(ansHits) / float64(ansCases)
		sum.MRR = rrSum / float64(ansCases)
	}
	// 存在拒答用例时计算拒答准确率，否则按满分 1 记。
	if noAnsCases > 0 {
		sum.NoAnswerAccuracy = float64(noHits) / float64(noAnsCases)
	} else {
		sum.NoAnswerAccuracy = 1
	}
	// 返回汇总指标。
	return sum
}

// cleanStrings 对字符串切片执行去首尾空白、过滤空串及大小写不敏感去重，保留首次出现顺序。
func cleanStrings(xs []string) []string {
	// 初始化为非 nil 空切片以便数据库数组及 JSON 序列化为 []。
	out := []string{}
	// 使用小写键记录已出现的字符串。
	seen := map[string]bool{}
	// 遍历输入字符串逐一清洗。
	for _, raw := range xs {
		// 去除首尾空白。
		t := strings.TrimSpace(raw)
		// 忽略空字符串及大小写重复项。
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		// 标记小写形式已见并追加原始去空白文本。
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	// 返回清洗后的字符串切片。
	return out
}

// Service 管理 rag_eval_cases 并按调用者权限执行检索评测。
type Service struct {
	// rt 提供数据库连接池等运行时资源。
	rt *runtime.Runtime
	// spaces 用于校验调用者对目标知识库空间的访问权限。
	spaces *space.Service
	// retriever 用于执行实际的混合或词法检索。
	retriever *retriever.Service
}

// NewService 创建 RAG 评测服务实例。
func NewService(rt *runtime.Runtime, spaces *space.Service, ret *retriever.Service) *Service {
	// 组装运行时、空间服务与检索器依赖。
	return &Service{rt: rt, spaces: spaces, retriever: ret}
}

// List 查询调用者有权限访问的评测用例列表（按更新时间倒序，最多 200 条）。
func (s *Service) List(ctx context.Context, actor space.Actor, spaceID *uuid.UUID) ([]EvalCase, error) {
	// 首个 SQL 参数固定为当前操作者用户 ID，用于空间可见性过滤。
	args := []any{actor.ID}
	// 默认仅返回全局用例（space_id IS NULL）以及操作者可访问的个人或团队空间用例。
	where := `(c.space_id IS NULL OR c.space_id IN (
		SELECT sp.id FROM spaces sp
		LEFT JOIN space_members sm ON sm.space_id = sp.id AND sm.user_id = $1
		WHERE (sp.space_type = 'personal' AND sp.owner_id = $1)
		   OR (sp.space_type = 'team' AND (sm.user_id IS NOT NULL OR sp.visibility IN ('internal', 'public')))
	))`
	// 若指定了空间过滤条件，则同时包含该空间用例与全局用例。
	if spaceID != nil {
		args = append(args, *spaceID)
		where += ` AND (c.space_id = $2 OR c.space_id IS NULL)`
	}
	// 执行查询并按 updated_at 倒序限制返回最多 200 条记录。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT c.id, c.space_id, c.question, c.expected_doc_ids, c.expected_keywords,
		       c.expect_no_answer, c.last_run_at, c.last_result, c.created_at, c.updated_at
		FROM rag_eval_cases c
		WHERE `+where+`
		ORDER BY c.updated_at DESC
		LIMIT 200
	`, args...)
	// 查询失败时直接向上返回错误。
	if err != nil {
		return nil, err
	}
	// 确保函数返回时释放数据库游标连接。
	defer rows.Close()
	// 初始化为非 nil 空切片，保证无数据时序列化为 []。
	out := []EvalCase{}
	// 逐行扫描并收集评测用例记录。
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	// 返回结果列表及行迭代过程中可能产生的错误。
	return out, rows.Err()
}

// CaseInput 表示创建或更新 RAG 评测用例时的请求载荷。
type CaseInput struct {
	// SpaceID 关联的知识库空间 UUID（nil 表示全局用例）。
	SpaceID *uuid.UUID `json:"space_id"`
	// Question 评测查询问题（去空白后不能为空）。
	Question string `json:"question"`
	// ExpectedDocIDs 期望命中的文档 UUID 列表（nil 会归一化为空切片）。
	ExpectedDocIDs []uuid.UUID `json:"expected_doc_ids"`
	// ExpectedKeywords 期望命中的关键词列表（会自动清洗并去重）。
	ExpectedKeywords []string `json:"expected_keywords"`
	// ExpectNoAnswer 是否期望检索拒答（true 表示无命中为通过）。
	ExpectNoAnswer bool `json:"expect_no_answer"`
}

// Create 校验输入与空间权限后，向 rag_eval_cases 新增一条评测用例。
func (s *Service) Create(ctx context.Context, actor space.Actor, in CaseInput) (EvalCase, error) {
	// 去除问题首尾空白并校验非空。
	q := strings.TrimSpace(in.Question)
	if q == "" {
		return EvalCase{}, ErrInvalid
	}
	// 若绑定了具体空间，校验操作者对该空间的访问权限；无权或不存在时统一返回 ErrNotFound。
	if in.SpaceID != nil {
		if _, _, err := s.spaces.ResolveAccess(ctx, actor, *in.SpaceID); err != nil {
			return EvalCase{}, ErrNotFound
		}
	}
	// 将 nil 文档 ID 列表归一化为空切片，避免写入 SQL NULL。
	docIDs := in.ExpectedDocIDs
	if docIDs == nil {
		docIDs = []uuid.UUID{}
	}
	// 清洗并去重期望关键词列表。
	kws := cleanStrings(in.ExpectedKeywords)
	// 执行插入并返回完整的新建记录。
	row := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO rag_eval_cases (space_id, question, expected_doc_ids, expected_keywords, expect_no_answer, created_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, space_id, question, expected_doc_ids, expected_keywords, expect_no_answer, last_run_at, last_result, created_at, updated_at
	`, in.SpaceID, q, docIDs, kws, in.ExpectNoAnswer, actor.ID)
	// 扫描并返回插入后的 EvalCase。
	return scanCase(row)
}

// Update 校验输入与空间权限后，更新指定 ID 的评测用例并返回最新记录。
func (s *Service) Update(ctx context.Context, actor space.Actor, id uuid.UUID, in CaseInput) (EvalCase, error) {
	// 去除问题首尾空白并校验非空。
	q := strings.TrimSpace(in.Question)
	if q == "" {
		return EvalCase{}, ErrInvalid
	}
	// 若绑定了具体空间，校验操作者对该空间的访问权限。
	if in.SpaceID != nil {
		if _, _, err := s.spaces.ResolveAccess(ctx, actor, *in.SpaceID); err != nil {
			return EvalCase{}, ErrNotFound
		}
	}
	// 将 nil 文档 ID 列表归一化为空切片，避免写入 SQL NULL。
	docIDs := in.ExpectedDocIDs
	if docIDs == nil {
		docIDs = []uuid.UUID{}
	}
	// 清洗并去重期望关键词列表。
	kws := cleanStrings(in.ExpectedKeywords)
	// 执行更新并刷新 updated_at，同时返回更新后的记录。
	row := s.rt.Pool().QueryRow(ctx, `
		UPDATE rag_eval_cases
		SET space_id = $2, question = $3, expected_doc_ids = $4, expected_keywords = $5, expect_no_answer = $6, updated_at = now()
		WHERE id = $1
		RETURNING id, space_id, question, expected_doc_ids, expected_keywords, expect_no_answer, last_run_at, last_result, created_at, updated_at
	`, id, in.SpaceID, q, docIDs, kws, in.ExpectNoAnswer)
	// 扫描并返回更新后的 EvalCase（未命中行时会映射为 ErrNotFound）。
	return scanCase(row)
}

// Delete 按 ID 删除指定的 RAG 评测用例，未命中任何行时返回 ErrNotFound。
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	// 执行按主键删除 SQL。
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM rag_eval_cases WHERE id = $1`, id)
	if err != nil {
		return err
	}
	// 影响行数为 0 表示用例不存在。
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// 删除成功返回 nil。
	return nil
}

// Run 按指定检索模式与 TopK 批量执行可见范围内的评测用例，回写单条结果并返回汇总报告。
func (s *Service) Run(ctx context.Context, actor space.Actor, spaceID *uuid.UUID, mode string, topK int) (EvalSummary, error) {
	// 统一归一化检索模式，仅允许 lexical，其余均回退为 hybrid。
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "lexical" {
		mode = "hybrid"
	}
	// 将越界 TopK（小于 1 或大于 20）重置为默认值 5。
	if topK < 1 || topK > 20 {
		topK = 5
	}
	// 加载调用者可见且匹配 spaceID 条件的评测用例列表。
	cases, err := s.List(ctx, actor, spaceID)
	if err != nil {
		return EvalSummary{}, err
	}
	// 预分配每条用例运行结果切片。
	results := make([]CaseRunResult, 0, len(cases))
	// 顺序执行每条评测用例的检索与评估。
	for _, c := range cases {
		// 优先使用用例自身绑定的空间过滤；否则沿用本次运行的 spaceID 参数。
		var spaceFilter []uuid.UUID
		if c.SpaceID != nil {
			spaceFilter = []uuid.UUID{*c.SpaceID}
		} else if spaceID != nil {
			spaceFilter = []uuid.UUID{*spaceID}
		}
		// 以调用者身份执行检索（受 ACL 约束）。
		sr, err := s.retriever.Search(ctx, actor.ID, retriever.SearchInput{
			Query:    c.Question,
			SpaceIDs: spaceFilter,
			Mode:     mode,
			Limit:    topK,
		})
		// 任意一条检索失败时中止本批评测并返回错误。
		if err != nil {
			return EvalSummary{}, err
		}
		// 应用与问答一致的置信度过滤，准确度量拒答能力。
		kept := retriever.FilterCandidates(sr.Items, sr.Trace.UsedReranker, retriever.DefaultMinConfidence)
		// 对过滤后的候选结果执行纯逻辑指标判定。
		cr := EvaluateCase(c, kept, sr.Mode, topK)
		// 追加到本批结果集。
		results = append(results, cr)
		// 将单条运行结果序列化为 JSON 并尽最大努力回写数据库（忽略回写失败，避免中断整批报告）。
		if raw, mErr := json.Marshal(cr); mErr == nil {
			_, _ = s.rt.Pool().Exec(ctx, `
				UPDATE rag_eval_cases SET last_run_at = now(), last_result = $2 WHERE id = $1
			`, c.ID, raw)
		}
	}
	// 汇总整批评测指标并返回。
	return AggregateSummary(mode, topK, results), nil
}

// scanner 抽象 pgx.Row 与 pgx.Rows 共有的 Scan 方法，便于复用 scanCase。
type scanner interface {
	// Scan 将当前行各列按顺序扫描到目标指针参数中。
	Scan(dest ...any) error
}

// scanCase 将数据库行扫描为 EvalCase，并将 pgx.ErrNoRows 映射为 ErrNotFound。
func scanCase(row scanner) (EvalCase, error) {
	// 准备接收字段的结构体变量。
	var c EvalCase
	// 按 SELECT / RETURNING 列顺序执行扫描。
	err := row.Scan(
		&c.ID, &c.SpaceID, &c.Question, &c.ExpectedDocIDs, &c.ExpectedKeywords,
		&c.ExpectNoAnswer, &c.LastRunAt, &c.LastResult, &c.CreatedAt, &c.UpdatedAt,
	)
	// 未查询到行时返回业务级 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return EvalCase{}, ErrNotFound
	}
	// 将 nil 数组字段归一化为空切片，防止 JSON 输出 null。
	if c.ExpectedDocIDs == nil {
		c.ExpectedDocIDs = []uuid.UUID{}
	}
	if c.ExpectedKeywords == nil {
		c.ExpectedKeywords = []string{}
	}
	// 返回扫描结果与潜在错误。
	return c, err
}

// Handler 暴露 RAG 评测集管理与执行接口（仅管理员可写与运行）。
type Handler struct {
	// svc 提供评测用例 CRUD 与批量运行业务逻辑。
	svc *Service
	// audit 可选审计服务，用于记录创建与运行评测等操作审计日志。
	audit *audit.Service
}

// NewHandler 创建 RAG 评测 HTTP 处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// SetAudit 注入可选的审计服务依赖。
func (h *Handler) SetAudit(svc *audit.Service) { h.audit = svc }

// actorFrom 从 HTTP 请求上下文提取当前登录用户并构造空间访问 Actor。
func actorFrom(r *http.Request) space.Actor {
	// 从鉴权中间件写入的上下文中读取用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 返回携带用户 ID 与全局角色的 Actor。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// List 处理查询 RAG 评测用例列表的 HTTP 请求，支持可选 space_id 查询参数。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 可选解析查询参数中的 space_id。
	var spaceID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("space_id")); raw != "" {
		// 校验 space_id 是否为合法 UUID。
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
			return
		}
		spaceID = &id
	}
	// 调用服务层查询当前用户可见的评测用例。
	items, err := h.svc.List(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 及用例列表。
	httpx.Data(w, http.StatusOK, items)
}

// Create 处理新增 RAG 评测用例的 HTTP 请求并记录审计日志。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 解析 JSON 请求体为 CaseInput。
	var in CaseInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层创建评测用例。
	c, err := h.svc.Create(r.Context(), actorFrom(r), in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 写入创建评测用例的成功审计记录。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "rag_eval.create",
		ResourceType: "rag_eval_case",
		ResourceID:   c.ID.String(),
		ResourceName: c.Question,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "新增 RAG 评测用例",
	})
	// 返回 201 Created 及新建用例。
	httpx.Data(w, http.StatusCreated, c)
}

// Update 处理按路径参数 id 更新 RAG 评测用例的 HTTP 请求。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 解析并校验 URL 路径参数 id。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用例标识无效")
		return
	}
	// 解析 JSON 请求体为 CaseInput。
	var in CaseInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层更新评测用例。
	c, err := h.svc.Update(r.Context(), actorFrom(r), id, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 及更新后的用例。
	httpx.Data(w, http.StatusOK, c)
}

// Delete 处理按路径参数 id 删除 RAG 评测用例的 HTTP 请求。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 解析并校验 URL 路径参数 id。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用例标识无效")
		return
	}
	// 调用服务层删除评测用例。
	if err := h.svc.Delete(r.Context(), id); err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 及删除成功标记。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Run 处理触发 RAG 评测运行的 HTTP 请求，执行评测并记录汇总审计日志。
func (h *Handler) Run(w http.ResponseWriter, r *http.Request) {
	// 定义匿名请求体结构接收可选运行参数。
	var in struct {
		// SpaceID 限定本次评测的知识库空间 UUID（nil 表示不限定）。
		SpaceID *uuid.UUID `json:"space_id"`
		// Mode 期望使用的检索模式（lexical 或 hybrid）。
		Mode string `json:"mode"`
		// TopK 期望评估的 TopK 截断值（1~20，越界回退为 5）。
		TopK int `json:"top_k"`
	}
	// 允许请求体为空或省略部分字段，忽略解码错误并使用零值默认值。
	_ = json.NewDecoder(r.Body).Decode(&in)
	// 执行批量评测并获取汇总指标。
	summary, err := h.svc.Run(r.Context(), actorFrom(r), in.SpaceID, in.Mode, in.TopK)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 写入评测执行审计日志及核心指标快照。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "rag_eval.run",
		ResourceType: "rag_eval",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "执行 RAG 效果评测",
		Details: map[string]any{
			"mode":        summary.Mode,
			"total_cases": summary.TotalCases,
			"hit_at_k":    summary.HitAtK,
			"mrr":         summary.MRR,
		},
	})
	// 返回 200 OK 及评测汇总报告。
	httpx.Data(w, http.StatusOK, summary)
}

// writeErr 将评测业务错误映射为统一 HTTP 错误响应并记录未预期错误日志。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	// 按错误类型分派 HTTP 状态码与错误码。
	switch {
	case errors.Is(err, ErrNotFound):
		// 目标用例或空间不存在（或无权访问）返回 404。
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "评测用例或空间不存在")
	case errors.Is(err, ErrInvalid):
		// 请求参数非法（如问题为空）返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "问题内容不能为空")
	default:
		// 未预期错误记录结构化错误日志（附带 request_id），并返回脱敏的 500 响应。
		slog.Error("rag eval error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "RAG 评测操作失败")
	}
}
