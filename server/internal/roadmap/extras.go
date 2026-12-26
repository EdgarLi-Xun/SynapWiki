// 本文件提供路线图克隆（Fork）、个人学习打卡热力图与连续天数统计、流程图节点坐标保存以及团队共学进度汇总能力。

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
	// Date 打卡日期，格式为 YYYY-MM-DD。
	Date string `json:"date"`
	// Minutes 当日累计学习时长，单位为分钟。
	Minutes int `json:"minutes"`
	// Count 当日打卡记录条数。
	Count int `json:"count"`
}

// HeatmapSummary 返回年度打卡热力图与连续天数。
type HeatmapSummary struct {
	// Days 近 365 天按日期升序排列的每日打卡聚合列表（无记录时为空切片）。
	Days []HeatmapDay `json:"days"`
	// TotalMinutes 近 365 天累计学习总时长，单位为分钟。
	TotalMinutes int `json:"total_minutes"`
	// Streak 截至今日（或昨日）的连续打卡天数。
	Streak int `json:"streak"`
}

// ComputeStreak 从日期集合计算截至 today（或昨日）的连续打卡天数。
func ComputeStreak(active map[string]bool, today time.Time) int {
	// 初始化连续打卡计数。
	streak := 0
	// 从传入的参考日期 today 开始向历史方向回溯。
	cur := today
	// 若今日尚未打卡，则顺延从昨日开始统计，避免当日结束前清零连续天数。
	if !active[cur.Format("2006-01-02")] {
		cur = cur.AddDate(0, 0, -1)
	}
	// 只要当前回溯日期存在打卡记录，就累加天数并继续前移一天。
	for active[cur.Format("2006-01-02")] {
		streak++
		cur = cur.AddDate(0, 0, -1)
	}
	// 返回连续打卡天数结果。
	return streak
}

// Fork 克隆路线图及其阶段、节点、前置依赖、关联文档与流程图位置到目标空间。
func (s *Service) Fork(ctx context.Context, actor space.Actor, srcRoadmapID, targetSpaceID uuid.UUID) (uuid.UUID, error) {
	// 查询源路线图完整详情，同时完成源路线图的读取权限校验。
	detail, err := s.GetDetail(ctx, actor, srcRoadmapID)
	// 读取失败或无权访问源路线图时直接返回空 UUID 与错误。
	if err != nil {
		return uuid.Nil, err
	}
	// 解析目标空间信息及操作者在该空间的成员身份。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, targetSpaceID)
	// 目标空间不存在或不可达时统一映射为 ErrNotFound。
	if err != nil {
		return uuid.Nil, ErrNotFound
	}
	// 校验操作者对目标空间是否具有写入权限。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return uuid.Nil, ErrForbidden
	}

	// 开启数据库事务，保证克隆路线图、阶段、节点与依赖关系的原子性。
	tx, err := s.rt.Pool().Begin(ctx)
	// 事务开启失败时中止并返回错误。
	if err != nil {
		return uuid.Nil, err
	}
	// 注册延迟回滚，防止中途返回时遗留未提交事务（提交成功后回滚为无操作）。
	defer tx.Rollback(ctx)

	// 保存新建克隆路线图的主键 ID。
	var newRMID uuid.UUID
	// 插入新路线图记录，标题追加 "(Fork)" 后缀并关联来源路线图 ID。
	if err := tx.QueryRow(ctx, `
		INSERT INTO roadmaps (space_id, owner_id, title, description, forked_from_id)
		VALUES ($1, $2, $3, $4, $5) RETURNING id
	`, targetSpaceID, actor.ID, detail.Title+" (Fork)", detail.Description, srcRoadmapID).Scan(&newRMID); err != nil {
		// 主记录写入失败时直接返回错误并由 defer 回滚事务。
		return uuid.Nil, err
	}

	// nodeMap 记录旧节点 ID 到新克隆节点 ID 的映射关系，用于后续重映射前置依赖。
	nodeMap := map[uuid.UUID]uuid.UUID{}
	// pendingNode 暂存克隆前节点视图及对应的新节点 ID。
	type pendingNode struct {
		// old 源路线图中的节点完整视图（含旧 prerequisite_ids）。
		old NodeView
		// id 克隆后在数据库中生成的新节点 ID。
		id uuid.UUID
	}
	// allNodes 收集所有已插入的节点，待全部节点落库后再统一更新前置依赖。
	allNodes := []pendingNode{}

	// 遍历源路线图的每个阶段并克隆。
	for _, st := range detail.Stages {
		// 保存新建阶段的主键 ID。
		var newStageID uuid.UUID
		// 插入克隆后的阶段记录并取回新 ID。
		if err := tx.QueryRow(ctx, `
			INSERT INTO roadmap_stages (roadmap_id, title, description, sort_order, estimated_hours)
			VALUES ($1, $2, $3, $4, $5) RETURNING id
		`, newRMID, st.Title, st.Description, st.SortOrder, st.EstimatedHours).Scan(&newStageID); err != nil {
			// 阶段写入失败时返回错误触发回滚。
			return uuid.Nil, err
		}
		// 遍历当前阶段下的所有节点并克隆到新阶段下。
		for _, n := range st.Nodes {
			// 保存新建节点的主键 ID。
			var newNodeID uuid.UUID
			// 拷贝节点流程图坐标 JSONB。
			graphPos := n.GraphPos
			// 坐标为空时回退为空 JSON 对象，确保数据库列写入合法 JSON。
			if len(graphPos) == 0 {
				graphPos = json.RawMessage(`{}`)
			}
			// 拷贝节点关联的文档 ID 切片。
			linked := n.LinkedDocIDs
			// 切片为 nil 时初始化为空切片，避免向数组列写入 NULL。
			if linked == nil {
				linked = []uuid.UUID{}
			}
			// 插入克隆节点（不含 prerequisite_ids，稍后统一重映射回填）并取回新节点 ID。
			if err := tx.QueryRow(ctx, `
				INSERT INTO roadmap_nodes (
					roadmap_id, stage_id, title, goal_md, difficulty, estimated_hours,
					sort_order, linked_doc_ids, external_resources, graph_pos
				)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id
			`, newRMID, newStageID, n.Title, n.GoalMd, n.Difficulty, n.EstimatedHours, n.SortOrder, linked, n.ExternalResources, graphPos).Scan(&newNodeID); err != nil {
				// 节点写入失败时返回错误触发回滚。
				return uuid.Nil, err
			}
			// 登记新旧节点 ID 映射关系。
			nodeMap[n.ID] = newNodeID
			// 将节点加入待回填前置依赖列表。
			allNodes = append(allNodes, pendingNode{old: n, id: newNodeID})
		}
	}
	// 遍历未归属任何阶段的游离节点并克隆。
	for _, n := range detail.UnstagedNodes {
		// 保存新建游离节点的主键 ID。
		var newNodeID uuid.UUID
		// 拷贝节点流程图坐标 JSONB。
		graphPos := n.GraphPos
		// 坐标为空时回退为空 JSON 对象。
		if len(graphPos) == 0 {
			graphPos = json.RawMessage(`{}`)
		}
		// 拷贝节点关联的文档 ID 切片。
		linked := n.LinkedDocIDs
		// 切片为 nil 时初始化为空切片，避免写入 NULL。
		if linked == nil {
			linked = []uuid.UUID{}
		}
		// 插入未归属阶段的克隆节点（stage_id 显式置为 NULL）并取回新节点 ID。
		if err := tx.QueryRow(ctx, `
			INSERT INTO roadmap_nodes (
				roadmap_id, stage_id, title, goal_md, difficulty, estimated_hours,
				sort_order, linked_doc_ids, external_resources, graph_pos
			)
			VALUES ($1,NULL,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id
		`, newRMID, n.Title, n.GoalMd, n.Difficulty, n.EstimatedHours, n.SortOrder, linked, n.ExternalResources, graphPos).Scan(&newNodeID); err != nil {
			// 游离节点写入失败时返回错误触发回滚。
			return uuid.Nil, err
		}
		// 登记新旧节点 ID 映射关系。
		nodeMap[n.ID] = newNodeID
		// 将游离节点加入待回填前置依赖列表。
		allNodes = append(allNodes, pendingNode{old: n, id: newNodeID})
	}
	// 所有节点均已生成新 ID 后，逐个重映射并更新前置依赖关系。
	for _, pn := range allNodes {
		// 将旧节点前置依赖 ID 列表转换为新节点 ID 列表（同时丢弃失效引用并去重）。
		mapped := RemapNodeIDs(pn.old.PrerequisiteIDs, nodeMap)
		// 没有有效前置依赖时跳过 UPDATE，减少无谓写入。
		if len(mapped) == 0 {
			continue
		}
		// 回写新节点的 prerequisite_ids 字段。
		if _, err := tx.Exec(ctx, `UPDATE roadmap_nodes SET prerequisite_ids = $2 WHERE id = $1`, pn.id, mapped); err != nil {
			// 更新前置依赖失败时返回错误触发回滚。
			return uuid.Nil, err
		}
	}
	// 提交事务以持久化整条克隆路线图数据。
	if err := tx.Commit(ctx); err != nil {
		// 提交失败时返回错误。
		return uuid.Nil, err
	}
	// 返回新生成的克隆路线图 ID。
	return newRMID, nil
}

// RemapNodeIDs 将旧路线图节点前置依赖 ID 列表映射为 Fork 后新节点 ID（丢弃失效引用并去重）。
func RemapNodeIDs(ids []uuid.UUID, mapping map[uuid.UUID]uuid.UUID) []uuid.UUID {
	// 源列表或映射表任一为空时直接返回空切片。
	if len(ids) == 0 || len(mapping) == 0 {
		return []uuid.UUID{}
	}
	// seen 记录已加入结果的新节点 ID，用于去重。
	seen := make(map[uuid.UUID]bool, len(ids))
	// out 预分配容量以保存映射后的有效新节点 ID 列表。
	out := make([]uuid.UUID, 0, len(ids))
	// 顺序遍历旧前置依赖 ID。
	for _, oldID := range ids {
		// 查找旧 ID 对应的新 ID。
		newID, ok := mapping[oldID]
		// 跳过映射表中不存在的失效引用或已添加过的重复 ID。
		if !ok || seen[newID] {
			continue
		}
		// 标记新 ID 已收录并追加到输出切片。
		seen[newID] = true
		out = append(out, newID)
	}
	// 返回去重且有效的映射结果切片。
	return out
}

// Heatmap 聚合近 365 天个人打卡时长、次数与连续天数。
func (s *Service) Heatmap(ctx context.Context, userID uuid.UUID) (HeatmapSummary, error) {
	// 按日期分组查询该用户近 365 天的学习总时长（分钟）与打卡次数，按日期升序排列。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT checkin_date::text, COALESCE(SUM(duration_minutes), 0)::int, COUNT(*)::int
		FROM learning_checkins
		WHERE user_id = $1 AND checkin_date >= CURRENT_DATE - 365
		GROUP BY checkin_date
		ORDER BY checkin_date ASC
	`, userID)
	// 查询失败时返回零值摘要与错误。
	if err != nil {
		return HeatmapSummary{}, err
	}
	// 确保函数返回前关闭数据库结果集连接。
	defer rows.Close()

	// 初始化返回摘要结构，保证 Days 序列化时为 JSON 空数组而非 null。
	out := HeatmapSummary{Days: []HeatmapDay{}}
	// active 记录有打卡记录的日期集合，供连续天数计算使用。
	active := map[string]bool{}
	// 逐行读取聚合结果。
	for rows.Next() {
		// 定义单日聚合接收变量。
		var d HeatmapDay
		// 扫描日期字符串、当日总时长和当日打卡条数。
		if err := rows.Scan(&d.Date, &d.Minutes, &d.Count); err != nil {
			// 行扫描失败时返回零值摘要与错误。
			return HeatmapSummary{}, err
		}
		// 追加单日数据到热力图切片。
		out.Days = append(out.Days, d)
		// 累加近 365 天总学习时长。
		out.TotalMinutes += d.Minutes
		// 标记该日期为活跃打卡日。
		active[d.Date] = true
	}
	// 基于活跃日期集合与当前时间计算连续打卡天数。
	out.Streak = ComputeStreak(active, time.Now())
	// 返回热力图摘要以及结果集遍历过程可能产生的错误。
	return out, rows.Err()
}

// SaveNodePos 持久化 Vue Flow 节点拖拽坐标 (graph_pos JSONB)。
func (s *Service) SaveNodePos(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID, x, y float64) error {
	// 校验调用者是否具备该路线图的写权限。
	if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	// 将横纵坐标序列化为 JSON 对象字节切片。
	raw, _ := json.Marshal(map[string]float64{"x": x, "y": y})
	// 按节点 ID 与所属路线图 ID 更新节点的 graph_pos 字段。
	_, err := s.rt.Pool().Exec(ctx, `UPDATE roadmap_nodes SET graph_pos = $3 WHERE id = $1 AND roadmap_id = $2`, nodeID, roadmapID, raw)
	// 返回执行结果错误（成功时为 nil）。
	return err
}

// MemberProgress 描述空间成员在某条路线图上的共学完成情况。
type MemberProgress struct {
	// UserID 成员用户唯一标识。
	UserID uuid.UUID `json:"user_id"`
	// DisplayName 成员显示名称。
	DisplayName string `json:"display_name"`
	// MasteredCount 该成员在当前路线图中已掌握（status='mastered'）的节点数量。
	MasteredCount int `json:"mastered_count"`
	// LearningCount 该成员在当前路线图中学习中（status='learning'）的节点数量。
	LearningCount int `json:"learning_count"`
	// TotalNodes 当前路线图包含的节点总数。
	TotalNodes int `json:"total_nodes"`
}

// TeamProgress 汇总路线图下各位成员的学习进度（仅空间可访问成员可见）。
func (s *Service) TeamProgress(ctx context.Context, actor space.Actor, roadmapID uuid.UUID) ([]MemberProgress, error) {
	// 获取路线图详情以校验读取权限并获得路线图总节点数。
	detail, err := s.GetDetail(ctx, actor, roadmapID)
	// 读取失败或无权访问时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 聚合该路线图下各成员的已掌握和学习中节点数，按已掌握数降序、显示名升序返回前 30 名。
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
	// 查询失败时返回错误。
	if err != nil {
		return nil, err
	}
	// 确保函数返回前关闭查询结果集。
	defer rows.Close()
	// 初始化结果切片，保证序列化时返回空 JSON 数组而非 null。
	out := []MemberProgress{}
	// 逐行读取成员进度统计。
	for rows.Next() {
		// 定义单名成员的进度接收结构体。
		var m MemberProgress
		// 扫描成员 ID、显示名、已掌握数和学习中数。
		if err := rows.Scan(&m.UserID, &m.DisplayName, &m.MasteredCount, &m.LearningCount); err != nil {
			// 行扫描失败时直接返回错误。
			return nil, err
		}
		// 填充当前路线图的总节点数供前端计算进度比例。
		m.TotalNodes = detail.TotalNodes
		// 将成员进度记录追加到返回列表。
		out = append(out, m)
	}
	// 返回成员进度列表及迭代过程中可能出现的错误。
	return out, rows.Err()
}
