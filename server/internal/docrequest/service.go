// Package docrequest 实现空间「求补档」协同流程、知识洞察聚合与每周知识速递。
package docrequest

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	// ErrNotFound 表示目标求补档条目或空间不存在，或当前用户无权访问。
	ErrNotFound = errors.New("doc request not found")
	// ErrForbidden 表示当前用户缺乏执行写操作或管理操作的权限。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 表示请求参数不符合约束（如标题去空白后为空）。
	ErrInvalid = errors.New("invalid request")
)

// RequestView 表示单条「求补档」协同条目。
type RequestView struct {
	// ID 求补档条目的 UUID 标识。
	ID uuid.UUID `json:"id"`
	// SpaceID 所属知识空间的 UUID 标识。
	SpaceID uuid.UUID `json:"space_id"`
	// Title 求补档标题。
	Title string `json:"title"`
	// Description 可选的求补档补充说明；未填写或为空白时为 nil。
	Description *string `json:"description"`
	// RequesterID 发起人的用户 UUID。
	RequesterID uuid.UUID `json:"requester_id"`
	// AssigneeID 认领人的用户 UUID；未认领时为 nil。
	AssigneeID *uuid.UUID `json:"assignee_id"`
	// Status 条目状态，业务取值为 open（待认领）、claimed（已认领）、resolved（已解决）。
	Status string `json:"status"`
	// UpvoteUserIDs 已点赞用户的 UUID 列表；空值归一化为空切片而非 nil。
	UpvoteUserIDs []uuid.UUID `json:"upvote_user_ids"`
	// UpvoteCount 点赞总人数，由 UpvoteUserIDs 长度派生。
	UpvoteCount int `json:"upvote_count"`
	// ResolvedDocID 关联的解决文档 UUID；未解决或未关联文档时为 nil。
	ResolvedDocID *uuid.UUID `json:"resolved_doc_id"`
	// CreatedAt 创建时间。
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt 最近更新时间。
	UpdatedAt time.Time `json:"updated_at"`
}

// TagCount 标签热度项。
type TagCount struct {
	// Tag 标签名称或提取出的热词文本。
	Tag string `json:"tag"`
	// Count 该标签或热词出现的累计次数。
	Count int64 `json:"count"`
}

// SpaceInsights 团队知识洞察聚合。
type SpaceInsights struct {
	// DocCount 空间内未删除且非目录的文档总数（单位：篇）。
	DocCount int64 `json:"doc_count"`
	// StaleDocCount 空间内已废弃（deprecated）或超过复核时间的未删除非目录文档数（单位：篇）。
	StaleDocCount int64 `json:"stale_doc_count"`
	// OpenRequestCount 空间内状态为 open 或 claimed 的求补档条目数。
	OpenRequestCount int64 `json:"open_request_count"`
	// NoAnswerCount 当前用户在个人全部历史问答会话中未命中答案（is_no_answer = true）的助手消息数。
	NoAnswerCount int64 `json:"no_answer_count"`
	// DownvoteCount 当前用户在个人全部历史问答会话中被点踩（feedback = 'down'）的助手消息数。
	DownvoteCount int64 `json:"downvote_count"`
	// TopTags 空间内未删除文档中频次最高的前 10 个标签。
	TopTags []TagCount `json:"top_tags"`
	// TopTerms 从当前用户未命中或点踩问题中提取的最多 12 个高频热词。
	TopTerms []TagCount `json:"top_terms"`
}

var (
	// reHotTerm 匹配英文技术词（字母开头、总长 3~32 个字母数字或 _.-）或连续 2~8 个汉字词组。
	reHotTerm = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_.-]{2,31}|[\p{Han}]{2,8}`)
	// hotStopset 过滤常见中英文无意义停用词（按小写键匹配）。
	hotStopset = map[string]bool{
		"the": true, "and": true, "for": true, "with": true, "from": true,
		"this": true, "that": true, "what": true, "how": true, "error": true,
		"怎么": true, "如何": true, "为什么": true, "什么": true, "请问": true, "一下": true, "报错": true,
	}
)

// extractHotTerms 从未命中或点踩的问题文本中提取高频报错/技术热词。
func extractHotTerms(texts []string, limit int) []TagCount {
	// 按保留原始大小写的词形累计出现次数。
	counts := map[string]int64{}
	// 遍历每条问题文本并提取全部匹配词条。
	for _, raw := range texts {
		for _, tok := range reHotTerm.FindAllString(raw, -1) {
			// 去掉词首尾残留的点、短横线与下划线。
			norm := strings.Trim(tok, ".-_")
			// 转小写仅用于停用词字典判断。
			key := strings.ToLower(norm)
			// 丢弃修剪后长度不足 2 个字符或命中停用词表的词条。
			if len([]rune(norm)) < 2 || hotStopset[key] {
				continue
			}
			// 累计合法热词频次。
			counts[norm]++
		}
	}
	// 预分配输出切片并将词频映射转为 TagCount 列表。
	out := make([]TagCount, 0, len(counts))
	for k, v := range counts {
		out = append(out, TagCount{Tag: k, Count: v})
	}
	// 按出现次数降序排列；次数相同时按词条字典序升序保持结果稳定。
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Tag < out[j].Tag
	})
	// 若指定了正数上限且结果超出上限，则截断返回前 limit 项。
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	// 返回排序及截断后的热词列表。
	return out
}

// ToggleUpvote 纯逻辑切换点赞用户列表。
func ToggleUpvote(list []uuid.UUID, userID uuid.UUID) []uuid.UUID {
	// 预分配新切片容量，避免原地修改入参底层数组。
	out := make([]uuid.UUID, 0, len(list)+1)
	// 记录目标用户是否原本已在点赞列表中。
	found := false
	// 遍历现有列表，移除匹配的 userID，保留其余用户。
	for _, id := range list {
		if id == userID {
			found = true
			continue
		}
		out = append(out, id)
	}
	// 若此前未点赞，则将当前用户追加至列表末尾。
	if !found {
		out = append(out, userID)
	}
	// 返回切换后的新点赞列表。
	return out
}

// Service 管理 doc_requests 与空间知识洞察。
type Service struct {
	// rt 平台运行时对象，用于获取 PostgreSQL 连接池及就绪状态。
	rt *runtime.Runtime
	// spaces 空间服务，用于校验访问、写入及管理权限。
	spaces *space.Service
}

// NewService 创建求补档与知识洞察业务服务实例。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	return &Service{rt: rt, spaces: spaces}
}

// List 查询指定空间下的求补档条目列表（按点赞数降序、创建时间降序，最多 100 条）。
func (s *Service) List(ctx context.Context, actor space.Actor, spaceID uuid.UUID) ([]RequestView, error) {
	// 校验操作者对目标空间具有可读权限。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, ErrNotFound
	}
	// 按点赞数组长度降序（空值排后）和创建时间降序查询最多 100 条求补档记录。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, space_id, title, description, requester_id, assignee_id, status,
		       upvote_user_ids, resolved_doc_id, created_at, updated_at
		FROM doc_requests WHERE space_id = $1 ORDER BY array_length(upvote_user_ids, 1) DESC NULLS LAST, created_at DESC LIMIT 100
	`, spaceID)
	if err != nil {
		return nil, err
	}
	// 确保结果集游标在退出时关闭。
	defer rows.Close()
	// 初始化为空切片，确保无记录时 JSON 序列化为 [] 而非 null。
	out := []RequestView{}
	// 逐行扫描并转换求补档视图对象。
	for rows.Next() {
		v, err := scanReq(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	// 返回记录列表及迭代过程可能产生的错误。
	return out, rows.Err()
}

// Create 在指定空间发起一条新的求补档条目，并默认由发起人点赞一次。
func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, title, description string) (RequestView, error) {
	// 校验操作者可访问目标空间。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return RequestView{}, ErrNotFound
	}
	// 去除标题首尾空白并校验非空。
	t := strings.TrimSpace(title)
	if t == "" {
		return RequestView{}, ErrInvalid
	}
	// 补充说明去除空白后非空才写入数据库，否则存为 NULL。
	var desc *string
	if d := strings.TrimSpace(description); d != "" {
		desc = &d
	}
	// 插入新条目并将发起人加入 upvote_user_ids 初始数组，返回完整记录。
	row := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO doc_requests (space_id, title, description, requester_id, upvote_user_ids)
		VALUES ($1, $2, $3, $4, ARRAY[$4]::uuid[])
		RETURNING id, space_id, title, description, requester_id, assignee_id, status,
		          upvote_user_ids, resolved_doc_id, created_at, updated_at
	`, spaceID, t, desc, actor.ID)
	// 扫描并返回创建的求补档视图。
	return scanReq(row)
}

// ToggleUpvote 切换当前用户对指定求补档条目的点赞状态。
func (s *Service) ToggleUpvote(ctx context.Context, actor space.Actor, reqID uuid.UUID) (RequestView, error) {
	// 校验条目存在且当前用户有权访问其所属空间。
	spaceID, err := s.lookupReadableSpace(ctx, actor, reqID)
	if err != nil {
		return RequestView{}, err
	}
	// 仅复用权限校验结果，此处无需进一步使用 spaceID。
	_ = spaceID
	// 读取条目当前的点赞用户 ID 列表。
	var cur []uuid.UUID
	if err := s.rt.Pool().QueryRow(ctx, `SELECT upvote_user_ids FROM doc_requests WHERE id = $1`, reqID).Scan(&cur); err != nil {
		return RequestView{}, ErrNotFound
	}
	// 通过纯函数计算切换后的点赞用户列表。
	next := ToggleUpvote(cur, actor.ID)
	// 写回最新点赞列表并刷新 updated_at，同时返回更新后的记录。
	row := s.rt.Pool().QueryRow(ctx, `
		UPDATE doc_requests SET upvote_user_ids = $2, updated_at = now() WHERE id = $1
		RETURNING id, space_id, title, description, requester_id, assignee_id, status,
		          upvote_user_ids, resolved_doc_id, created_at, updated_at
	`, reqID, next)
	// 扫描并返回更新后的求补档视图。
	return scanReq(row)
}

// Claim 由有空间写权限的成员认领求补档条目，将其指派给自己并置为 claimed 状态。
func (s *Service) Claim(ctx context.Context, actor space.Actor, reqID uuid.UUID) (RequestView, error) {
	// 校验条目存在且当前用户对所属空间具有写入权限。
	if _, err := s.lookupWritableSpace(ctx, actor, reqID); err != nil {
		return RequestView{}, err
	}
	// 更新认领人为当前用户并将状态置为 claimed，返回完整记录。
	row := s.rt.Pool().QueryRow(ctx, `
		UPDATE doc_requests SET assignee_id = $2, status = 'claimed', updated_at = now() WHERE id = $1
		RETURNING id, space_id, title, description, requester_id, assignee_id, status,
		          upvote_user_ids, resolved_doc_id, created_at, updated_at
	`, reqID, actor.ID)
	// 扫描并返回更新后的求补档视图。
	return scanReq(row)
}

// Resolve 由有空间写权限的成员将求补档条目标记为已解决，并可选关联产出文档 ID。
func (s *Service) Resolve(ctx context.Context, actor space.Actor, reqID uuid.UUID, resolvedDocID *uuid.UUID) (RequestView, error) {
	// 校验条目存在且当前用户对所属空间具有写入权限。
	if _, err := s.lookupWritableSpace(ctx, actor, reqID); err != nil {
		return RequestView{}, err
	}
	// 写入关联解决文档 ID 并将状态置为 resolved，返回完整记录。
	row := s.rt.Pool().QueryRow(ctx, `
		UPDATE doc_requests SET resolved_doc_id = $2, status = 'resolved', updated_at = now() WHERE id = $1
		RETURNING id, space_id, title, description, requester_id, assignee_id, status,
		          upvote_user_ids, resolved_doc_id, created_at, updated_at
	`, reqID, resolvedDocID)
	// 扫描并返回更新后的求补档视图。
	return scanReq(row)
}

// Update 更新求补档标题或说明（仅发起人或空间管理员）。
func (s *Service) Update(ctx context.Context, actor space.Actor, reqID uuid.UUID, title, description *string) (RequestView, error) {
	// 定义查询原条目字段的局部变量。
	var (
		spaceID     uuid.UUID
		requesterID uuid.UUID
		curTitle    string
		curDesc     *string
	)
	// 查询目标求补档条目的所属空间、发起人及当前标题和说明。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id, requester_id, title, description FROM doc_requests WHERE id = $1`, reqID).Scan(&spaceID, &requesterID, &curTitle, &curDesc); err != nil {
		return RequestView{}, ErrNotFound
	}
	// 解析所属空间及当前用户的成员信息以校验访问权限。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return RequestView{}, ErrNotFound
	}
	// 仅允许发起人本人或具备空间管理权限的成员修改。
	if requesterID != actor.ID && !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return RequestView{}, ErrForbidden
	}
	// 若传入了 title 字段，去空白后必须非空。
	if title != nil {
		t := strings.TrimSpace(*title)
		if t == "" {
			return RequestView{}, ErrInvalid
		}
		curTitle = t
	}
	// 若传入了 description 字段，空白串清空为 nil，否则写入去空白后的文本。
	if description != nil {
		d := strings.TrimSpace(*description)
		if d == "" {
			curDesc = nil
		} else {
			curDesc = &d
		}
	}
	// 持久化更新后的标题与说明，同时刷新 updated_at 并返回最新记录。
	row := s.rt.Pool().QueryRow(ctx, `
		UPDATE doc_requests SET title = $2, description = $3, updated_at = now() WHERE id = $1
		RETURNING id, space_id, title, description, requester_id, assignee_id, status,
		          upvote_user_ids, resolved_doc_id, created_at, updated_at
	`, reqID, curTitle, curDesc)
	// 扫描并返回更新后的求补档视图。
	return scanReq(row)
}

// Delete 删除求补档条目（仅发起人或空间管理员）。
func (s *Service) Delete(ctx context.Context, actor space.Actor, reqID uuid.UUID) error {
	// 定义接收空间与发起人标识的局部变量。
	var (
		spaceID     uuid.UUID
		requesterID uuid.UUID
	)
	// 查询目标求补档的所属空间和发起人。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id, requester_id FROM doc_requests WHERE id = $1`, reqID).Scan(&spaceID, &requesterID); err != nil {
		return ErrNotFound
	}
	// 校验当前用户是否能够访问该条目所属空间。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return ErrNotFound
	}
	// 仅允许发起人本人或具备空间管理权限的成员删除。
	if requesterID != actor.ID && !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return ErrForbidden
	}
	// 从数据库物理删除指定求补档记录并返回执行错误（若有）。
	_, err = s.rt.Pool().Exec(ctx, `DELETE FROM doc_requests WHERE id = $1`, reqID)
	return err
}

// Insights 聚合指定空间的文档健康度、待补档数、高频标签及当前用户问答盲区统计。
func (s *Service) Insights(ctx context.Context, actor space.Actor, spaceID uuid.UUID) (SpaceInsights, error) {
	// 校验当前操作者对目标空间具有可读权限。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return SpaceInsights{}, ErrNotFound
	}
	// 初始化洞察响应结构，保证切片字段默认为 [] 而非 nil。
	ins := SpaceInsights{TopTags: []TagCount{}, TopTerms: []TagCount{}}
	// 统计空间内未删除非目录文档总数以及废弃/过期未复核文档数；忽略单条查询错误。
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE deleted_at IS NULL AND is_folder = false),
		       COUNT(*) FILTER (WHERE deleted_at IS NULL AND is_folder = false AND (status = 'deprecated' OR (next_review_at IS NOT NULL AND next_review_at < now())))
		FROM documents WHERE space_id = $1
	`, spaceID).Scan(&ins.DocCount, &ins.StaleDocCount)
	// 统计空间内状态为 open 或 claimed 的求补档条目数；忽略单条查询错误。
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FROM doc_requests WHERE space_id = $1 AND status IN ('open', 'claimed')
	`, spaceID).Scan(&ins.OpenRequestCount)
	// 统计当前用户个人全部历史会话中未命中答案及被点踩的助手回复数（不按空间过滤）。
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE m.is_no_answer = true),
		       COUNT(*) FILTER (WHERE m.feedback = 'down')
		FROM qa_messages m JOIN qa_conversations c ON c.id = m.conversation_id
		WHERE m.role = 'assistant' AND c.user_id = $1
	`, actor.ID).Scan(&ins.NoAnswerCount, &ins.DownvoteCount)

	// 展开空间内未删除文档的标签数组，统计频次最高的前 10 个标签。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT t.tag, COUNT(*) AS cnt
		FROM documents d, unnest(d.tags) AS t(tag)
		WHERE d.space_id = $1 AND d.deleted_at IS NULL
		GROUP BY t.tag
		ORDER BY cnt DESC
		LIMIT 10
	`, spaceID)
	if err == nil {
		// 查询成功时确保游标关闭并收集标签热度条目。
		defer rows.Close()
		for rows.Next() {
			var tc TagCount
			if err := rows.Scan(&tc.Tag, &tc.Count); err == nil {
				ins.TopTags = append(ins.TopTags, tc)
			}
		}
	}
	// 查询当前用户历史问答中未命中或点踩回复对应的前序用户提问原文（最多 60 条）。
	qRows, qErr := s.rt.Pool().Query(ctx, `
		SELECT u.content_md
		FROM qa_messages m
		JOIN qa_conversations c ON c.id = m.conversation_id
		JOIN qa_messages u ON u.conversation_id = m.conversation_id AND u.role = 'user' AND u.created_at <= m.created_at
		WHERE m.role = 'assistant' AND c.user_id = $1
		  AND (m.is_no_answer = true OR m.feedback = 'down')
		ORDER BY m.created_at DESC
		LIMIT 60
	`, actor.ID)
	if qErr == nil {
		// 查询成功时确保游标关闭并汇总提问文本。
		defer qRows.Close()
		texts := []string{}
		for qRows.Next() {
			var content string
			if err := qRows.Scan(&content); err == nil {
				texts = append(texts, content)
			}
		}
		// 从提问文本中提取出现频次最高的最多 12 个热词。
		ins.TopTerms = extractHotTerms(texts, 12)
	}
	// 返回聚合完成的知识洞察结果。
	return ins, nil
}

// lookupReadableSpace 查找求补档条目所属空间并校验当前用户具有读取权限。
func (s *Service) lookupReadableSpace(ctx context.Context, actor space.Actor, reqID uuid.UUID) (uuid.UUID, error) {
	// 查询求补档条目关联的空间 ID。
	var spaceID uuid.UUID
	if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM doc_requests WHERE id = $1`, reqID).Scan(&spaceID); err != nil {
		return uuid.Nil, ErrNotFound
	}
	// 校验当前用户是否有权访问该空间。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return uuid.Nil, ErrNotFound
	}
	// 返回通过校验的空间 ID。
	return spaceID, nil
}

// lookupWritableSpace 查找求补档条目所属空间并校验当前用户具有写入权限。
func (s *Service) lookupWritableSpace(ctx context.Context, actor space.Actor, reqID uuid.UUID) (uuid.UUID, error) {
	// 先确认条目存在且空间对当前用户可读。
	spaceID, err := s.lookupReadableSpace(ctx, actor, reqID)
	if err != nil {
		return uuid.Nil, err
	}
	// 获取空间完整元数据与当前用户成员角色。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return uuid.Nil, ErrNotFound
	}
	// 检查当前用户是否满足该空间的写入权限要求。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return uuid.Nil, ErrForbidden
	}
	// 返回通过写权限校验的空间 ID。
	return spaceID, nil
}

// scanner 抽象 pgx.Row 与 pgx.Rows 的公共 Scan 方法，便于 scanReq 复用。
type scanner interface{ Scan(dest ...any) error }

// scanReq 将数据库行扫描为 RequestView，并规范化点赞数组与点赞计数。
func scanReq(row scanner) (RequestView, error) {
	var v RequestView
	// 按查询列顺序映射到视图结构体字段。
	err := row.Scan(
		&v.ID, &v.SpaceID, &v.Title, &v.Description, &v.RequesterID, &v.AssigneeID, &v.Status,
		&v.UpvoteUserIDs, &v.ResolvedDocID, &v.CreatedAt, &v.UpdatedAt,
	)
	// 未查到记录时转换为领域错误 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return RequestView{}, ErrNotFound
	}
	// 将 nil 切片归一化为空切片，避免 JSON 响应出现 null。
	if v.UpvoteUserIDs == nil {
		v.UpvoteUserIDs = []uuid.UUID{}
	}
	// 计算派生字段点赞总人数。
	v.UpvoteCount = len(v.UpvoteUserIDs)
	// 返回扫描后的视图及原始扫描错误（若有）。
	return v, err
}

// Handler 暴露求补档与知识洞察 HTTP 接口。
type Handler struct {
	// svc 求补档与知识洞察核心业务服务。
	svc *Service
	// audit 可选审计日志服务，用于记录创建、更新、删除及推送操作。
	audit *audit.Service
	// notify 可选异步出站通知回调（如 IM 机器人 Webhook），未配置时为 nil。
	notify func(text string)
}

// NewHandler 创建绑定业务服务的 HTTP 处理器实例。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) { h.audit = svc }

// SetNotifier 注入可选异步出站通知回调（例如 IM 机器人 Webhook）。
func (h *Handler) SetNotifier(fn func(text string)) { h.notify = fn }

// actorFrom 从请求上下文中提取当前登录用户并构造 space.Actor。
func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// List 返回指定空间下的求补档条目列表。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 INVALID_ID。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用服务层查询该空间的求补档列表。
	items, err := h.svc.List(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		// 映射业务错误为 HTTP 状态码响应。
		writeErr(w, r, err)
		return
	}
	// 以 200 OK 返回条目数组。
	httpx.Data(w, http.StatusOK, items)
}

// Create 解析请求体并在指定空间创建新的求补档条目，同时记录审计日志与触发通知。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 INVALID_ID。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 定义创建求补档请求的 JSON 载荷结构。
	var in struct {
		// Title 求补档标题（必填，去空白后不能为空）。
		Title string `json:"title"`
		// Description 求补档补充说明（可选）。
		Description string `json:"description"`
	}
	// 反序列化请求体 JSON。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// JSON 解析失败时返回 400 INVALID_JSON。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层创建求补档记录。
	v, err := h.svc.Create(r.Context(), actorFrom(r), spaceID, in.Title, in.Description)
	if err != nil {
		// 映射业务错误为 HTTP 状态码响应。
		writeErr(w, r, err)
		return
	}
	// 记录发起求补档的文档类审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "doc_request.create",
		ResourceType: "doc_request",
		ResourceID:   v.ID.String(),
		ResourceName: v.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "发起求补档 " + v.Title,
	})
	// 若配置了出站通知回调，推送新求补档提醒文本。
	if h.notify != nil {
		h.notify("[SynapWiki] 新求补档：" + v.Title)
	}
	// 以 201 Created 返回新建的求补档条目。
	httpx.Data(w, http.StatusCreated, v)
}

// Update 更新指定求补档条目的标题或补充说明并记录审计日志。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析求补档条目 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 INVALID_ID。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "请求标识无效")
		return
	}
	// 定义部分更新请求的 JSON 载荷结构（nil 表示未传入、保持原值）。
	var in struct {
		// Title 可选的新标题；传入后去空白不可为空。
		Title *string `json:"title"`
		// Description 可选的新说明；传入空白串表示清空说明。
		Description *string `json:"description"`
	}
	// 反序列化请求体 JSON。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// JSON 解析失败时返回 400 INVALID_JSON。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层校验权限并执行更新。
	v, err := h.svc.Update(r.Context(), actorFrom(r), id, in.Title, in.Description)
	if err != nil {
		// 映射业务错误为 HTTP 状态码响应。
		writeErr(w, r, err)
		return
	}
	// 记录更新求补档的文档类审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "doc_request.update",
		ResourceType: "doc_request",
		ResourceID:   v.ID.String(),
		ResourceName: v.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新求补档 " + v.Title,
	})
	// 以 200 OK 返回更新后的求补档条目。
	httpx.Data(w, http.StatusOK, v)
}

// Delete 删除指定求补档条目并记录审计日志。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析求补档条目 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 INVALID_ID。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "请求标识无效")
		return
	}
	// 调用服务层校验权限并删除记录。
	if err := h.svc.Delete(r.Context(), actorFrom(r), id); err != nil {
		// 映射业务错误为 HTTP 状态码响应。
		writeErr(w, r, err)
		return
	}
	// 记录删除求补档的文档类审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "doc_request.delete",
		ResourceType: "doc_request",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除求补档",
	})
	// 以 200 OK 返回删除成功标志。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Upvote 切换当前用户对指定求补档条目的点赞状态。
func (h *Handler) Upvote(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析求补档条目 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 INVALID_ID。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "请求标识无效")
		return
	}
	// 调用服务层切换点赞状态。
	v, err := h.svc.ToggleUpvote(r.Context(), actorFrom(r), id)
	if err != nil {
		// 映射业务错误为 HTTP 状态码响应。
		writeErr(w, r, err)
		return
	}
	// 以 200 OK 返回更新后的求补档条目。
	httpx.Data(w, http.StatusOK, v)
}

// Claim 认领指定的求补档条目。
func (h *Handler) Claim(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析求补档条目 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 INVALID_ID。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "请求标识无效")
		return
	}
	// 调用服务层将条目认领给当前用户。
	v, err := h.svc.Claim(r.Context(), actorFrom(r), id)
	if err != nil {
		// 映射业务错误为 HTTP 状态码响应。
		writeErr(w, r, err)
		return
	}
	// 以 200 OK 返回更新后的求补档条目。
	httpx.Data(w, http.StatusOK, v)
}

// Resolve 将指定求补档条目标记为已解决，支持可选关联文档 ID。
func (h *Handler) Resolve(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析求补档条目 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 INVALID_ID。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "请求标识无效")
		return
	}
	// 定义解决请求的 JSON 载荷结构。
	var in struct {
		// ResolvedDocID 可选的关联解决文档 UUID。
		ResolvedDocID *uuid.UUID `json:"resolved_doc_id"`
	}
	// 尝试解码请求体并忽略错误，允许客户端不传 JSON 请求体。
	_ = json.NewDecoder(r.Body).Decode(&in)
	// 调用服务层完成解决状态更新。
	v, err := h.svc.Resolve(r.Context(), actorFrom(r), id, in.ResolvedDocID)
	if err != nil {
		// 映射业务错误为 HTTP 状态码响应。
		writeErr(w, r, err)
		return
	}
	// 以 200 OK 返回更新后的求补档条目。
	httpx.Data(w, http.StatusOK, v)
}

// Insights 返回指定空间的知识洞察统计数据。
func (h *Handler) Insights(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 INVALID_ID。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用服务层计算空间知识洞察。
	ins, err := h.svc.Insights(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		// 映射业务错误为 HTTP 状态码响应。
		writeErr(w, r, err)
		return
	}
	// 以 200 OK 返回洞察聚合结果。
	httpx.Data(w, http.StatusOK, ins)
}

// writeErr 将 docrequest 包的业务错误统一映射为标准 HTTP 错误响应。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		// 条目或空间不存在，或无读取权限时返回 404。
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "求补档条目或空间不存在")
	case errors.Is(err, ErrForbidden):
		// 缺少写权限或管理权限时返回 403。
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权执行该操作")
	case errors.Is(err, ErrInvalid):
		// 参数校验不通过（当前为标题为空）时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "标题不能为空")
	default:
		// 未知错误记录带 request_id 的错误日志并返回 500。
		slog.Error("docrequest error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
