// 本文件提供路线图节点的间隔重复复习功能，包括简化 SM-2 复习阶梯计算、待复习列表查询、复习评分提交、HTTP 处理器以及每日到期提醒后台任务。

package roadmap

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// DueReviewItem 描述到期需复习的路线图节点。
type DueReviewItem struct {
	// RoadmapID 所属路线图唯一标识。
	RoadmapID uuid.UUID `json:"roadmap_id"`
	// RoadmapTitle 所属路线图标题。
	RoadmapTitle string `json:"roadmap_title"`
	// SpaceID 路线图所属空间唯一标识。
	SpaceID uuid.UUID `json:"space_id"`
	// NodeID 待复习节点唯一标识。
	NodeID uuid.UUID `json:"node_id"`
	// NodeTitle 待复习节点标题。
	NodeTitle string `json:"node_title"`
	// Difficulty 节点难度标签。
	Difficulty string `json:"difficulty"`
	// Status 用户对该节点当前的学习状态（如 review、mastered）。
	Status string `json:"status"`
	// ReviewStage 当前所处的间隔重复复习阶段索引（从 0 开始）。
	ReviewStage int `json:"review_stage"`
	// NextReviewAt 计划的下一次复习时间。
	NextReviewAt time.Time `json:"next_review_at"`
}

// ReviewResult 描述复习打卡后的下一次排期结果。
type ReviewResult struct {
	// RoadmapID 所属路线图唯一标识。
	RoadmapID uuid.UUID `json:"roadmap_id"`
	// NodeID 本次复习的节点唯一标识。
	NodeID uuid.UUID `json:"node_id"`
	// Rating 本次提交的复习评分（again/hard/good/easy，已转小写去空白）。
	Rating string `json:"rating"`
	// Status 依据本次评分更新后的节点学习状态（review 或 mastered）。
	Status string `json:"status"`
	// ReviewStage 更新后的复习阶梯阶段索引（0 到 len(reviewLadder)-1）。
	ReviewStage int `json:"review_stage"`
	// IntervalDays 距离下一次复习的间隔天数（单位：天）。
	IntervalDays int `json:"interval_days"`
	// NextReviewAt 计算得出的下一次复习 UTC 时间。
	NextReviewAt time.Time `json:"next_review_at"`
}

// reviewLadder 定义简化 SM-2 复习阶梯各阶段对应的间隔天数（单位：天）。
var reviewLadder = []int{1, 3, 7, 14, 30, 60, 90}

// NextReviewInterval 基于简化 SM-2 阶梯计算下一复习阶段、间隔天数与节点状态。
func NextReviewInterval(currentStage int, rating string) (nextStage int, intervalDays int, status string, ok bool) {
	// 将负阶段索引夹紧到 0，防止数组越界或语义异常。
	if currentStage < 0 {
		currentStage = 0
	}
	// 统一将评分去除首尾空白并转换为小写以便匹配。
	r := strings.ToLower(strings.TrimSpace(rating))
	// 根据不同评分档位决定下一阶段、间隔天数和节点状态。
	switch r {
	case "again":
		// 忘记/需重学：重置到第 0 阶段，1 天后再次复习，状态置为 review。
		return 0, 1, "review", true
	case "hard":
		// 吃力/偏难：基于当前阶段回退一阶（最低为 0）。
		s := currentStage
		if s > 0 {
			s--
		}
		// 若当前阶段超出阶梯上限，则夹紧到最后一个有效索引。
		if s >= len(reviewLadder) {
			s = len(reviewLadder) - 1
		}
		// 间隔天数取该阶梯天数的一半（整除 2），并保证至少间隔 1 天。
		days := reviewLadder[s] / 2
		if days < 1 {
			days = 1
		}
		// 返回回退阶段、保守间隔天数与 review 状态。
		return s, days, "review", true
	case "good":
		// 掌握良好：前进一阶，不超过阶梯上限。
		s := currentStage + 1
		if s >= len(reviewLadder) {
			s = len(reviewLadder) - 1
		}
		// 返回推进后的阶段、对应阶梯天数与 mastered 状态。
		return s, reviewLadder[s], "mastered", true
	case "easy":
		// 非常轻松：跨越前进两阶，不超过阶梯上限。
		s := currentStage + 2
		if s >= len(reviewLadder) {
			s = len(reviewLadder) - 1
		}
		// 读取目标阶梯间隔天数。
		days := reviewLadder[s]
		// 若从第 0 阶首次评为 easy，则确保至少间隔 3 天。
		if currentStage == 0 && days < 3 {
			days = 3
		}
		// 返回跳跃后的阶段、间隔天数与 mastered 状态。
		return s, days, "mastered", true
	default:
		// 未识别的评分返回 ok=false，由调用方按无效参数处理。
		return 0, 0, "", false
	}
}

// ListDueReviews 查询当前用户到期（含今天）需要间隔重复复习的节点。
func (s *Service) ListDueReviews(ctx context.Context, actor space.Actor, spaceID *uuid.UUID) ([]DueReviewItem, error) {
	// 初始化查询参数切片，首个参数 $1 为当前用户 ID。
	args := []any{actor.ID}
	// extra 保存可选的空间过滤 SQL 片段。
	extra := ""
	// 指定了 spaceID 时追加 $2 参数和按空间 ID 过滤条件。
	if spaceID != nil {
		args = append(args, *spaceID)
		extra = " AND r.space_id = $2"
	}
	// 构造 SQL：通过 CTE 计算当前用户可访问的个人/团队空间，筛选一天内到期的节点（最多 50 条）。
	query := `
		WITH accessible_spaces AS (
			SELECT sp.id
			FROM spaces sp
			LEFT JOIN space_members sm ON sm.space_id = sp.id AND sm.user_id = $1
			WHERE (sp.space_type = 'personal' AND sp.owner_id = $1)
			   OR (sp.space_type = 'team' AND (sm.user_id IS NOT NULL OR sp.visibility IN ('internal', 'public')))
		)
		SELECT p.roadmap_id, r.title, r.space_id, p.node_id, n.title, n.difficulty,
		       p.status, p.review_stage, p.next_review_at
		FROM user_node_progress p
		JOIN roadmap_nodes n ON n.id = p.node_id
		JOIN roadmaps r ON r.id = p.roadmap_id
		JOIN accessible_spaces a ON a.id = r.space_id
		WHERE p.user_id = $1
		  AND p.next_review_at IS NOT NULL
		  AND p.next_review_at <= now() + interval '1 day'
	` + extra + `
		ORDER BY p.next_review_at ASC
		LIMIT 50
	`
	// 执行查询获取待复习记录结果集。
	rows, err := s.rt.Pool().Query(ctx, query, args...)
	// 查询失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 确保返回前关闭结果集释放连接。
	defer rows.Close()
	// 初始化返回切片，保证空结果序列化为 JSON 空数组而非 null。
	out := []DueReviewItem{}
	// 逐行扫描到期复习项。
	for rows.Next() {
		// 定义单条待复习节点接收结构。
		var it DueReviewItem
		// 将查询列依次扫描到结构体字段中。
		if err := rows.Scan(&it.RoadmapID, &it.RoadmapTitle, &it.SpaceID, &it.NodeID, &it.NodeTitle, &it.Difficulty, &it.Status, &it.ReviewStage, &it.NextReviewAt); err != nil {
			// 行扫描失败时直接返回错误。
			return nil, err
		}
		// 追加待复习节点到输出切片。
		out = append(out, it)
	}
	// 返回待复习列表与结果集迭代期间可能出现的错误。
	return out, rows.Err()
}

// ReviewNode 记录一次复习评分并推进 next_review_at。
func (s *Service) ReviewNode(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID, rating string) (ReviewResult, error) {
	// 校验当前操作者对该路线图是否具有读取权限。
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return ReviewResult{}, err
	}
	// 保存用户在该节点上的当前复习阶段索引。
	var curStage int
	// 查询已有复习阶段，未查到记录或出错时回退为 0。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT COALESCE(review_stage, 0) FROM user_node_progress
		WHERE user_id = $1 AND node_id = $2
	`, actor.ID, nodeID).Scan(&curStage)
	// 首次复习或查询无行时从第 0 阶段起算。
	if err != nil {
		curStage = 0
	}
	// 基于当前阶段与本次评分计算下一阶段、间隔天数与节点状态。
	nextStage, days, status, ok := NextReviewInterval(curStage, rating)
	// 评分无效时返回 ErrInvalid。
	if !ok {
		return ReviewResult{}, ErrInvalid
	}
	// 基于当前 UTC 时间增加间隔天数，算出下一次复习时间。
	nextAt := time.Now().UTC().AddDate(0, 0, days)
	// 写入或更新用户在 user_node_progress 中的复习状态、阶段与下一次复习时间。
	_, err = s.rt.Pool().Exec(ctx, `
		INSERT INTO user_node_progress (user_id, roadmap_id, node_id, status, review_stage, next_review_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, now())
		ON CONFLICT (user_id, node_id)
		DO UPDATE SET status = EXCLUDED.status, review_stage = EXCLUDED.review_stage, next_review_at = EXCLUDED.next_review_at, updated_at = now()
	`, actor.ID, roadmapID, nodeID, status, nextStage, nextAt)
	// 持久化失败时返回零值结果与错误。
	if err != nil {
		return ReviewResult{}, err
	}
	// 返回归一化后的复习排期结果。
	return ReviewResult{
		RoadmapID:    roadmapID,
		NodeID:       nodeID,
		Rating:       strings.ToLower(strings.TrimSpace(rating)),
		Status:       status,
		ReviewStage:  nextStage,
		IntervalDays: days,
		NextReviewAt: nextAt,
	}, nil
}

// DueReviews 返回当前用户待复习节点列表。
func (h *Handler) DueReviews(w http.ResponseWriter, r *http.Request) {
	// 可选的空间过滤条件指针。
	var spaceID *uuid.UUID
	// 若查询参数携带非空 space_id，则解析为 UUID。
	if raw := strings.TrimSpace(r.URL.Query().Get("space_id")); raw != "" {
		// 校验空间标识 UUID 格式。
		parsed, err := uuid.Parse(raw)
		// 格式无效时返回 400 错误。
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
			return
		}
		// 绑定有效的空间 ID 过滤指针。
		spaceID = &parsed
	}
	// 调用服务层查询当前用户的待复习节点清单。
	items, err := h.svc.ListDueReviews(r.Context(), actorFrom(r), spaceID)
	// 查询出错时通过统一错误映射函数输出响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回待复习节点列表。
	httpx.Data(w, http.StatusOK, items)
}

// ReviewNode 提交间隔重复复习评分并更新下一次复习日期。
func (h *Handler) ReviewNode(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID 与节点 ID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	// 任意标识格式无效时返回 400 错误。
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 定义接收复习评分的请求体结构。
	var in struct {
		// Rating 本次复习评分，取值为 again/hard/good/easy。
		Rating string `json:"rating"`
	}
	// 从 HTTP 请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层记录复习评分并推进下一次复习时间。
	res, err := h.svc.ReviewNode(r.Context(), actorFrom(r), id, nodeID, in.Rating)
	// 服务层返回错误时统一转换 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录本次节点复习操作的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "roadmap.node_review",
		ResourceType: "roadmap_node",
		ResourceID:   nodeID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      fmt.Sprintf("复习路线图节点（%s，%d 天后复审）", res.Rating, res.IntervalDays),
	})
	// 以 200 状态码返回最新复习排期结果。
	httpx.Data(w, http.StatusOK, res)
}

// StartReviewReminder 每日扫描到期复习节点并通过可选 IM Webhook 推送汇总提醒。
func (s *Service) StartReviewReminder(ctx context.Context, notify func(text string)) {
	// 未提供通知回调时不启动后台提醒协程。
	if notify == nil {
		return
	}
	// 启动后台 goroutine 执行定时扫描与提醒推送。
	go func() {
		// 启动后先等待 3 分钟再执行首次扫描，避开服务冷启动阶段；期间若上下文取消则直接退出。
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Minute):
		}
		// 首次执行到期复习节点检查并按需推送提醒。
		s.sendDueReminder(ctx, notify)
		// 创建每 24 小时触发一次的定时器。
		ticker := time.NewTicker(24 * time.Hour)
		// 确保协程退出时释放定时器资源。
		defer ticker.Stop()
		// 循环监听上下文取消与定时触发事件。
		for {
			select {
			// 上下文被取消时停止后台提醒任务。
			case <-ctx.Done():
				return
			// 每隔 24 小时执行一次到期节点提醒扫描。
			case <-ticker.C:
				s.sendDueReminder(ctx, notify)
			}
		}
	}()
}

// sendDueReminder 统计当前已到期的复习节点总数，并在数量大于 0 时调用 notify 推送提醒文案。
func (s *Service) sendDueReminder(ctx context.Context, notify func(text string)) {
	// 运行时或数据库连接池尚未就绪时直接跳过本次扫描。
	if s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	// 保存全局当前已到期节点总数。
	var dueCount int64
	// 查询所有已设置 next_review_at 且小于等于当前时间的节点进度行数。
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FROM user_node_progress
		WHERE next_review_at IS NOT NULL AND next_review_at <= now()
	`).Scan(&dueCount); err != nil {
		// 查询失败时记录告警日志并中止本次推送。
		slog.Warn("due review reminder query failed", "err", err)
		return
	}
	// 仅在存在到期节点时发送汇总提醒消息。
	if dueCount > 0 {
		notify(fmt.Sprintf("[SynapWiki] 今日共有 %d 个学习路线图节点到期需要复习，打开路线图视图查看待复习清单。", dueCount))
	}
}
