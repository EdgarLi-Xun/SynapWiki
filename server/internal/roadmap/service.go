// Package roadmap 实现学习路线图领域模型、核心服务与 HTTP 处理器。
// 本文件负责路线图、阶段、学习节点、个人进度及学习打卡的增删改查、校验与权限控制。
package roadmap

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/inbox"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 路线图领域通用哨兵错误定义。
var (
	// ErrNotFound 表示路线图、阶段、节点、打卡记录不存在，或当前用户无权访问对应空间。
	ErrNotFound  = errors.New("roadmap item not found")
	// ErrForbidden 表示当前用户虽可见资源但缺少写权限，或非记录所有者。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 表示输入参数缺失、格式不合法或取值超出允许范围。
	ErrInvalid   = errors.New("invalid roadmap input")
)

// isValidDifficulty 校验节点难度取值是否属于受支持集合（required / advanced / project / source_code）。
func isValidDifficulty(v string) bool {
	// 仅允许必修、进阶、项目实战与源码阅读四类难度等级。
	return v == "required" || v == "advanced" || v == "project" || v == "source_code"
}

// isValidProgressStatus 校验节点学习进度状态是否合法（todo / learning / mastered / review）。
func isValidProgressStatus(v string) bool {
	// 仅允许未开始、学习中、已掌握与待复习四种状态。
	return v == "todo" || v == "learning" || v == "mastered" || v == "review"
}

// isValidVisibility 校验路线图可见性取值是否合法（空串表示未单独指定，否则须为空间可见性枚举之一）。
func isValidVisibility(v string) bool {
	// 空字符串允许沿用数据库空值语义；非空值须匹配 space 包定义的可见性常量。
	return v == "" || v == space.VisPrivate || v == space.VisInternal || v == space.VisLink || v == space.VisPublic
}

// RoadmapSummary 路线图列表接口返回摘要项。
type RoadmapSummary struct {
	// ID 为路线图唯一标识。
	ID           uuid.UUID `json:"id"`
	// SpaceID 为路线图所属空间标识。
	SpaceID      uuid.UUID `json:"space_id"`
	// OwnerID 为路线图创建者用户标识。
	OwnerID      uuid.UUID `json:"owner_id"`
	// Title 为路线图标题。
	Title        string    `json:"title"`
	// Description 为路线图简介，可为空指针表示未填写。
	Description  *string   `json:"description"`
	// Visibility 为路线图可见性覆盖值，为空指针表示未单独设置。
	Visibility   *string   `json:"visibility"`
	// DefaultView 为默认视图模式（创建时默认为 list）。
	DefaultView  string    `json:"default_view"`
	// IsTeamShared 标识是否作为团队共享路线图展示。
	IsTeamShared bool      `json:"is_team_shared"`
	// NodeCount 为路线图下的节点总数。
	NodeCount    int       `json:"node_count"`
	// MasteredCount 为当前请求用户已掌握（status='mastered'）的节点数。
	MasteredCount int      `json:"mastered_count"`
	// UpdatedAt 为路线图最近更新时间。
	UpdatedAt    time.Time `json:"updated_at"`
}

// StageView 路线图阶段视图及所含节点集合。
type StageView struct {
	// ID 为阶段唯一标识。
	ID             uuid.UUID  `json:"id"`
	// RoadmapID 为所属路线图标识。
	RoadmapID      uuid.UUID  `json:"roadmap_id"`
	// Title 为阶段标题。
	Title          string     `json:"title"`
	// Description 为阶段描述，可为空指针表示未填写。
	Description    *string    `json:"description"`
	// SortOrder 为阶段在路线图内的排序值，数值越小越靠前。
	SortOrder      int        `json:"sort_order"`
	// EstimatedHours 为阶段预计学时（单位：小时），为空指针表示未估算。
	EstimatedHours *float64   `json:"estimated_hours"`
	// Nodes 为归属该阶段的学习节点列表。
	Nodes          []NodeView `json:"nodes"`
}

// NodeView 学习节点视图及当前用户的学习进度与统计计数。
type NodeView struct {
	// ID 为节点唯一标识。
	ID                uuid.UUID       `json:"id"`
	// RoadmapID 为所属路线图标识。
	RoadmapID         uuid.UUID       `json:"roadmap_id"`
	// StageID 为所属阶段标识，为空指针表示未分组节点。
	StageID           *uuid.UUID      `json:"stage_id"`
	// Title 为节点标题。
	Title             string          `json:"title"`
	// GoalMd 为节点学习目标（Markdown），为空指针表示未填写。
	GoalMd            *string         `json:"goal_md"`
	// Difficulty 为节点难度等级（required / advanced / project / source_code）。
	Difficulty        string          `json:"difficulty"`
	// EstimatedHours 为节点预计学时（单位：小时），为空指针表示未估算。
	EstimatedHours    *float64        `json:"estimated_hours"`
	// SortOrder 为节点排序值，数值越小越靠前。
	SortOrder         int             `json:"sort_order"`
	// PrerequisiteIDs 为前置依赖节点 ID 列表，序列化前保证非 nil 空切片。
	PrerequisiteIDs   []uuid.UUID        `json:"prerequisite_ids"`
	// LinkedDocIDs 为节点关联的文档 ID 列表，序列化前保证非 nil 空切片。
	LinkedDocIDs      []uuid.UUID        `json:"linked_doc_ids"`
	// LinkedDocs 为关联文档的摘要信息列表，与当前用户可见权限匹配。
	LinkedDocs        []LinkedDocSummary `json:"linked_docs"`
	// ExternalResources 为外部学习资源原始 JSON 数组，缺失时兜底为 []。
	ExternalResources json.RawMessage    `json:"external_resources"`
	// ProgressStatus 为当前用户在该节点上的进度状态（默认 todo）。
	ProgressStatus    string             `json:"progress_status"`
	// SpentMinutes 为当前用户在该节点累计学习时长（单位：分钟）。
	SpentMinutes      int                `json:"spent_minutes"`
	// QuizCount 为当前用户可见的自测题数量（本人或 roadmap 共享）。
	QuizCount         int                `json:"quiz_count"`
	// NoteCount 为当前用户可见的节点笔记数量（本人或 roadmap 共享）。
	NoteCount         int                `json:"note_count"`
	// GraphPos 为流程图视图下节点的坐标配置原始 JSON，空时省略输出。
	GraphPos          json.RawMessage    `json:"graph_pos,omitempty"`
}

// RoadmapDetail 路线图详情聚合结构，包含阶段、未分组节点与汇总统计。
type RoadmapDetail struct {
	// ID 为路线图唯一标识。
	ID            uuid.UUID   `json:"id"`
	// SpaceID 为所属空间标识。
	SpaceID       uuid.UUID   `json:"space_id"`
	// OwnerID 为路线图创建者用户标识。
	OwnerID       uuid.UUID   `json:"owner_id"`
	// Title 为路线图标题。
	Title         string      `json:"title"`
	// Description 为路线图简介，可为空指针表示未填写。
	Description   *string     `json:"description"`
	// Visibility 为路线图可见性覆盖值，为空指针表示未单独设置。
	Visibility    *string     `json:"visibility"`
	// DefaultView 为路线图默认视图模式。
	DefaultView   string      `json:"default_view"`
	// IsTeamShared 标识是否为团队共享路线图。
	IsTeamShared  bool        `json:"is_team_shared"`
	// Stages 为按 sort_order 与 title 排序的阶段列表。
	Stages        []StageView `json:"stages"`
	// UnstagedNodes 为未关联阶段或所属阶段已失效的节点列表。
	UnstagedNodes []NodeView  `json:"unstaged_nodes"`
	// TotalNodes 为路线图节点总数。
	TotalNodes    int         `json:"total_nodes"`
	// MasteredNodes 为当前用户已掌握的节点总数。
	MasteredNodes int         `json:"mastered_nodes"`
	// NoteCount 为当前用户在该路线图下可见的笔记总数（本人或 roadmap 共享）。
	NoteCount     int         `json:"note_count"`
	// UpdatedAt 为路线图最近更新时间。
	UpdatedAt     time.Time   `json:"updated_at"`
}

// AssetCopier 抽象跨空间附件复制与 Markdown URL 重写能力，避免 roadmap 依赖 teamsync 包。
type AssetCopier interface {
	// CloneMarkdownAssets 将 Markdown 中引用的附件复制到目标空间并重写链接，返回新文本、复制数量、告警列表与错误。
	CloneMarkdownAssets(ctx context.Context, actor space.Actor, targetSpaceID uuid.UUID, md string) (string, int, []string, error)
}

// CheckinView 学习打卡日志返回视图。
type CheckinView struct {
	// ID 为打卡记录唯一标识。
	ID              uuid.UUID       `json:"id"`
	// UserID 为打卡用户标识。
	UserID          uuid.UUID       `json:"user_id"`
	// AuthorName 为打卡作者显示名（优先 display_name，否则回退 username），空时省略。
	AuthorName      string          `json:"author_name,omitempty"`
	// CanEdit 标识当前请求用户是否可编辑该条打卡（仅本人记录为 true）。
	CanEdit         bool            `json:"can_edit"`
	// RoadmapID 为关联路线图标识，为空指针表示未绑定路线图。
	RoadmapID       *uuid.UUID      `json:"roadmap_id"`
	// NodeID 为关联学习节点标识，为空指针表示未绑定节点。
	NodeID          *uuid.UUID      `json:"node_id"`
	// CheckinDate 为打卡日期字符串（YYYY-MM-DD 格式）。
	CheckinDate     string          `json:"checkin_date"`
	// DurationMinutes 为本次学习时长（单位：分钟，范围 0 至 1440）。
	DurationMinutes int             `json:"duration_minutes"`
	// ArtifactURLs 为学习产出链接列表原始 JSON 数组，缺失时兜底为 []。
	ArtifactURLs    json.RawMessage `json:"artifact_urls"`
	// ReflectionMd 为打卡复盘内容（Markdown）。
	ReflectionMd    string          `json:"reflection_md"`
	// PromotedDocID 为该打卡转存/晋升后生成的文档 ID，空时省略。
	PromotedDocID   *uuid.UUID      `json:"promoted_doc_id,omitempty"`
	// Visibility 为打卡可见性（private / roadmap）。
	Visibility      string          `json:"visibility"`
	// SourceChannel 为打卡来源渠道（web / pwa / cli / mcp / bot）。
	SourceChannel   string          `json:"source_channel"`
	// CreatedAt 为打卡记录创建时间。
	CreatedAt       time.Time       `json:"created_at"`
}

// Service 管理学习路线图、阶段、节点、个人进度、打卡及同包扩展能力。
type Service struct {
	// rt 提供底层数据库连接池等运行时依赖。
	rt     *runtime.Runtime
	// spaces 用于空间访问解析与写权限校验。
	spaces *space.Service
	// docs 由同包笔记模块注入，用于将路线图笔记同步到文档。
	docs   *doc.Service
	// inbox 由同包笔记模块注入，用于将路线图笔记同步到闪念收集箱。
	inbox  *inbox.Service
	// assets 为可选的跨空间附件复制器，用于同步时复制 Markdown 图片。
	assets AssetCopier
}

// SetAssetCopier 注入跨空间附件复制器，用于笔记同步到团队空间时复制图片。
func (s *Service) SetAssetCopier(copier AssetCopier) {
	// 保存附件复制器实现供后续笔记同步流程调用。
	s.assets = copier
}

// NewService 创建路线图服务实例。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	// 注入运行时依赖与空间权限服务，其余协作依赖按需由同包方法设置。
	return &Service{rt: rt, spaces: spaces}
}

// ListBySpace 查询指定空间下全部路线图摘要，并附带当前用户的节点掌握统计。
func (s *Service) ListBySpace(ctx context.Context, actor space.Actor, spaceID uuid.UUID) ([]RoadmapSummary, error) {
	// 校验当前用户对目标空间的读取权限，无权或不存在均统一返回 ErrNotFound。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, ErrNotFound
	}
	// 按更新时间倒序查询空间下路线图，并用相关子查询统计总节点数与当前用户已掌握节点数。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT r.id, r.space_id, r.owner_id, r.title, r.description, r.visibility,
		       r.default_view, r.is_team_shared, r.updated_at,
		       (SELECT COUNT(*) FROM roadmap_nodes n WHERE n.roadmap_id = r.id)::int,
		       (SELECT COUNT(*) FROM user_node_progress p WHERE p.roadmap_id = r.id AND p.user_id = $2 AND p.status = 'mastered')::int
		FROM roadmaps r
		WHERE r.space_id = $1
		ORDER BY r.updated_at DESC
	`, spaceID, actor.ID)
	// 查询失败时直接向上返回数据库错误。
	if err != nil {
		return nil, err
	}
	// 确保函数退出时释放结果集游标。
	defer rows.Close()

	// 初始化非 nil 空切片，保证无数据时序列化为 [] 而非 null。
	out := []RoadmapSummary{}
	// 逐行扫描路线图摘要记录。
	for rows.Next() {
		var item RoadmapSummary
		// 将查询列依次映射到 RoadmapSummary 字段。
		if err := rows.Scan(
			&item.ID, &item.SpaceID, &item.OwnerID, &item.Title, &item.Description,
			&item.Visibility, &item.DefaultView, &item.IsTeamShared, &item.UpdatedAt,
			&item.NodeCount, &item.MasteredCount,
		); err != nil {
			// 单行扫描失败立即终止并返回错误。
			return nil, err
		}
		// 追加当前摘要项到结果列表。
		out = append(out, item)
	}
	// 返回结果集与遍历过程中可能出现的游标错误。
	return out, rows.Err()
}

// Create 在指定空间内创建一条新的学习路线图，默认视图固定为 list。
func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, title, description, visibility string, isTeamShared bool) (RoadmapSummary, error) {
	// 解析空间信息与当前用户成员身份，无权或空间不存在返回 ErrNotFound。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return RoadmapSummary{}, ErrNotFound
	}
	// 校验当前用户对目标空间是否具备写权限。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return RoadmapSummary{}, ErrForbidden
	}
	// 去除标题首尾空白并校验标题非空且可见性枚举合法。
	t := strings.TrimSpace(title)
	if t == "" || !isValidVisibility(visibility) {
		return RoadmapSummary{}, ErrInvalid
	}
	// 将可选描述与可见性转换为指针，空值以 SQL NULL 入库。
	var descPtr, visPtr *string
	if d := strings.TrimSpace(description); d != "" {
		descPtr = &d
	}
	// 非空可见性字符串才写入指针覆盖值。
	if visibility != "" {
		visPtr = &visibility
	}
	// 插入新路线图并返回新建记录摘要。
	var item RoadmapSummary
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmaps (space_id, owner_id, title, description, visibility, default_view, is_team_shared)
		VALUES ($1, $2, $3, $4, $5, 'list', $6)
		RETURNING id, space_id, owner_id, title, description, visibility, default_view, is_team_shared, updated_at
	`, spaceID, actor.ID, t, descPtr, visPtr, isTeamShared).Scan(
		&item.ID, &item.SpaceID, &item.OwnerID, &item.Title, &item.Description,
		&item.Visibility, &item.DefaultView, &item.IsTeamShared, &item.UpdatedAt,
	)
	// 返回新建结果及数据库执行错误。
	return item, err
}

// GetDetail 获取路线图详情，聚合阶段、节点、当前用户进度、可见计数及关联文档摘要。
func (s *Service) GetDetail(ctx context.Context, actor space.Actor, roadmapID uuid.UUID) (RoadmapDetail, error) {
	// 查询路线图主表基础信息。
	var d RoadmapDetail
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, space_id, owner_id, title, description, visibility, default_view, is_team_shared, updated_at
		FROM roadmaps WHERE id = $1
	`, roadmapID).Scan(
		&d.ID, &d.SpaceID, &d.OwnerID, &d.Title, &d.Description,
		&d.Visibility, &d.DefaultView, &d.IsTeamShared, &d.UpdatedAt,
	)
	// 路线图不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return RoadmapDetail{}, ErrNotFound
	}
	// 其他数据库错误直接透传。
	if err != nil {
		return RoadmapDetail{}, err
	}
	// 校验当前用户是否具备所属空间的访问权限。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, d.SpaceID); err != nil {
		return RoadmapDetail{}, ErrNotFound
	}

	// 按 sort_order 与 title 顺序加载全部阶段定义。
	sRows, err := s.rt.Pool().Query(ctx, `
		SELECT id, roadmap_id, title, description, sort_order, estimated_hours::float8
		FROM roadmap_stages WHERE roadmap_id = $1 ORDER BY sort_order, title
	`, roadmapID)
	// 阶段查询失败直接返回错误。
	if err != nil {
		return RoadmapDetail{}, err
	}
	// 函数退出前关闭阶段游标。
	defer sRows.Close()
	// 初始化阶段切片与按阶段 ID 索引的指针映射，方便后续挂载节点。
	d.Stages = []StageView{}
	stageMap := map[uuid.UUID]*StageView{}
	// 逐行扫描阶段并初始化空节点切片。
	for sRows.Next() {
		var st StageView
		st.Nodes = []NodeView{}
		if err := sRows.Scan(&st.ID, &st.RoadmapID, &st.Title, &st.Description, &st.SortOrder, &st.EstimatedHours); err != nil {
			// 阶段行扫描失败立即返回错误。
			return RoadmapDetail{}, err
		}
		// 追加到阶段列表。
		d.Stages = append(d.Stages, st)
	}
	// 在切片扩容结束后统一构建指针映射，避免引用失效。
	for i := range d.Stages {
		stageMap[d.Stages[i].ID] = &d.Stages[i]
	}

	// 统计当前用户可见的路线图笔记总数（本人或 roadmap 共享）；查询失败时忽略并保留默认 0。
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*)::int FROM roadmap_notes
		WHERE roadmap_id = $1 AND (author_id = $2 OR visibility = 'roadmap')
	`, roadmapID, actor.ID).Scan(&d.NoteCount)

	// 加载全部节点及左连接的当前用户进度、可见自测题数与可见笔记数。
	nRows, err := s.rt.Pool().Query(ctx, `
		SELECT n.id, n.roadmap_id, n.stage_id, n.title, n.goal_md, n.difficulty,
		       n.estimated_hours::float8, n.sort_order, n.prerequisite_ids, n.linked_doc_ids,
		       n.external_resources, COALESCE(p.status, 'todo'), COALESCE(p.spent_minutes, 0),
		       (SELECT COUNT(*) FROM roadmap_node_quizzes q WHERE q.node_id = n.id AND (q.user_id = $2 OR q.visibility = 'roadmap'))::int,
		       (SELECT COUNT(*) FROM roadmap_notes rn WHERE rn.node_id = n.id AND (rn.author_id = $2 OR rn.visibility = 'roadmap'))::int,
		       n.graph_pos
		FROM roadmap_nodes n
		LEFT JOIN user_node_progress p ON p.node_id = n.id AND p.user_id = $2
		WHERE n.roadmap_id = $1
		ORDER BY n.sort_order, n.title
	`, roadmapID, actor.ID)
	// 节点查询失败直接返回错误。
	if err != nil {
		return RoadmapDetail{}, err
	}
	// 函数退出前关闭节点游标。
	defer nRows.Close()

	// 初始化未分组节点切片及关联文档 ID 去重收集容器。
	d.UnstagedNodes = []NodeView{}
	allLinkedIDs := []uuid.UUID{}
	seenLinked := map[uuid.UUID]bool{}
	// 逐行扫描节点并归一化数组字段、累计统计值、归类到对应阶段或未分组列表。
	for nRows.Next() {
		var nv NodeView
		if err := nRows.Scan(
			&nv.ID, &nv.RoadmapID, &nv.StageID, &nv.Title, &nv.GoalMd, &nv.Difficulty,
			&nv.EstimatedHours, &nv.SortOrder, &nv.PrerequisiteIDs, &nv.LinkedDocIDs,
			&nv.ExternalResources, &nv.ProgressStatus, &nv.SpentMinutes, &nv.QuizCount, &nv.NoteCount, &nv.GraphPos,
		); err != nil {
			// 节点行扫描失败立即返回错误。
			return RoadmapDetail{}, err
		}
		// 将可能为 nil 的前置节点 ID 切片归一化为空切片。
		if nv.PrerequisiteIDs == nil {
			nv.PrerequisiteIDs = []uuid.UUID{}
		}
		// 将可能为 nil 的关联文档 ID 切片归一化为空切片。
		if nv.LinkedDocIDs == nil {
			nv.LinkedDocIDs = []uuid.UUID{}
		}
		// 初始化关联文档摘要列表，后续按权限批量填充。
		nv.LinkedDocs = []LinkedDocSummary{}
		// 收集并去重本节点引用的全部关联文档 ID，便于一次性查询摘要。
		for _, lid := range nv.LinkedDocIDs {
			if !seenLinked[lid] {
				seenLinked[lid] = true
				allLinkedIDs = append(allLinkedIDs, lid)
			}
		}
		// 外部资源 JSON 为空时兜底为空数组字面量。
		if len(nv.ExternalResources) == 0 {
			nv.ExternalResources = json.RawMessage(`[]`)
		}
		// 累加总节点数；若当前用户已掌握则同时累加掌握数。
		d.TotalNodes++
		if nv.ProgressStatus == "mastered" {
			d.MasteredNodes++
		}
		// 若节点归属有效阶段则挂载到该阶段下并跳过未分组追加。
		if nv.StageID != nil {
			if st, ok := stageMap[*nv.StageID]; ok {
				st.Nodes = append(st.Nodes, nv)
				continue
			}
		}
		// 否则归入未分组节点列表。
		d.UnstagedNodes = append(d.UnstagedNodes, nv)
	}
	// 检查节点游标遍历是否出错。
	if err := nRows.Err(); err != nil {
		return RoadmapDetail{}, err
	}
	// 若存在关联文档引用，则批量查询可见文档摘要并回填到各节点。
	if len(allLinkedIDs) > 0 {
		// 加载失败时静默跳过，避免影响路线图主体详情返回。
		if docMap, lErr := s.loadLinkedDocSummaries(ctx, actor, allLinkedIDs); lErr == nil {
			// 定义本地填充闭包，按节点的 LinkedDocIDs 顺序追加命中的可见文档摘要。
			fill := func(nodes []NodeView) {
				for i := range nodes {
					for _, lid := range nodes[i].LinkedDocIDs {
						if summary, ok := docMap[lid]; ok {
							nodes[i].LinkedDocs = append(nodes[i].LinkedDocs, summary)
						}
					}
				}
			}
			// 为每个阶段下的节点回填关联文档摘要。
			for i := range d.Stages {
				fill(d.Stages[i].Nodes)
			}
			// 为未分组节点回填关联文档摘要。
			fill(d.UnstagedNodes)
		}
	}
	// 返回完整的路线图详情聚合结构。
	return d, nil
}

// Update 更新路线图的标题、描述与可见性（title 为 nil 或空串时保留原值，其余为 nil 时保留原值）。
func (s *Service) Update(ctx context.Context, actor space.Actor, roadmapID uuid.UUID, title, description, visibility *string) error {
	// 校验路线图存在且当前用户具备写权限。
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	// 若显式传入可见性指针则校验取值合法性。
	if visibility != nil && !isValidVisibility(*visibility) {
		return ErrInvalid
	}
	// 执行部分字段更新并刷新 updated_at 时间戳。
	_, err := s.rt.Pool().Exec(ctx, `
		UPDATE roadmaps
		SET title = COALESCE(NULLIF($2, ''), title),
		    description = COALESCE($3, description),
		    visibility = COALESCE($4, visibility),
		    updated_at = now()
		WHERE id = $1
	`, roadmapID, title, description, visibility)
	// 返回数据库更新错误。
	return err
}

// Delete 删除指定路线图（要求当前用户对所属空间具备写权限）。
func (s *Service) Delete(ctx context.Context, actor space.Actor, roadmapID uuid.UUID) error {
	// 校验路线图存在且当前用户具备写权限。
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	// 根据主键删除路线图记录。
	_, err := s.rt.Pool().Exec(ctx, `DELETE FROM roadmaps WHERE id = $1`, roadmapID)
	// 返回数据库删除错误。
	return err
}

// CreateStage 在指定路线图下新增学习阶段。
func (s *Service) CreateStage(ctx context.Context, actor space.Actor, roadmapID uuid.UUID, title, description string, sortOrder int, estHours *float64) (StageView, error) {
	// 校验路线图存在且当前用户具备写权限。
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return StageView{}, err
	}
	// 去除标题首尾空白并要求非空。
	t := strings.TrimSpace(title)
	if t == "" {
		return StageView{}, ErrInvalid
	}
	// 描述去除空白后为空则存为 SQL NULL。
	var descPtr *string
	if d := strings.TrimSpace(description); d != "" {
		descPtr = &d
	}
	// 初始化返回视图及空节点列表。
	var st StageView
	st.Nodes = []NodeView{}
	// 插入阶段记录并回读完整字段（预计学时转为 float8）。
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmap_stages (roadmap_id, title, description, sort_order, estimated_hours)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, roadmap_id, title, description, sort_order, estimated_hours::float8
	`, roadmapID, t, descPtr, sortOrder, estHours).Scan(&st.ID, &st.RoadmapID, &st.Title, &st.Description, &st.SortOrder, &st.EstimatedHours)
	// 返回新建阶段视图与可能的数据库错误。
	return st, err
}

// StagePatchInput 更新阶段属性的局部补丁输入（指针为 nil 表示保持原值）。
type StagePatchInput struct {
	// Title 为新的阶段标题，为空指针表示不修改。
	Title          *string  `json:"title"`
	// Description 为新的阶段描述，传入空串指针会清空为 NULL，为空指针表示不修改。
	Description    *string  `json:"description"`
	// SortOrder 为新的阶段排序值，为空指针表示不修改。
	SortOrder      *int     `json:"sort_order"`
	// EstimatedHours 为新的预计学时（单位：小时），为空指针表示不修改。
	EstimatedHours *float64 `json:"estimated_hours"`
}

// UpdateStage 按补丁字段局部更新指定路线图下的阶段属性。
func (s *Service) UpdateStage(ctx context.Context, actor space.Actor, roadmapID, stageID uuid.UUID, in StagePatchInput) (StageView, error) {
	// 校验路线图存在且当前用户具备写权限。
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return StageView{}, err
	}
	// 先查出当前阶段记录作为合并基准。
	var st StageView
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, roadmap_id, title, description, sort_order, estimated_hours::float8
		FROM roadmap_stages WHERE id = $1 AND roadmap_id = $2
	`, stageID, roadmapID).Scan(&st.ID, &st.RoadmapID, &st.Title, &st.Description, &st.SortOrder, &st.EstimatedHours)
	// 处理未找到与其他查询错误。
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StageView{}, ErrNotFound
		}
		return StageView{}, err
	}
	// 若传入标题补丁则去空白并校验非空后覆盖。
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" {
			return StageView{}, ErrInvalid
		}
		st.Title = t
	}
	// 若传入描述补丁则去空白；为空串时清空为 nil。
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if d == "" {
			st.Description = nil
		} else {
			st.Description = &d
		}
	}
	// 若传入排序值补丁则覆盖。
	if in.SortOrder != nil {
		st.SortOrder = *in.SortOrder
	}
	// 若传入预计学时补丁则覆盖。
	if in.EstimatedHours != nil {
		st.EstimatedHours = in.EstimatedHours
	}
	// 补齐空节点切片避免返回 null。
	st.Nodes = []NodeView{}
	// 将合并后的阶段字段写回数据库。
	_, err = s.rt.Pool().Exec(ctx, `
		UPDATE roadmap_stages
		SET title = $3, description = $4, sort_order = $5, estimated_hours = $6
		WHERE id = $1 AND roadmap_id = $2
	`, stageID, roadmapID, st.Title, st.Description, st.SortOrder, st.EstimatedHours)
	// 返回更新后的阶段视图与可能的数据库错误。
	return st, err
}

// DeleteStage 删除指定路线图下的某个学习阶段。
func (s *Service) DeleteStage(ctx context.Context, actor space.Actor, roadmapID, stageID uuid.UUID) error {
	// 校验路线图存在且当前用户具备写权限。
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	// 限定 roadmap_id 删除目标阶段，防止跨路线图误删。
	_, err := s.rt.Pool().Exec(ctx, `DELETE FROM roadmap_stages WHERE id = $1 AND roadmap_id = $2`, stageID, roadmapID)
	// 返回数据库删除错误。
	return err
}

// NodeInput 定义创建路线图学习节点的请求载荷。
type NodeInput struct {
	// StageID 所属阶段 ID，为空表示未分组节点。
	StageID *uuid.UUID `json:"stage_id"`
	// Title 节点标题（必填，去除首尾空白后不能为空）。
	Title string `json:"title"`
	// GoalMd 节点学习目标 Markdown 正文。
	GoalMd string `json:"goal_md"`
	// Difficulty 节点难度等级（为空默认 required）。
	Difficulty string `json:"difficulty"`
	// EstimatedHours 预计学习时长（小时，可为空）。
	EstimatedHours *float64 `json:"estimated_hours"`
	// SortOrder 同阶段内的排序权重，值越小越靠前。
	SortOrder int `json:"sort_order"`
	// PrerequisiteIDs 前置依赖节点 ID 列表。
	PrerequisiteIDs []uuid.UUID `json:"prerequisite_ids"`
	// LinkedDocIDs 关联的知识库文档 ID 列表。
	LinkedDocIDs []uuid.UUID `json:"linked_doc_ids"`
	// ExternalResources 外部学习资源 JSON 数组。
	ExternalResources json.RawMessage `json:"external_resources"`
}

// CreateNode 在指定路线图下创建新的学习节点。
func (s *Service) CreateNode(ctx context.Context, actor space.Actor, roadmapID uuid.UUID, in NodeInput) (NodeView, error) {
	// 校验路线图存在且当前用户具备写权限。
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return NodeView{}, err
	}
	// 去除标题首尾空白。
	t := strings.TrimSpace(in.Title)
	// 禁止创建空标题节点。
	if t == "" {
		return NodeView{}, ErrInvalid
	}
	// 去除难度字段首尾空白。
	diff := strings.TrimSpace(in.Difficulty)
	// 未传入难度时默认设为 required。
	if diff == "" {
		diff = "required"
	}
	// 校验难度值是否在允许集合内。
	if !isValidDifficulty(diff) {
		return NodeView{}, ErrInvalid
	}
	// 归一化前置节点 ID 切片避免写入 SQL NULL。
	if in.PrerequisiteIDs == nil {
		in.PrerequisiteIDs = []uuid.UUID{}
	}
	// 归一化关联文档 ID 切片避免写入 SQL NULL。
	if in.LinkedDocIDs == nil {
		in.LinkedDocIDs = []uuid.UUID{}
	}
	// 取出外部资源原始 JSON。
	extRes := in.ExternalResources
	// 未传入外部资源时默认为空数组。
	if len(extRes) == 0 {
		extRes = json.RawMessage(`[]`)
	}
	// 校验外部资源字段是否为合法 JSON。
	if !json.Valid(extRes) {
		return NodeView{}, ErrInvalid
	}
	// 准备可空的学习目标正文指针。
	var goalPtr *string
	// 仅在学习目标非空时写入字符串指针。
	if g := strings.TrimSpace(in.GoalMd); g != "" {
		goalPtr = &g
	}
	// 保存新插入节点返回视图。
	var nv NodeView
	// 插入节点记录并扫描返回字段。
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmap_nodes (
			roadmap_id, stage_id, title, goal_md, difficulty, estimated_hours,
			sort_order, prerequisite_ids, linked_doc_ids, external_resources
		)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		RETURNING id, roadmap_id, stage_id, title, goal_md, difficulty, estimated_hours::float8,
		          sort_order, prerequisite_ids, linked_doc_ids, external_resources
	`, roadmapID, in.StageID, t, goalPtr, diff, in.EstimatedHours, in.SortOrder, in.PrerequisiteIDs, in.LinkedDocIDs, extRes).Scan(
		&nv.ID, &nv.RoadmapID, &nv.StageID, &nv.Title, &nv.GoalMd, &nv.Difficulty,
		&nv.EstimatedHours, &nv.SortOrder, &nv.PrerequisiteIDs, &nv.LinkedDocIDs, &nv.ExternalResources,
	)
	// 新建节点的初始学习进度默认为 todo。
	nv.ProgressStatus = "todo"
	// 返回节点视图与可能的数据库错误。
	return nv, err
}

// NodePatchInput 更新节点属性（nil 表示保持不变）。
type NodePatchInput struct {
	// StageID 目标所属阶段 ID（nil 表示不修改）。
	StageID *uuid.UUID `json:"stage_id"`
	// ClearStageID 是否显式清空所属阶段（优先于 StageID）。
	ClearStageID bool `json:"clear_stage_id"`
	// Title 节点标题补丁（nil 表示不修改）。
	Title *string `json:"title"`
	// GoalMd 学习目标 Markdown 补丁（空串表示清空）。
	GoalMd *string `json:"goal_md"`
	// Difficulty 难度等级补丁（nil 表示不修改）。
	Difficulty *string `json:"difficulty"`
	// EstimatedHours 预计学习时长补丁（nil 表示不修改）。
	EstimatedHours *float64 `json:"estimated_hours"`
	// SortOrder 排序权重补丁（nil 表示不修改）。
	SortOrder *int `json:"sort_order"`
	// PrerequisiteIDs 前置依赖节点 ID 列表补丁。
	PrerequisiteIDs *[]uuid.UUID `json:"prerequisite_ids"`
	// LinkedDocIDs 关联文档 ID 列表补丁。
	LinkedDocIDs *[]uuid.UUID `json:"linked_doc_ids"`
	// ExternalResources 外部学习资源 JSON 数组补丁（空长度表示不修改）。
	ExternalResources json.RawMessage `json:"external_resources"`
}

// UpdateNode 按补丁字段局部更新路线图节点属性。
func (s *Service) UpdateNode(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID, in NodePatchInput) (NodeView, error) {
	// 校验路线图存在且当前用户具备写权限。
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return NodeView{}, err
	}
	// 读取现有节点快照用于合并补丁。
	var nv NodeView
	// 查询目标节点当前字段（限定 roadmap_id 防止越权）。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, roadmap_id, stage_id, title, goal_md, difficulty, estimated_hours::float8,
		       sort_order, prerequisite_ids, linked_doc_ids, external_resources, graph_pos
		FROM roadmap_nodes WHERE id = $1 AND roadmap_id = $2
	`, nodeID, roadmapID).Scan(
		&nv.ID, &nv.RoadmapID, &nv.StageID, &nv.Title, &nv.GoalMd, &nv.Difficulty,
		&nv.EstimatedHours, &nv.SortOrder, &nv.PrerequisiteIDs, &nv.LinkedDocIDs, &nv.ExternalResources, &nv.GraphPos,
	)
	// 处理节点不存在或其他查询错误。
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return NodeView{}, ErrNotFound
		}
		return NodeView{}, err
	}
	// 显式清空所属阶段时置 nil，否则在传入新阶段 ID 时覆盖。
	if in.ClearStageID {
		nv.StageID = nil
	} else if in.StageID != nil {
		nv.StageID = in.StageID
	}
	// 处理节点标题补丁并拒绝空白标题。
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" {
			return NodeView{}, ErrInvalid
		}
		nv.Title = t
	}
	// 处理学习目标补丁，空白字符串视为清空为 nil。
	if in.GoalMd != nil {
		g := strings.TrimSpace(*in.GoalMd)
		if g == "" {
			nv.GoalMd = nil
		} else {
			nv.GoalMd = &g
		}
	}
	// 处理难度补丁并校验枚举合法性。
	if in.Difficulty != nil {
		d := strings.TrimSpace(*in.Difficulty)
		if !isValidDifficulty(d) {
			return NodeView{}, ErrInvalid
		}
		nv.Difficulty = d
	}
	// 若传入预计学时补丁则覆盖。
	if in.EstimatedHours != nil {
		nv.EstimatedHours = in.EstimatedHours
	}
	// 若传入排序值补丁则覆盖。
	if in.SortOrder != nil {
		nv.SortOrder = *in.SortOrder
	}
	// 若传入前置依赖切片补丁则覆盖并归一化 nil。
	if in.PrerequisiteIDs != nil {
		nv.PrerequisiteIDs = *in.PrerequisiteIDs
		if nv.PrerequisiteIDs == nil {
			nv.PrerequisiteIDs = []uuid.UUID{}
		}
	}
	// 若传入关联文档切片补丁则覆盖并归一化 nil。
	if in.LinkedDocIDs != nil {
		nv.LinkedDocIDs = *in.LinkedDocIDs
		if nv.LinkedDocIDs == nil {
			nv.LinkedDocIDs = []uuid.UUID{}
		}
	}
	// 若传入外部资源 JSON 补丁则校验合法性后覆盖。
	if len(in.ExternalResources) > 0 {
		if !json.Valid(in.ExternalResources) {
			return NodeView{}, ErrInvalid
		}
		nv.ExternalResources = in.ExternalResources
	}
	// 兜底归一化历史空切片，避免写回 NULL。
	if nv.PrerequisiteIDs == nil {
		nv.PrerequisiteIDs = []uuid.UUID{}
	}
	// 兜底归一化历史关联文档空切片。
	if nv.LinkedDocIDs == nil {
		nv.LinkedDocIDs = []uuid.UUID{}
	}
	// 兜底归一化外部资源为空 JSON 数组。
	if len(nv.ExternalResources) == 0 {
		nv.ExternalResources = json.RawMessage(`[]`)
	}
	// 将合并后的节点属性持久化回数据库。
	_, err = s.rt.Pool().Exec(ctx, `
		UPDATE roadmap_nodes
		SET stage_id = $3, title = $4, goal_md = $5, difficulty = $6,
		    estimated_hours = $7, sort_order = $8, prerequisite_ids = $9,
		    linked_doc_ids = $10, external_resources = $11
		WHERE id = $1 AND roadmap_id = $2
	`, nodeID, roadmapID, nv.StageID, nv.Title, nv.GoalMd, nv.Difficulty, nv.EstimatedHours, nv.SortOrder, nv.PrerequisiteIDs, nv.LinkedDocIDs, nv.ExternalResources)
	// 返回更新后的节点视图与可能的数据库错误。
	return nv, err
}

// DeleteNode 删除指定路线图下的某个学习节点。
func (s *Service) DeleteNode(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID) error {
	// 校验路线图存在且当前用户具备写权限。
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	// 限定 roadmap_id 删除节点，防止跨路线图误删。
	_, err := s.rt.Pool().Exec(ctx, `DELETE FROM roadmap_nodes WHERE id = $1 AND roadmap_id = $2`, nodeID, roadmapID)
	// 返回数据库删除错误。
	return err
}

// SetProgress 设置当前用户对指定节点的学习进度，并同步维护间隔复习时间。
func (s *Service) SetProgress(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID, status string) error {
	// 校验学习状态取值合法性。
	if !isValidProgressStatus(status) {
		return ErrInvalid
	}
	// 查询路线图所属空间 ID。
	var spaceID uuid.UUID
	// 路线图不存在时统一返回 ErrNotFound。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM roadmaps WHERE id = $1`, roadmapID).Scan(&spaceID); err != nil {
		return ErrNotFound
	}
	// 校验当前用户至少具备该空间的读取权限。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return ErrNotFound
	}
	// Upsert 用户节点进度：标记 mastered 时安排次日复习，退回 todo 时清空复习时间。
	_, err := s.rt.Pool().Exec(ctx, `
		INSERT INTO user_node_progress (user_id, roadmap_id, node_id, status, next_review_at, updated_at)
		VALUES ($1, $2, $3, $4, CASE WHEN $4 = 'mastered' THEN now() + interval '1 day' ELSE NULL END, now())
		ON CONFLICT (user_id, node_id)
		DO UPDATE SET
			status = EXCLUDED.status,
			next_review_at = CASE
				WHEN EXCLUDED.status = 'mastered' AND user_node_progress.next_review_at IS NULL THEN now() + interval '1 day'
				WHEN EXCLUDED.status = 'todo' THEN NULL
				ELSE user_node_progress.next_review_at
			END,
			updated_at = now()
	`, actor.ID, roadmapID, nodeID, status)
	// 返回数据库写入错误。
	return err
}

// CheckinInput 定义新增学习打卡记录的请求载荷。
type CheckinInput struct {
	// RoadmapID 关联的路线图 ID（可见性为 roadmap 时必填）。
	RoadmapID *uuid.UUID `json:"roadmap_id"`
	// NodeID 关联的学习节点 ID（可选）。
	NodeID *uuid.UUID `json:"node_id"`
	// CheckinDate 打卡日期（YYYY-MM-DD，空串默认当天）。
	CheckinDate string `json:"checkin_date"`
	// DurationMinutes 学习时长（分钟，取值范围 0~1440）。
	DurationMinutes int `json:"duration_minutes"`
	// ArtifactURLs 学习产出链接 JSON 数组。
	ArtifactURLs json.RawMessage `json:"artifact_urls"`
	// ReflectionMd 学习复盘与心得 Markdown 正文。
	ReflectionMd string `json:"reflection_md"`
	// PromotedDocID 沉淀为知识库文档后的关联文档 ID（可选）。
	PromotedDocID *uuid.UUID `json:"promoted_doc_id,omitempty"`
	// Visibility 可见性（private:仅自己 / roadmap:路线图共享，默认 private）。
	Visibility string `json:"visibility"`
	// SourceChannel 打卡来源渠道（web / pwa / cli / mcp / bot，默认 web）。
	SourceChannel string `json:"source_channel"`
}

// ListCheckins 查询指定用户个人的学习打卡记录列表（兼容旧签名）。
func (s *Service) ListCheckins(ctx context.Context, userID uuid.UUID, roadmapID *uuid.UUID) ([]CheckinView, error) {
	// 委托给带作用域的查询方法并固定为 mine 模式。
	return s.ListCheckinsScoped(ctx, space.Actor{ID: userID}, roadmapID, "mine")
}

// ListCheckinsScoped 支持查询个人打卡（mine）或团队路线图共享打卡动态流（roadmap）。
func (s *Service) ListCheckinsScoped(ctx context.Context, actor space.Actor, roadmapID *uuid.UUID, scope string) ([]CheckinView, error) {
	// 构造基础查询 SQL 并联表取作者显示名。
	query := `
		SELECT c.id, c.user_id, COALESCE(u.display_name, u.username, ''),
		       c.roadmap_id, c.node_id, c.checkin_date::text, c.duration_minutes,
		       c.artifact_urls, c.reflection_md, c.promoted_doc_id, c.visibility,
		       c.source_channel, c.created_at
		FROM learning_checkins c
		LEFT JOIN users u ON u.id = c.user_id
		WHERE `
	// 保存动态 SQL 绑定参数。
	var args []any
	// 按作用域拼接过滤条件：roadmap 视图展示本人及可见性为 roadmap 的共享打卡。
	if strings.EqualFold(strings.TrimSpace(scope), "roadmap") {
		// roadmap 作用域必须指定路线图 ID。
		if roadmapID == nil {
			return nil, ErrInvalid
		}
		// 校验当前用户对该路线图具备读取权限。
		if _, err := s.requireReadableRoadmap(ctx, actor, *roadmapID); err != nil {
			return nil, err
		}
		// 仅返回本人记录或已对路线图共享的记录。
		query += `c.roadmap_id = $2 AND (c.user_id = $1 OR c.visibility = 'roadmap')`
		// 绑定当前用户 ID 与目标路线图 ID。
		args = []any{actor.ID, *roadmapID}
	} else {
		// mine 作用域仅返回当前用户本人记录。
		query += `c.user_id = $1`
		// 绑定当前用户 ID。
		args = []any{actor.ID}
		// 若指定路线图 ID 则追加筛选条件。
		if roadmapID != nil {
			query += ` AND c.roadmap_id = $2`
			args = append(args, *roadmapID)
		}
	}
	// 按打卡日期与创建时间倒序并限制最多 200 条。
	query += ` ORDER BY c.checkin_date DESC, c.created_at DESC LIMIT 200`

	// 执行查询并检查错误。
	rows, err := s.rt.Pool().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	// 函数退出时释放结果集游标。
	defer rows.Close()

	// 初始化空切片避免序列化为 null。
	out := []CheckinView{}
	// 逐行扫描打卡记录并填充视图字段。
	for rows.Next() {
		var c CheckinView
		// 扫描单行字段到结构体。
		if err := rows.Scan(
			&c.ID, &c.UserID, &c.AuthorName, &c.RoadmapID, &c.NodeID, &c.CheckinDate, &c.DurationMinutes,
			&c.ArtifactURLs, &c.ReflectionMd, &c.PromotedDocID, &c.Visibility, &c.SourceChannel, &c.CreatedAt,
		); err != nil {
			return nil, err
		}
		// 仅作者本人允许编辑或切换可见性。
		c.CanEdit = c.UserID == actor.ID
		// 历史空产出链接兜底为空 JSON 数组。
		if len(c.ArtifactURLs) == 0 {
			c.ArtifactURLs = json.RawMessage(`[]`)
		}
		// 追加至返回列表。
		out = append(out, c)
	}
	// 返回打卡列表及游标迭代错误。
	return out, rows.Err()
}

// CreateCheckin 校验并创建一条新的学习打卡记录。
func (s *Service) CreateCheckin(ctx context.Context, userID uuid.UUID, in CheckinInput) (CheckinView, error) {
	// 限制单次打卡学习时长在 0~1440 分钟（一天内）。
	if in.DurationMinutes < 0 || in.DurationMinutes > 1440 {
		return CheckinView{}, ErrInvalid
	}
	// 去除可见性字段首尾空白。
	vis := strings.TrimSpace(in.Visibility)
	// 未传入可见性时默认私密（private）。
	if vis == "" {
		vis = "private"
	}
	// 校验可见性取值是否合法。
	if !isValidNoteVisibility(vis) {
		return CheckinView{}, ErrInvalid
	}
	// 路线图共享打卡必须绑定路线图且具备写权限。
	if vis == "roadmap" {
		if in.RoadmapID == nil {
			return CheckinView{}, ErrInvalid
		}
		if _, err := s.requireWritableRoadmap(ctx, space.Actor{ID: userID}, *in.RoadmapID); err != nil {
			return CheckinView{}, err
		}
	}
	// 去除打卡日期首尾空白。
	dateStr := strings.TrimSpace(in.CheckinDate)
	// 未传入日期时默认使用服务端当天日期。
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}
	// 校验打卡日期格式严格符合 YYYY-MM-DD。
	if _, err := time.Parse("2006-01-02", dateStr); err != nil {
		return CheckinView{}, ErrInvalid
	}
	// 去除来源渠道首尾空白。
	channel := strings.TrimSpace(in.SourceChannel)
	// 未传入渠道时默认标记为 web。
	if channel == "" {
		channel = "web"
	}
	// 非白名单渠道值统一回退为 web。
	if channel != "web" && channel != "pwa" && channel != "cli" && channel != "mcp" && channel != "bot" {
		channel = "web"
	}
	// 取出产出链接原始 JSON。
	urls := in.ArtifactURLs
	// 未传入产出链接时默认为空数组。
	if len(urls) == 0 {
		urls = json.RawMessage(`[]`)
	}
	// 校验产出链接字段为合法 JSON。
	if !json.Valid(urls) {
		return CheckinView{}, ErrInvalid
	}
	// 保存新插入的打卡视图。
	var c CheckinView
	// 插入打卡记录并扫描返回字段。
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO learning_checkins (
			user_id, roadmap_id, node_id, checkin_date, duration_minutes,
			artifact_urls, reflection_md, visibility, source_channel
		)
		VALUES ($1,$2,$3,$4::date,$5,$6,$7,$8,$9)
		RETURNING id, user_id, roadmap_id, node_id, checkin_date::text, duration_minutes,
		          artifact_urls, reflection_md, promoted_doc_id, visibility, source_channel, created_at
	`, userID, in.RoadmapID, in.NodeID, dateStr, in.DurationMinutes, urls, in.ReflectionMd, vis, channel).Scan(
		&c.ID, &c.UserID, &c.RoadmapID, &c.NodeID, &c.CheckinDate, &c.DurationMinutes,
		&c.ArtifactURLs, &c.ReflectionMd, &c.PromotedDocID, &c.Visibility, &c.SourceChannel, &c.CreatedAt,
	)
	// 新建者恒为记录作者，标记可编辑。
	c.CanEdit = true
	// 返回新建打卡记录与可能的数据库错误。
	return c, err
}

// UpdateCheckinVisibility 切换本人打卡记录在所属路线图中的可见性（private / roadmap）。
func (s *Service) UpdateCheckinVisibility(ctx context.Context, actor space.Actor, checkinID uuid.UUID, visibility string) (CheckinView, error) {
	// 去除可见性首尾空白并校验取值合法性。
	vis := strings.TrimSpace(visibility)
	if !isValidNoteVisibility(vis) {
		return CheckinView{}, ErrInvalid
	}
	// 查询目标打卡的所属用户与关联路线图。
	var ownerID uuid.UUID
	var roadmapID *uuid.UUID
	// 读取归属信息用于权限校验。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT user_id, roadmap_id FROM learning_checkins WHERE id = $1
	`, checkinID).Scan(&ownerID, &roadmapID)
	// 记录不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return CheckinView{}, ErrNotFound
	}
	// 返回其他查询错误。
	if err != nil {
		return CheckinView{}, err
	}
	// 禁止非作者修改他人打卡可见性。
	if ownerID != actor.ID {
		return CheckinView{}, ErrForbidden
	}
	// 切换为路线图共享时要求已关联路线图且具备写权限。
	if vis == "roadmap" {
		if roadmapID == nil {
			return CheckinView{}, ErrInvalid
		}
		if _, err := s.requireWritableRoadmap(ctx, actor, *roadmapID); err != nil {
			return CheckinView{}, err
		}
	}
	// 更新可见性并扫描返回最新记录。
	var c CheckinView
	// 限定 user_id 更新以强化归属保护。
	err = s.rt.Pool().QueryRow(ctx, `
		UPDATE learning_checkins SET visibility = $2
		WHERE id = $1 AND user_id = $3
		RETURNING id, user_id, roadmap_id, node_id, checkin_date::text, duration_minutes,
		          artifact_urls, reflection_md, promoted_doc_id, visibility, source_channel, created_at
	`, checkinID, vis, actor.ID).Scan(
		&c.ID, &c.UserID, &c.RoadmapID, &c.NodeID, &c.CheckinDate, &c.DurationMinutes,
		&c.ArtifactURLs, &c.ReflectionMd, &c.PromotedDocID, &c.Visibility, &c.SourceChannel, &c.CreatedAt,
	)
	// 操作人即作者本人，标记可编辑。
	c.CanEdit = true
	// 返回更新后的打卡视图与可能的数据库错误。
	return c, err
}

// requireWritableRoadmap 校验路线图存在且当前用户对其所属空间拥有写权限，返回所属空间 ID。
func (s *Service) requireWritableRoadmap(ctx context.Context, actor space.Actor, roadmapID uuid.UUID) (uuid.UUID, error) {
	// 查询路线图所属空间 ID。
	var spaceID uuid.UUID
	// 读取空间标识。
	err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM roadmaps WHERE id = $1`, roadmapID).Scan(&spaceID)
	// 路线图不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	// 返回其他数据库错误。
	if err != nil {
		return uuid.Nil, err
	}
	// 解析当前用户对该空间的访问身份与成员角色。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	// 无读取权限时隐藏存在性统一返回 ErrNotFound。
	if err != nil {
		return uuid.Nil, ErrNotFound
	}
	// 校验当前用户是否具备空间写权限。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return uuid.Nil, ErrForbidden
	}
	// 校验通过，返回路线图所属空间 ID。
	return spaceID, nil
}
