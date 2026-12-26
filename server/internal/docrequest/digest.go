// digest.go 实现空间每周知识速递的统计聚合、文本格式化、HTTP 推送接口及后台定时调度。

package docrequest

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// DigestDocItem 描述周报中的精简文档条目。
type DigestDocItem struct {
	// ID 文档或求补档条目的 UUID 标识。
	ID uuid.UUID `json:"id"`
	// Title 文档或求补档条目的显示标题。
	Title string `json:"title"`
}

// DigestLearner 描述周报中的学习打卡活跃成员。
type DigestLearner struct {
	// DisplayName 成员展示名；依次回退为 display_name、username 或固定值 "member"。
	DisplayName string `json:"display_name"`
	// Minutes 该成员在统计周期内累计的学习打卡时长（单位：分钟）。
	Minutes int `json:"minutes"`
	// Count 该成员在统计周期内的学习打卡记录条数。
	Count int `json:"count"`
}

// WeeklyDigest 汇总指定空间过去 7 天的知识动态、盲区热词与学习活跃度。
type WeeklyDigest struct {
	// SpaceID 目标知识空间的 UUID 标识。
	SpaceID uuid.UUID `json:"space_id"`
	// SpaceName 目标知识空间名称。
	SpaceName string `json:"space_name"`
	// PeriodStart 统计周期起始日期（UTC，格式 YYYY-MM-DD，为当前日期前 7 天）。
	PeriodStart string `json:"period_start"`
	// PeriodEnd 统计周期结束日期（UTC，格式 YYYY-MM-DD，为当前日期）。
	PeriodEnd string `json:"period_end"`
	// NewDocsCount 过去 7 天内新建的非目录且未删除文档数量（单位：篇）。
	NewDocsCount int64 `json:"new_docs_count"`
	// UpdatedCount 过去 7 天内更新过的非目录且未删除文档数量（单位：篇）。
	UpdatedCount int64 `json:"updated_count"`
	// StaleCount 当前已废弃（deprecated）或已过复核时间的非目录且未删除文档数量（单位：篇）。
	StaleCount int64 `json:"stale_count"`
	// OpenReqCount 当前状态为 open 或 claimed 的待处理求补档条目总数。
	OpenReqCount int64 `json:"open_requests_count"`
	// NoAnswerCount 当前用户过去 7 天问答会话中未命中答案（is_no_answer = true）的助手消息数。
	NoAnswerCount int64 `json:"no_answer_count"`
	// DownvoteCount 当前用户过去 7 天问答会话中被点踩（feedback = 'down'）的助手消息数。
	DownvoteCount int64 `json:"downvote_count"`
	// NewDocs 过去 7 天内新建的最多 5 篇文档精简列表（按创建时间倒序）。
	NewDocs []DigestDocItem `json:"new_docs"`
	// StaleDocs 待复核或已废弃的最多 5 篇文档精简列表（按复核时间或更新时间升序）。
	StaleDocs []DigestDocItem `json:"stale_docs"`
	// OpenRequests 最多 5 条待处理（open/claimed）求补档精简列表（按点赞数降序、创建时间降序）。
	OpenRequests []DigestDocItem `json:"open_requests"`
	// BlindSpotTerms 从未命中或点踩问题中提取的最多 8 个盲区高频热词。
	BlindSpotTerms []TagCount `json:"blind_spot_terms"`
	// CheckinMinutes 返回的前 5 名活跃学习者累计打卡总时长（单位：分钟）。
	CheckinMinutes int `json:"checkin_minutes"`
	// ActiveLearners 返回的前 5 名活跃学习者人数（最大值 5）。
	ActiveLearners int `json:"active_learners"`
	// TopLearners 过去 7 天内按累计打卡时长降序排列的前 5 名可见活跃学习者。
	TopLearners []DigestLearner `json:"top_learners"`
}

// WeeklyDigest 生成过去 7 天空间知识速递与盲区报告。
func (s *Service) WeeklyDigest(ctx context.Context, actor space.Actor, spaceID uuid.UUID) (WeeklyDigest, error) {
	// 校验当前操作者对目标空间的访问权限，无权或不存在时统一返回 ErrNotFound。
	sp, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return WeeklyDigest{}, ErrNotFound
	}
	// 使用 UTC 当前时间计算近 7 天的统计窗口起止时间。
	now := time.Now().UTC()
	since := now.AddDate(0, 0, -7)
	// 初始化周报结果结构，提前为空切片赋值以确保 JSON 序列化为 [] 而非 null。
	d := WeeklyDigest{
		SpaceID:        spaceID,
		SpaceName:      sp.Name,
		PeriodStart:    since.Format("2006-01-02"),
		PeriodEnd:      now.Format("2006-01-02"),
		NewDocs:        []DigestDocItem{},
		StaleDocs:      []DigestDocItem{},
		OpenRequests:   []DigestDocItem{},
		BlindSpotTerms: []TagCount{},
		TopLearners:    []DigestLearner{},
	}

	// 聚合空间内非目录未删除文档的新建数、更新数及待复核/已废弃数量；忽略单次统计查询错误以尽量返回其余字段。
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE created_at >= $2),
			COUNT(*) FILTER (WHERE updated_at >= $2),
			COUNT(*) FILTER (WHERE status = 'deprecated' OR (next_review_at IS NOT NULL AND next_review_at < now()))
		FROM documents
		WHERE space_id = $1 AND deleted_at IS NULL AND is_folder = false
	`, spaceID, since).Scan(&d.NewDocsCount, &d.UpdatedCount, &d.StaleCount)

	// 查询近 7 天新建的最多 5 篇文档，按创建时间倒序展示。
	if rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, title FROM documents
		WHERE space_id = $1 AND deleted_at IS NULL AND is_folder = false AND created_at >= $2
		ORDER BY created_at DESC LIMIT 5
	`, spaceID, since); err == nil {
		// 确保结果集游标在退出前释放连接。
		defer rows.Close()
		// 逐行扫描新建文档精简条目，跳过扫描失败的行。
		for rows.Next() {
			var it DigestDocItem
			if rows.Scan(&it.ID, &it.Title) == nil {
				d.NewDocs = append(d.NewDocs, it)
			}
		}
	}

	// 查询已废弃或超过复核时间的最多 5 篇文档，按复核时间（空则回退更新时间）升序排列。
	if rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, title FROM documents
		WHERE space_id = $1 AND deleted_at IS NULL AND is_folder = false
		  AND (status = 'deprecated' OR (next_review_at IS NOT NULL AND next_review_at < now()))
		ORDER BY COALESCE(next_review_at, updated_at) ASC LIMIT 5
	`, spaceID); err == nil {
		// 确保结果集游标在退出前关闭。
		defer rows.Close()
		// 逐行扫描待复核文档并追加至结果切片。
		for rows.Next() {
			var it DigestDocItem
			if rows.Scan(&it.ID, &it.Title) == nil {
				d.StaleDocs = append(d.StaleDocs, it)
			}
		}
	}

	// 统计空间内状态为 open 或 claimed 的待补档需求总数；忽略统计失败。
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FROM doc_requests WHERE space_id = $1 AND status IN ('open', 'claimed')
	`, spaceID).Scan(&d.OpenReqCount)
	// 查询热度最高的最多 5 条待补档需求（按点赞人数降序、创建时间降序）。
	if rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, title FROM doc_requests
		WHERE space_id = $1 AND status IN ('open', 'claimed')
		ORDER BY array_length(upvote_user_ids, 1) DESC NULLS LAST, created_at DESC LIMIT 5
	`, spaceID); err == nil {
		// 确保游标在函数返回前关闭。
		defer rows.Close()
		// 逐行读取待补档条目并忽略扫描异常的行。
		for rows.Next() {
			var it DigestDocItem
			if rows.Scan(&it.ID, &it.Title) == nil {
				d.OpenRequests = append(d.OpenRequests, it)
			}
		}
	}

	// 盲区统计严格基于当前用户可见的会话（个人隐私不越权聚合），统计近 7 天未命中与点踩次数。
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE m.is_no_answer = true),
		       COUNT(*) FILTER (WHERE m.feedback = 'down')
		FROM qa_messages m JOIN qa_conversations c ON c.id = m.conversation_id
		WHERE m.role = 'assistant' AND c.user_id = $1 AND m.created_at >= $2
	`, actor.ID, since).Scan(&d.NoAnswerCount, &d.DownvoteCount)

	// 查询当前用户近 7 天未命中或点踩助手回复所对应的前序用户提问原文（最多 60 条）。
	if qRows, qErr := s.rt.Pool().Query(ctx, `
		SELECT u.content_md
		FROM qa_messages m
		JOIN qa_conversations c ON c.id = m.conversation_id
		JOIN qa_messages u ON u.conversation_id = m.conversation_id AND u.role = 'user' AND u.created_at <= m.created_at
		WHERE m.role = 'assistant' AND c.user_id = $1 AND m.created_at >= $2
		  AND (m.is_no_answer = true OR m.feedback = 'down')
		ORDER BY m.created_at DESC LIMIT 60
	`, actor.ID, since); qErr == nil {
		// 确保问答消息游标释放。
		defer qRows.Close()
		// 收集所有用户提问文本用于后续热词频次统计。
		texts := []string{}
		for qRows.Next() {
			var content string
			if qRows.Scan(&content) == nil {
				texts = append(texts, content)
			}
		}
		// 从提问文本中提取出现频次最高的最多 8 个盲区热词。
		d.BlindSpotTerms = extractHotTerms(texts, 8)
	}

	// 仅汇总本人打卡或该空间路线图内设为 roadmap 可见的共享打卡，按总时长降序取前 5 名。
	if lRows, lErr := s.rt.Pool().Query(ctx, `
		SELECT COALESCE(u.display_name, u.username, 'member'), COALESCE(SUM(c.duration_minutes), 0)::int, COUNT(*)::int
		FROM learning_checkins c
		JOIN roadmaps r ON r.id = c.roadmap_id
		LEFT JOIN users u ON u.id = c.user_id
		WHERE r.space_id = $1 AND c.checkin_date >= $2::date
		  AND (c.user_id = $3 OR c.visibility = 'roadmap')
		GROUP BY c.user_id, u.display_name, u.username
		ORDER BY SUM(c.duration_minutes) DESC
		LIMIT 5
	`, spaceID, since.Format("2006-01-02"), actor.ID); lErr == nil {
		// 确保打卡统计游标释放。
		defer lRows.Close()
		// 逐行汇总返回的前 5 名活跃学习者列表、累计分钟数与活跃人数。
		for lRows.Next() {
			var l DigestLearner
			if lRows.Scan(&l.DisplayName, &l.Minutes, &l.Count) == nil {
				d.TopLearners = append(d.TopLearners, l)
				// 累加当前返回的活跃学习者打卡总时长。
				d.CheckinMinutes += l.Minutes
				// 递增当前返回的活跃学习者人数（最多 5 人）。
				d.ActiveLearners++
			}
		}
	}
	// 返回聚合完成的周报结构体。
	return d, nil
}

// FormatWeeklyDigestText 将 WeeklyDigest 格式化为适合群机器人推送的简洁文本。
func FormatWeeklyDigestText(d WeeklyDigest) string {
	// 使用 strings.Builder 逐步拼接多行通知文案。
	var b strings.Builder
	// 写入周报标题行，包含空间名称与统计日期区间。
	fmt.Fprintf(&b, "[SynapWiki 每周知识速递] %s (%s ~ %s)\n", d.SpaceName, d.PeriodStart, d.PeriodEnd)
	// 写入文档新增、更新及待复核过期数量的摘要行。
	fmt.Fprintf(&b, "• 新增文档 %d 篇｜更新 %d 篇｜待复核过期 %d 篇\n", d.NewDocsCount, d.UpdatedCount, d.StaleCount)
	// 写入待补档需求数量以及本周学习打卡时长和活跃人数摘要行。
	fmt.Fprintf(&b, "• 待补档需求 %d 条｜本周打卡 %d 分钟（%d 人活跃）\n", d.OpenReqCount, d.CheckinMinutes, d.ActiveLearners)
	// 存在盲区热词时追加热词及其频次明细。
	if len(d.BlindSpotTerms) > 0 {
		// 预分配与热词数等容的格式化切片。
		terms := make([]string, 0, len(d.BlindSpotTerms))
		// 将每个热词格式化为 "热词(次数)" 形式。
		for _, t := range d.BlindSpotTerms {
			terms = append(terms, fmt.Sprintf("%s(%d)", t.Tag, t.Count))
		}
		// 用顿号连接所有热词后写入摘要行。
		fmt.Fprintf(&b, "• 知识盲区热词：%s\n", strings.Join(terms, "、"))
	}
	// 存在待复核文档时追加标题提醒列表。
	if len(d.StaleDocs) > 0 {
		// 预分配与待复核文档数等容的标题切片。
		titles := make([]string, 0, len(d.StaleDocs))
		// 提取每篇待复核文档的标题。
		for _, doc := range d.StaleDocs {
			titles = append(titles, doc.Title)
		}
		// 用顿号连接标题列表后写入提醒行。
		fmt.Fprintf(&b, "• 待复核提醒：%s\n", strings.Join(titles, "、"))
	}
	// 去除末尾多余空白和换行后返回最终文本。
	return strings.TrimSpace(b.String())
}

// WeeklyDigest 返回空间近 7 天知识速递与盲区报告。
func (h *Handler) WeeklyDigest(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 INVALID_ID。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用服务层生成当前操作者视角下的周报数据。
	d, err := h.svc.WeeklyDigest(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		// 将业务错误映射为对应 HTTP 状态码响应。
		writeErr(w, r, err)
		return
	}
	// 以 200 OK 返回周报 JSON 数据。
	httpx.Data(w, http.StatusOK, d)
}

// PushWeeklyDigest 由空间管理员手动将本周速递推送至已配置的 IM Webhook。
func (h *Handler) PushWeeklyDigest(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析目标空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 INVALID_ID。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 解析空间信息及当前用户的成员身份，确认访问权。
	sp, member, err := h.svc.spaces.ResolveAccess(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		// 空间不存在或无权访问时返回 404 NOT_FOUND。
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "空间不存在")
		return
	}
	// 校验当前用户是否具备空间管理权限。
	if !space.CanManage(actorFrom(r), space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		// 权限不足时返回 403 FORBIDDEN。
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "需要空间管理权限")
		return
	}
	// 校验出站通知回调是否已注入（对应 BOT_NOTIFY_WEBHOOK_URL 配置）。
	if h.notify == nil {
		// 未配置 Webhook 时返回 400 WEBHOOK_NOT_CONFIGURED。
		httpx.Error(w, r, http.StatusBadRequest, "WEBHOOK_NOT_CONFIGURED", "尚未配置 BOT_NOTIFY_WEBHOOK_URL")
		return
	}
	// 生成目标空间的本周知识速递聚合数据。
	d, err := h.svc.WeeklyDigest(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		// 将服务层错误转换为标准 HTTP 错误响应。
		writeErr(w, r, err)
		return
	}
	// 将周报结构体格式化为群机器人推送纯文本。
	text := FormatWeeklyDigestText(d)
	// 调用通知回调发送速递消息。
	h.notify(text)
	// 记录手动推送每周知识速递的集成类审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "digest.push",
		ResourceType: "space",
		ResourceID:   spaceID.String(),
		ResourceName: sp.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "推送每周知识速递至 IM",
	})
	// 返回推送成功标志及实际发送的文本内容。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true, "text": text})
}

var (
	// digestMu 保护 lastDigestAt 的并发读写互斥锁。
	digestMu sync.Mutex
	// lastDigestAt 记录进程内最近一次触发全局每周速递推送的时间戳。
	lastDigestAt time.Time
)

// StartWeeklyDigestScheduler 每 6 小时检查一次，在配置了通知 Webhook 时最多每周向群推送一次团队空间知识速递（单次最多取 20 个 team 空间）。
func (s *Service) StartWeeklyDigestScheduler(ctx context.Context, notify func(text string)) {
	// 未配置通知回调时直接退出，不启动后台协程。
	if notify == nil {
		return
	}
	// 启动后台 goroutine 周期性检查并触发每周速递推送。
	go func() {
		// 启动后延迟 5 分钟再执行首次检查，避开服务启动初期高峰；若期间上下文取消则立即退出。
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
		// 首次延迟结束后尝试发送一次每周速递。
		s.trySendWeeklyDigests(ctx, notify)
		// 创建每 6 小时触发一次的定时器并在协程退出时释放。
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		// 持续监听上下文取消或定时触发事件。
		for {
			select {
			case <-ctx.Done():
				// 上下文已取消，停止调度循环。
				return
			case <-ticker.C:
				// 定时到达，再次尝试发送每周速递。
				s.trySendWeeklyDigests(ctx, notify)
			}
		}
	}()
}

// trySendWeeklyDigests 在满足数据库就绪且距上次发送满 7 天时，遍历最多 20 个团队空间并推送知识速递。
func (s *Service) trySendWeeklyDigests(ctx context.Context, notify func(text string)) {
	// 运行时未初始化、未就绪或连接池为空时直接跳过本轮执行。
	if s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	// 加锁检查并更新上次推送时间，防止多轮检查并发或 7 天内重复推送。
	digestMu.Lock()
	if !lastDigestAt.IsZero() && time.Since(lastDigestAt) < 7*24*time.Hour {
		// 距上次发送不足 7 天，解锁并提前返回。
		digestMu.Unlock()
		return
	}
	// 提前写入本次推送时间占位，避免后续查询期间重复触发。
	lastDigestAt = time.Now()
	digestMu.Unlock()

	// 查询最早创建的最多 20 个 team 类型空间及其所有者 ID。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, owner_id FROM spaces WHERE space_type = 'team' ORDER BY created_at ASC LIMIT 20
	`)
	if err != nil {
		// 查询失败时记录告警日志并返回（lastDigestAt 已更新，本周期不重试）。
		slog.Warn("weekly digest list team spaces failed", "err", err)
		return
	}
	// pair 临时存放单个团队空间的标识与所有者标识，以便先关闭游标再逐个聚合。
	type pair struct {
		// id 团队空间的 UUID 标识。
		id uuid.UUID
		// owner 团队空间所有者的用户 UUID。
		owner uuid.UUID
	}
	// 缓存查询结果切片。
	list := []pair{}
	// 逐行读取空间与所有者标识，跳过扫描失败的行。
	for rows.Next() {
		var p pair
		if rows.Scan(&p.id, &p.owner) == nil {
			list = append(list, p)
		}
	}
	// 主动关闭游标以在后续逐空间查询前释放数据库连接。
	rows.Close()
	// 以空间所有者身份（全局角色标记为 member）生成周报并推送文本。
	for _, p := range list {
		if d, err := s.WeeklyDigest(ctx, space.Actor{ID: p.owner, GlobalRole: "member"}, p.id); err == nil {
			notify(FormatWeeklyDigestText(d))
		}
	}
}
