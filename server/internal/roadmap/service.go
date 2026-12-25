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

var (
	ErrNotFound  = errors.New("roadmap item not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid roadmap input")
)

func isValidDifficulty(v string) bool {
	return v == "required" || v == "advanced" || v == "project" || v == "source_code"
}

func isValidProgressStatus(v string) bool {
	return v == "todo" || v == "learning" || v == "mastered" || v == "review"
}

func isValidVisibility(v string) bool {
	return v == "" || v == space.VisPrivate || v == space.VisInternal || v == space.VisLink || v == space.VisPublic
}

// RoadmapSummary 列表返回项。
type RoadmapSummary struct {
	ID           uuid.UUID `json:"id"`
	SpaceID      uuid.UUID `json:"space_id"`
	OwnerID      uuid.UUID `json:"owner_id"`
	Title        string    `json:"title"`
	Description  *string   `json:"description"`
	Visibility   *string   `json:"visibility"`
	DefaultView  string    `json:"default_view"`
	IsTeamShared bool      `json:"is_team_shared"`
	NodeCount    int       `json:"node_count"`
	MasteredCount int      `json:"mastered_count"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// StageView 阶段视图。
type StageView struct {
	ID             uuid.UUID  `json:"id"`
	RoadmapID      uuid.UUID  `json:"roadmap_id"`
	Title          string     `json:"title"`
	Description    *string    `json:"description"`
	SortOrder      int        `json:"sort_order"`
	EstimatedHours *float64   `json:"estimated_hours"`
	Nodes          []NodeView `json:"nodes"`
}

// NodeView 学习节点及当前用户进度。
type NodeView struct {
	ID                uuid.UUID       `json:"id"`
	RoadmapID         uuid.UUID       `json:"roadmap_id"`
	StageID           *uuid.UUID      `json:"stage_id"`
	Title             string          `json:"title"`
	GoalMd            *string         `json:"goal_md"`
	Difficulty        string          `json:"difficulty"`
	EstimatedHours    *float64        `json:"estimated_hours"`
	SortOrder         int             `json:"sort_order"`
	PrerequisiteIDs   []uuid.UUID        `json:"prerequisite_ids"`
	LinkedDocIDs      []uuid.UUID        `json:"linked_doc_ids"`
	LinkedDocs        []LinkedDocSummary `json:"linked_docs"`
	ExternalResources json.RawMessage    `json:"external_resources"`
	ProgressStatus    string             `json:"progress_status"`
	SpentMinutes      int                `json:"spent_minutes"`
	QuizCount         int                `json:"quiz_count"`
	NoteCount         int                `json:"note_count"`
	GraphPos          json.RawMessage    `json:"graph_pos,omitempty"`
}

// RoadmapDetail 聚合结构。
type RoadmapDetail struct {
	ID            uuid.UUID   `json:"id"`
	SpaceID       uuid.UUID   `json:"space_id"`
	OwnerID       uuid.UUID   `json:"owner_id"`
	Title         string      `json:"title"`
	Description   *string     `json:"description"`
	Visibility    *string     `json:"visibility"`
	DefaultView   string      `json:"default_view"`
	IsTeamShared  bool        `json:"is_team_shared"`
	Stages        []StageView `json:"stages"`
	UnstagedNodes []NodeView  `json:"unstaged_nodes"`
	TotalNodes    int         `json:"total_nodes"`
	MasteredNodes int         `json:"mastered_nodes"`
	NoteCount     int         `json:"note_count"`
	UpdatedAt     time.Time   `json:"updated_at"`
}

// AssetCopier 抽象跨空间附件复制与 Markdown URL 重写能力，避免 roadmap 依赖 teamsync 包。
type AssetCopier interface {
	CloneMarkdownAssets(ctx context.Context, actor space.Actor, targetSpaceID uuid.UUID, md string) (string, int, []string, error)
}

// CheckinView 打卡日志。
type CheckinView struct {
	ID              uuid.UUID       `json:"id"`
	UserID          uuid.UUID       `json:"user_id"`
	AuthorName      string          `json:"author_name,omitempty"`
	CanEdit         bool            `json:"can_edit"`
	RoadmapID       *uuid.UUID      `json:"roadmap_id"`
	NodeID          *uuid.UUID      `json:"node_id"`
	CheckinDate     string          `json:"checkin_date"`
	DurationMinutes int             `json:"duration_minutes"`
	ArtifactURLs    json.RawMessage `json:"artifact_urls"`
	ReflectionMd    string          `json:"reflection_md"`
	PromotedDocID   *uuid.UUID      `json:"promoted_doc_id,omitempty"`
	Visibility      string          `json:"visibility"`
	SourceChannel   string          `json:"source_channel"`
	CreatedAt       time.Time       `json:"created_at"`
}

// Service 管理学习路线图、节点进度与打卡。
type Service struct {
	rt     *runtime.Runtime
	spaces *space.Service
	docs   *doc.Service
	inbox  *inbox.Service
	assets AssetCopier
}

// SetAssetCopier 注入跨空间附件复制器，用于笔记同步到团队空间时复制图片。
func (s *Service) SetAssetCopier(copier AssetCopier) {
	s.assets = copier
}

// NewService 创建路线图服务。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	return &Service{rt: rt, spaces: spaces}
}

func (s *Service) ListBySpace(ctx context.Context, actor space.Actor, spaceID uuid.UUID) ([]RoadmapSummary, error) {
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, ErrNotFound
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT r.id, r.space_id, r.owner_id, r.title, r.description, r.visibility,
		       r.default_view, r.is_team_shared, r.updated_at,
		       (SELECT COUNT(*) FROM roadmap_nodes n WHERE n.roadmap_id = r.id)::int,
		       (SELECT COUNT(*) FROM user_node_progress p WHERE p.roadmap_id = r.id AND p.user_id = $2 AND p.status = 'mastered')::int
		FROM roadmaps r
		WHERE r.space_id = $1
		ORDER BY r.updated_at DESC
	`, spaceID, actor.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []RoadmapSummary{}
	for rows.Next() {
		var item RoadmapSummary
		if err := rows.Scan(
			&item.ID, &item.SpaceID, &item.OwnerID, &item.Title, &item.Description,
			&item.Visibility, &item.DefaultView, &item.IsTeamShared, &item.UpdatedAt,
			&item.NodeCount, &item.MasteredCount,
		); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, title, description, visibility string, isTeamShared bool) (RoadmapSummary, error) {
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return RoadmapSummary{}, ErrNotFound
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return RoadmapSummary{}, ErrForbidden
	}
	t := strings.TrimSpace(title)
	if t == "" || !isValidVisibility(visibility) {
		return RoadmapSummary{}, ErrInvalid
	}
	var descPtr, visPtr *string
	if d := strings.TrimSpace(description); d != "" {
		descPtr = &d
	}
	if visibility != "" {
		visPtr = &visibility
	}
	var item RoadmapSummary
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmaps (space_id, owner_id, title, description, visibility, default_view, is_team_shared)
		VALUES ($1, $2, $3, $4, $5, 'list', $6)
		RETURNING id, space_id, owner_id, title, description, visibility, default_view, is_team_shared, updated_at
	`, spaceID, actor.ID, t, descPtr, visPtr, isTeamShared).Scan(
		&item.ID, &item.SpaceID, &item.OwnerID, &item.Title, &item.Description,
		&item.Visibility, &item.DefaultView, &item.IsTeamShared, &item.UpdatedAt,
	)
	return item, err
}

func (s *Service) GetDetail(ctx context.Context, actor space.Actor, roadmapID uuid.UUID) (RoadmapDetail, error) {
	var d RoadmapDetail
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, space_id, owner_id, title, description, visibility, default_view, is_team_shared, updated_at
		FROM roadmaps WHERE id = $1
	`, roadmapID).Scan(
		&d.ID, &d.SpaceID, &d.OwnerID, &d.Title, &d.Description,
		&d.Visibility, &d.DefaultView, &d.IsTeamShared, &d.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return RoadmapDetail{}, ErrNotFound
	}
	if err != nil {
		return RoadmapDetail{}, err
	}
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, d.SpaceID); err != nil {
		return RoadmapDetail{}, ErrNotFound
	}

	sRows, err := s.rt.Pool().Query(ctx, `
		SELECT id, roadmap_id, title, description, sort_order, estimated_hours::float8
		FROM roadmap_stages WHERE roadmap_id = $1 ORDER BY sort_order, title
	`, roadmapID)
	if err != nil {
		return RoadmapDetail{}, err
	}
	defer sRows.Close()
	d.Stages = []StageView{}
	stageMap := map[uuid.UUID]*StageView{}
	for sRows.Next() {
		var st StageView
		st.Nodes = []NodeView{}
		if err := sRows.Scan(&st.ID, &st.RoadmapID, &st.Title, &st.Description, &st.SortOrder, &st.EstimatedHours); err != nil {
			return RoadmapDetail{}, err
		}
		d.Stages = append(d.Stages, st)
	}
	for i := range d.Stages {
		stageMap[d.Stages[i].ID] = &d.Stages[i]
	}

	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*)::int FROM roadmap_notes
		WHERE roadmap_id = $1 AND (author_id = $2 OR visibility = 'roadmap')
	`, roadmapID, actor.ID).Scan(&d.NoteCount)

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
	if err != nil {
		return RoadmapDetail{}, err
	}
	defer nRows.Close()

	d.UnstagedNodes = []NodeView{}
	allLinkedIDs := []uuid.UUID{}
	seenLinked := map[uuid.UUID]bool{}
	for nRows.Next() {
		var nv NodeView
		if err := nRows.Scan(
			&nv.ID, &nv.RoadmapID, &nv.StageID, &nv.Title, &nv.GoalMd, &nv.Difficulty,
			&nv.EstimatedHours, &nv.SortOrder, &nv.PrerequisiteIDs, &nv.LinkedDocIDs,
			&nv.ExternalResources, &nv.ProgressStatus, &nv.SpentMinutes, &nv.QuizCount, &nv.NoteCount, &nv.GraphPos,
		); err != nil {
			return RoadmapDetail{}, err
		}
		if nv.PrerequisiteIDs == nil {
			nv.PrerequisiteIDs = []uuid.UUID{}
		}
		if nv.LinkedDocIDs == nil {
			nv.LinkedDocIDs = []uuid.UUID{}
		}
		nv.LinkedDocs = []LinkedDocSummary{}
		for _, lid := range nv.LinkedDocIDs {
			if !seenLinked[lid] {
				seenLinked[lid] = true
				allLinkedIDs = append(allLinkedIDs, lid)
			}
		}
		if len(nv.ExternalResources) == 0 {
			nv.ExternalResources = json.RawMessage(`[]`)
		}
		d.TotalNodes++
		if nv.ProgressStatus == "mastered" {
			d.MasteredNodes++
		}
		if nv.StageID != nil {
			if st, ok := stageMap[*nv.StageID]; ok {
				st.Nodes = append(st.Nodes, nv)
				continue
			}
		}
		d.UnstagedNodes = append(d.UnstagedNodes, nv)
	}
	if err := nRows.Err(); err != nil {
		return RoadmapDetail{}, err
	}
	if len(allLinkedIDs) > 0 {
		if docMap, lErr := s.loadLinkedDocSummaries(ctx, actor, allLinkedIDs); lErr == nil {
			fill := func(nodes []NodeView) {
				for i := range nodes {
					for _, lid := range nodes[i].LinkedDocIDs {
						if summary, ok := docMap[lid]; ok {
							nodes[i].LinkedDocs = append(nodes[i].LinkedDocs, summary)
						}
					}
				}
			}
			for i := range d.Stages {
				fill(d.Stages[i].Nodes)
			}
			fill(d.UnstagedNodes)
		}
	}
	return d, nil
}

func (s *Service) Update(ctx context.Context, actor space.Actor, roadmapID uuid.UUID, title, description, visibility *string) error {
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	if visibility != nil && !isValidVisibility(*visibility) {
		return ErrInvalid
	}
	_, err := s.rt.Pool().Exec(ctx, `
		UPDATE roadmaps
		SET title = COALESCE(NULLIF($2, ''), title),
		    description = COALESCE($3, description),
		    visibility = COALESCE($4, visibility),
		    updated_at = now()
		WHERE id = $1
	`, roadmapID, title, description, visibility)
	return err
}

func (s *Service) Delete(ctx context.Context, actor space.Actor, roadmapID uuid.UUID) error {
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	_, err := s.rt.Pool().Exec(ctx, `DELETE FROM roadmaps WHERE id = $1`, roadmapID)
	return err
}

func (s *Service) CreateStage(ctx context.Context, actor space.Actor, roadmapID uuid.UUID, title, description string, sortOrder int, estHours *float64) (StageView, error) {
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return StageView{}, err
	}
	t := strings.TrimSpace(title)
	if t == "" {
		return StageView{}, ErrInvalid
	}
	var descPtr *string
	if d := strings.TrimSpace(description); d != "" {
		descPtr = &d
	}
	var st StageView
	st.Nodes = []NodeView{}
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmap_stages (roadmap_id, title, description, sort_order, estimated_hours)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, roadmap_id, title, description, sort_order, estimated_hours::float8
	`, roadmapID, t, descPtr, sortOrder, estHours).Scan(&st.ID, &st.RoadmapID, &st.Title, &st.Description, &st.SortOrder, &st.EstimatedHours)
	return st, err
}

func (s *Service) DeleteStage(ctx context.Context, actor space.Actor, roadmapID, stageID uuid.UUID) error {
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	_, err := s.rt.Pool().Exec(ctx, `DELETE FROM roadmap_stages WHERE id = $1 AND roadmap_id = $2`, stageID, roadmapID)
	return err
}

type NodeInput struct {
	StageID           *uuid.UUID      `json:"stage_id"`
	Title             string          `json:"title"`
	GoalMd            string          `json:"goal_md"`
	Difficulty        string          `json:"difficulty"`
	EstimatedHours    *float64        `json:"estimated_hours"`
	SortOrder         int             `json:"sort_order"`
	PrerequisiteIDs   []uuid.UUID     `json:"prerequisite_ids"`
	LinkedDocIDs      []uuid.UUID     `json:"linked_doc_ids"`
	ExternalResources json.RawMessage `json:"external_resources"`
}

func (s *Service) CreateNode(ctx context.Context, actor space.Actor, roadmapID uuid.UUID, in NodeInput) (NodeView, error) {
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return NodeView{}, err
	}
	t := strings.TrimSpace(in.Title)
	if t == "" {
		return NodeView{}, ErrInvalid
	}
	diff := strings.TrimSpace(in.Difficulty)
	if diff == "" {
		diff = "required"
	}
	if !isValidDifficulty(diff) {
		return NodeView{}, ErrInvalid
	}
	if in.PrerequisiteIDs == nil {
		in.PrerequisiteIDs = []uuid.UUID{}
	}
	if in.LinkedDocIDs == nil {
		in.LinkedDocIDs = []uuid.UUID{}
	}
	extRes := in.ExternalResources
	if len(extRes) == 0 {
		extRes = json.RawMessage(`[]`)
	}
	if !json.Valid(extRes) {
		return NodeView{}, ErrInvalid
	}
	var goalPtr *string
	if g := strings.TrimSpace(in.GoalMd); g != "" {
		goalPtr = &g
	}
	var nv NodeView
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
	nv.ProgressStatus = "todo"
	return nv, err
}

func (s *Service) DeleteNode(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID) error {
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	_, err := s.rt.Pool().Exec(ctx, `DELETE FROM roadmap_nodes WHERE id = $1 AND roadmap_id = $2`, nodeID, roadmapID)
	return err
}

func (s *Service) SetProgress(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID, status string) error {
	if !isValidProgressStatus(status) {
		return ErrInvalid
	}
	var spaceID uuid.UUID
	if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM roadmaps WHERE id = $1`, roadmapID).Scan(&spaceID); err != nil {
		return ErrNotFound
	}
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return ErrNotFound
	}
	_, err := s.rt.Pool().Exec(ctx, `
		INSERT INTO user_node_progress (user_id, roadmap_id, node_id, status, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (user_id, node_id)
		DO UPDATE SET status = EXCLUDED.status, updated_at = now()
	`, actor.ID, roadmapID, nodeID, status)
	return err
}

type CheckinInput struct {
	RoadmapID       *uuid.UUID      `json:"roadmap_id"`
	NodeID          *uuid.UUID      `json:"node_id"`
	CheckinDate     string          `json:"checkin_date"`
	DurationMinutes int             `json:"duration_minutes"`
	ArtifactURLs    json.RawMessage `json:"artifact_urls"`
	ReflectionMd    string          `json:"reflection_md"`
	PromotedDocID   *uuid.UUID      `json:"promoted_doc_id,omitempty"`
	Visibility      string          `json:"visibility"`
	SourceChannel   string          `json:"source_channel"`
}

func (s *Service) ListCheckins(ctx context.Context, userID uuid.UUID, roadmapID *uuid.UUID) ([]CheckinView, error) {
	return s.ListCheckinsScoped(ctx, space.Actor{ID: userID}, roadmapID, "mine")
}

// ListCheckinsScoped 支持查询个人打卡（mine）或团队路线图共享打卡动态流（roadmap）。
func (s *Service) ListCheckinsScoped(ctx context.Context, actor space.Actor, roadmapID *uuid.UUID, scope string) ([]CheckinView, error) {
	query := `
		SELECT c.id, c.user_id, COALESCE(u.display_name, u.username, ''),
		       c.roadmap_id, c.node_id, c.checkin_date::text, c.duration_minutes,
		       c.artifact_urls, c.reflection_md, c.promoted_doc_id, c.visibility,
		       c.source_channel, c.created_at
		FROM learning_checkins c
		LEFT JOIN users u ON u.id = c.user_id
		WHERE `
	var args []any
	if strings.EqualFold(strings.TrimSpace(scope), "roadmap") {
		if roadmapID == nil {
			return nil, ErrInvalid
		}
		if _, err := s.requireReadableRoadmap(ctx, actor, *roadmapID); err != nil {
			return nil, err
		}
		query += `c.roadmap_id = $2 AND (c.user_id = $1 OR c.visibility = 'roadmap')`
		args = []any{actor.ID, *roadmapID}
	} else {
		query += `c.user_id = $1`
		args = []any{actor.ID}
		if roadmapID != nil {
			query += ` AND c.roadmap_id = $2`
			args = append(args, *roadmapID)
		}
	}
	query += ` ORDER BY c.checkin_date DESC, c.created_at DESC LIMIT 200`

	rows, err := s.rt.Pool().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CheckinView{}
	for rows.Next() {
		var c CheckinView
		if err := rows.Scan(
			&c.ID, &c.UserID, &c.AuthorName, &c.RoadmapID, &c.NodeID, &c.CheckinDate, &c.DurationMinutes,
			&c.ArtifactURLs, &c.ReflectionMd, &c.PromotedDocID, &c.Visibility, &c.SourceChannel, &c.CreatedAt,
		); err != nil {
			return nil, err
		}
		c.CanEdit = c.UserID == actor.ID
		if len(c.ArtifactURLs) == 0 {
			c.ArtifactURLs = json.RawMessage(`[]`)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) CreateCheckin(ctx context.Context, userID uuid.UUID, in CheckinInput) (CheckinView, error) {
	if in.DurationMinutes < 0 || in.DurationMinutes > 1440 {
		return CheckinView{}, ErrInvalid
	}
	vis := strings.TrimSpace(in.Visibility)
	if vis == "" {
		vis = "private"
	}
	if !isValidNoteVisibility(vis) {
		return CheckinView{}, ErrInvalid
	}
	if vis == "roadmap" {
		if in.RoadmapID == nil {
			return CheckinView{}, ErrInvalid
		}
		if _, err := s.requireWritableRoadmap(ctx, space.Actor{ID: userID}, *in.RoadmapID); err != nil {
			return CheckinView{}, err
		}
	}
	dateStr := strings.TrimSpace(in.CheckinDate)
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", dateStr); err != nil {
		return CheckinView{}, ErrInvalid
	}
	channel := strings.TrimSpace(in.SourceChannel)
	if channel == "" {
		channel = "web"
	}
	if channel != "web" && channel != "pwa" && channel != "cli" && channel != "mcp" {
		channel = "web"
	}
	urls := in.ArtifactURLs
	if len(urls) == 0 {
		urls = json.RawMessage(`[]`)
	}
	if !json.Valid(urls) {
		return CheckinView{}, ErrInvalid
	}
	var c CheckinView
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
	c.CanEdit = true
	return c, err
}

// UpdateCheckinVisibility 切换本人打卡记录在所属路线图中的可见性（private / roadmap）。
func (s *Service) UpdateCheckinVisibility(ctx context.Context, actor space.Actor, checkinID uuid.UUID, visibility string) (CheckinView, error) {
	vis := strings.TrimSpace(visibility)
	if !isValidNoteVisibility(vis) {
		return CheckinView{}, ErrInvalid
	}
	var ownerID uuid.UUID
	var roadmapID *uuid.UUID
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT user_id, roadmap_id FROM learning_checkins WHERE id = $1
	`, checkinID).Scan(&ownerID, &roadmapID)
	if errors.Is(err, pgx.ErrNoRows) {
		return CheckinView{}, ErrNotFound
	}
	if err != nil {
		return CheckinView{}, err
	}
	if ownerID != actor.ID {
		return CheckinView{}, ErrForbidden
	}
	if vis == "roadmap" {
		if roadmapID == nil {
			return CheckinView{}, ErrInvalid
		}
		if _, err := s.requireWritableRoadmap(ctx, actor, *roadmapID); err != nil {
			return CheckinView{}, err
		}
	}
	var c CheckinView
	err = s.rt.Pool().QueryRow(ctx, `
		UPDATE learning_checkins SET visibility = $2
		WHERE id = $1 AND user_id = $3
		RETURNING id, user_id, roadmap_id, node_id, checkin_date::text, duration_minutes,
		          artifact_urls, reflection_md, promoted_doc_id, visibility, source_channel, created_at
	`, checkinID, vis, actor.ID).Scan(
		&c.ID, &c.UserID, &c.RoadmapID, &c.NodeID, &c.CheckinDate, &c.DurationMinutes,
		&c.ArtifactURLs, &c.ReflectionMd, &c.PromotedDocID, &c.Visibility, &c.SourceChannel, &c.CreatedAt,
	)
	c.CanEdit = true
	return c, err
}

func (s *Service) requireWritableRoadmap(ctx context.Context, actor space.Actor, roadmapID uuid.UUID) (uuid.UUID, error) {
	var spaceID uuid.UUID
	err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM roadmaps WHERE id = $1`, roadmapID).Scan(&spaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return uuid.Nil, ErrNotFound
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return uuid.Nil, ErrForbidden
	}
	return spaceID, nil
}
