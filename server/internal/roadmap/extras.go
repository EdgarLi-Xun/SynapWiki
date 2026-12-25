package roadmap

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// HeatmapDay 单日打卡聚合。
type HeatmapDay struct {
	Date    string `json:"date"`
	Minutes int    `json:"minutes"`
	Count   int    `json:"count"`
}

// HeatmapSummary 返回年度打卡热力图与连续天数。
type HeatmapSummary struct {
	Days         []HeatmapDay `json:"days"`
	TotalMinutes int          `json:"total_minutes"`
	Streak       int          `json:"streak"`
}

// ComputeStreak 从日期集合计算截至 today（或昨日）的连续打卡天数。
func ComputeStreak(active map[string]bool, today time.Time) int {
	streak := 0
	cur := today
	if !active[cur.Format("2006-01-02")] {
		cur = cur.AddDate(0, 0, -1)
	}
	for active[cur.Format("2006-01-02")] {
		streak++
		cur = cur.AddDate(0, 0, -1)
	}
	return streak
}

// Fork 克隆路线图及其阶段与节点到目标空间。
func (s *Service) Fork(ctx context.Context, actor space.Actor, srcRoadmapID, targetSpaceID uuid.UUID) (uuid.UUID, error) {
	detail, err := s.GetDetail(ctx, actor, srcRoadmapID)
	if err != nil {
		return uuid.Nil, err
	}
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, targetSpaceID)
	if err != nil {
		return uuid.Nil, ErrNotFound
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return uuid.Nil, ErrForbidden
	}

	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer tx.Rollback(ctx)

	var newRMID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO roadmaps (space_id, owner_id, title, description, forked_from_id)
		VALUES ($1, $2, $3, $4, $5) RETURNING id
	`, targetSpaceID, actor.ID, detail.Title+" (Fork)", detail.Description, srcRoadmapID).Scan(&newRMID); err != nil {
		return uuid.Nil, err
	}

	for _, st := range detail.Stages {
		var newStageID uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO roadmap_stages (roadmap_id, title, description, sort_order, estimated_hours)
			VALUES ($1, $2, $3, $4, $5) RETURNING id
		`, newRMID, st.Title, st.Description, st.SortOrder, st.EstimatedHours).Scan(&newStageID); err != nil {
			return uuid.Nil, err
		}
		for _, n := range st.Nodes {
			if _, err := tx.Exec(ctx, `
				INSERT INTO roadmap_nodes (roadmap_id, stage_id, title, goal_md, difficulty, estimated_hours, sort_order, external_resources)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			`, newRMID, newStageID, n.Title, n.GoalMd, n.Difficulty, n.EstimatedHours, n.SortOrder, n.ExternalResources); err != nil {
				return uuid.Nil, err
			}
		}
	}
	for _, n := range detail.UnstagedNodes {
		if _, err := tx.Exec(ctx, `
			INSERT INTO roadmap_nodes (roadmap_id, stage_id, title, goal_md, difficulty, estimated_hours, sort_order, external_resources)
			VALUES ($1,NULL,$2,$3,$4,$5,$6,$7)
		`, newRMID, n.Title, n.GoalMd, n.Difficulty, n.EstimatedHours, n.SortOrder, n.ExternalResources); err != nil {
			return uuid.Nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, err
	}
	return newRMID, nil
}

// Heatmap 聚合近 365 天个人打卡时长、次数与连续天数。
func (s *Service) Heatmap(ctx context.Context, userID uuid.UUID) (HeatmapSummary, error) {
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT checkin_date::text, COALESCE(SUM(duration_minutes), 0)::int, COUNT(*)::int
		FROM learning_checkins
		WHERE user_id = $1 AND checkin_date >= CURRENT_DATE - 365
		GROUP BY checkin_date
		ORDER BY checkin_date ASC
	`, userID)
	if err != nil {
		return HeatmapSummary{}, err
	}
	defer rows.Close()

	out := HeatmapSummary{Days: []HeatmapDay{}}
	active := map[string]bool{}
	for rows.Next() {
		var d HeatmapDay
		if err := rows.Scan(&d.Date, &d.Minutes, &d.Count); err != nil {
			return HeatmapSummary{}, err
		}
		out.Days = append(out.Days, d)
		out.TotalMinutes += d.Minutes
		active[d.Date] = true
	}
	out.Streak = ComputeStreak(active, time.Now())
	return out, rows.Err()
}

// SaveNodePos 持久化 Vue Flow 节点拖拽坐标 (graph_pos JSONB)。
func (s *Service) SaveNodePos(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID, x, y float64) error {
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]float64{"x": x, "y": y})
	_, err := s.rt.Pool().Exec(ctx, `UPDATE roadmap_nodes SET graph_pos = $3 WHERE id = $1 AND roadmap_id = $2`, nodeID, roadmapID, raw)
	return err
}

// MemberProgress 描述空间成员在某条路线图上的共学完成情况。
type MemberProgress struct {
	UserID        uuid.UUID `json:"user_id"`
	DisplayName   string    `json:"display_name"`
	MasteredCount int       `json:"mastered_count"`
	LearningCount int       `json:"learning_count"`
	TotalNodes    int       `json:"total_nodes"`
}

// TeamProgress 汇总路线图下各位成员的学习进度（仅空间可访问成员可见）。
func (s *Service) TeamProgress(ctx context.Context, actor space.Actor, roadmapID uuid.UUID) ([]MemberProgress, error) {
	detail, err := s.GetDetail(ctx, actor, roadmapID)
	if err != nil {
		return nil, err
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT u.id, u.display_name,
		       COUNT(*) FILTER (WHERE p.status = 'mastered')::int,
		       COUNT(*) FILTER (WHERE p.status = 'learning')::int
		FROM user_node_progress p
		JOIN roadmap_nodes n ON n.id = p.node_id
		JOIN users u ON u.id = p.user_id
		WHERE n.roadmap_id = $1
		GROUP BY u.id, u.display_name
		ORDER BY COUNT(*) FILTER (WHERE p.status = 'mastered') DESC, u.display_name ASC
		LIMIT 30
	`, roadmapID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemberProgress{}
	for rows.Next() {
		var m MemberProgress
		if err := rows.Scan(&m.UserID, &m.DisplayName, &m.MasteredCount, &m.LearningCount); err != nil {
			return nil, err
		}
		m.TotalNodes = detail.TotalNodes
		out = append(out, m)
	}
	return out, rows.Err()
}
