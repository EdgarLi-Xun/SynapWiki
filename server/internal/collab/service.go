// Package collab 提供双链同步与反链查询、文档版本快照与差异比对、划词评审评论及 Frontmatter 数据库视图的服务与 HTTP 处理器。
package collab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 包级哨兵错误与正则匹配器定义。
var (
	// ErrNotFound 表示目标资源不存在或当前主体无权访问。
	ErrNotFound = errors.New("not found")
	// ErrForbidden 表示当前主体无权执行当前操作。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 表示请求参数校验未通过。
	ErrInvalid = errors.New("invalid request")
	// reWikiLink 匹配 [[目标]] 或 [[目标|显示文本]] 形式的双链语法。
	reWikiLink = regexp.MustCompile(`\[\[([^\]|]+)(?:\|([^\]]+))?\]\]`)
	// reMention 匹配评论中的 @username 提及（2 至 32 位字母、数字、下划线、点或连字符）。
	reMention = regexp.MustCompile(`@([a-zA-Z0-9_.-]{2,32})`)
)

// WikiLinkRef 描述提取出的双链引用。
type WikiLinkRef struct {
	// Target 为双链指向的目标文档 slug 或标题。
	Target string
	// Anchor 为双链显示锚文本；原语法未指定时回退为 Target。
	Anchor string
}

// DiffLine 描述逐行 Diff 输出。
type DiffLine struct {
	// Type 为差异行类型：same（未变更）、add（新增）或 del（删除）。
	Type string `json:"type"` // same | add | del
	// Text 为该差异行对应的原始文本内容。
	Text string `json:"text"`
}

// ExtractWikiLinks 提取正文中的 [[WikiLink]]（自动跳过代码块）。
func ExtractWikiLinks(md string) []WikiLinkRef {
	// seen 以小写目标为键记录已提取的双链，避免重复返回。
	seen := map[string]bool{}
	// out 收集去重后的双链引用结果，初始化为空切片以保持 JSON 序列化为 []。
	out := []WikiLinkRef{}
	// inCode 标记当前扫描行是否处于围栏代码块内部。
	inCode := false
	// 统一 CRLF 为 LF 后逐行扫描 Markdown 正文。
	for _, line := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		// 遇到围栏代码标识（```）时翻转代码块状态并跳过该行。
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inCode = !inCode
			continue
		}
		// 处于代码块内的文本不解析双链。
		if inCode {
			continue
		}
		// 在当前行内查找全部匹配的双链子串。
		for _, m := range reWikiLink.FindAllStringSubmatch(line, -1) {
			// 去除目标文本首尾空白。
			target := strings.TrimSpace(m[1])
			// 忽略目标为空的无效双链。
			if target == "" {
				continue
			}
			// 统一转为小写用于大小写无关去重。
			key := strings.ToLower(target)
			// 已提取过同一目标时跳过重复项。
			if seen[key] {
				continue
			}
			// 标记当前目标已收集。
			seen[key] = true
			// 去除可选显示文本首尾空白。
			anchor := strings.TrimSpace(m[2])
			// 未填写显示文本时默认复用目标名称作为锚文本。
			if anchor == "" {
				anchor = target
			}
			// 追加提取出的双链引用。
			out = append(out, WikiLinkRef{Target: target, Anchor: anchor})
		}
	}
	// 返回按首次出现顺序排列的双链列表。
	return out
}

// ExtractMentions 提取评论中的 @username 提及。
func ExtractMentions(body string) []string {
	// seen 记录已提取的小写用户名以完成去重。
	seen := map[string]bool{}
	// out 收集去重后的被提及用户名列表。
	out := []string{}
	// 扫描正文内所有符合规则的 @username 匹配项。
	for _, m := range reMention.FindAllStringSubmatch(body, -1) {
		// 将捕获的用户名统一转为小写以便数据库匹配和去重。
		u := strings.ToLower(m[1])
		// 仅在首次出现时记录并加入返回列表。
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	// 返回去重后的小写用户名切片。
	return out
}

// ComputeLineDiff 使用 LCS 计算紧凑逐行 Diff。
func ComputeLineDiff(oldText, newText string) []DiffLine {
	// 统一换行符为 LF 后拆分旧文本行序列。
	a := strings.Split(strings.ReplaceAll(oldText, "\r\n", "\n"), "\n")
	// 统一换行符为 LF 后拆分新文本行序列。
	b := strings.Split(strings.ReplaceAll(newText, "\r\n", "\n"), "\n")
	// 记录旧、新文本总行数用于评估矩阵规模。
	m, n := len(a), len(b)
	// 超大文档退化为线性差异保护内存
	if m*n > 250000 {
		// 预分配恰好容纳全部删除行与新增行的结果切片。
		out := make([]DiffLine, 0, m+n)
		// 将旧文本全部标记为删除行。
		for _, l := range a {
			out = append(out, DiffLine{Type: "del", Text: l})
		}
		// 将新文本全部标记为新增行。
		for _, l := range b {
			out = append(out, DiffLine{Type: "add", Text: l})
		}
		// 直接返回退化后的全删全增结果。
		return out
	}
	// 分配 (m+1) x (n+1) 的动态规划矩阵保存后缀 LCS 长度。
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	// 自底向上逆序填充 LCS 动态规划表。
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			// 两行内容相同时 LCS 长度在斜对角子问题上加一。
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
				// 否则在跳过旧行或跳过新行之间取较长子序列（相等时优先跳过旧行）。
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	// out 保存回溯生成的顺序逐行差异结果。
	out := []DiffLine{}
	// 初始化双指针分别指向旧、新文本首行。
	i, j := 0, 0
	// 双指针同时未越界时依据 DP 表回溯生成差异行。
	for i < m && j < n {
		// 当前行相等时输出未变更行并同时推进双指针。
		if a[i] == b[j] {
			out = append(out, DiffLine{Type: "same", Text: a[i]})
			i++
			j++
			// 跳过旧行可维持最优 LCS 时输出删除行并推进 i。
		} else if dp[i+1][j] >= dp[i][j+1] {
			out = append(out, DiffLine{Type: "del", Text: a[i]})
			i++
			// 否则输出新文本当前行为新增行并推进 j。
		} else {
			out = append(out, DiffLine{Type: "add", Text: b[j]})
			j++
		}
	}
	// 将旧文本末尾剩余行全部追加为删除行。
	for i < m {
		out = append(out, DiffLine{Type: "del", Text: a[i]})
		i++
	}
	// 将新文本末尾剩余行全部追加为新增行。
	for j < n {
		out = append(out, DiffLine{Type: "add", Text: b[j]})
		j++
	}
	// 返回完整逐行 Diff 切片。
	return out
}

// Service 聚合双链、版本快照/Diff、PR 评论与 Frontmatter Database 查询。
type Service struct {
	// rt 提供底层运行时依赖（如 PostgreSQL 连接池）。
	rt *runtime.Runtime
	// spaces 提供空间访问权限判定能力。
	spaces *space.Service
	// docs 提供文档读取、鉴权及更新能力。
	docs *doc.Service
}

// NewService 创建并注入协作服务所需的运行时、空间与文档服务依赖。
func NewService(rt *runtime.Runtime, spaces *space.Service, docs *doc.Service) *Service {
	// 组装并返回 Service 实例。
	return &Service{rt: rt, spaces: spaces, docs: docs}
}

// RevisionView 版本快照元信息。
type RevisionView struct {
	// ID 为版本快照主键 UUID。
	ID uuid.UUID `json:"id"`
	// DocumentID 为所属文档主键 UUID。
	DocumentID uuid.UUID `json:"document_id"`
	// VersionNo 为文档内递增的版本号（首次快照从 1 开始）。
	VersionNo int32 `json:"version_no"`
	// Title 为快照保存时的文档标题。
	Title string `json:"title"`
	// ChangeNote 为可选的版本变更说明；未填写或全为空白时为 nil。
	ChangeNote *string `json:"change_note"`
	// CreatedBy 为创建该快照的用户 UUID。
	CreatedBy uuid.UUID `json:"created_by"`
	// CreatedAt 为快照创建时间。
	CreatedAt time.Time `json:"created_at"`
}

// BacklinkView 反向链接项。
type BacklinkView struct {
	// SourceDocID 为引用当前文档的来源文档 UUID。
	SourceDocID uuid.UUID `json:"source_doc_id"`
	// Title 为来源文档标题。
	Title string `json:"title"`
	// Slug 为来源文档 URL 别名。
	Slug string `json:"slug"`
	// AnchorText 为来源文档中使用的双链锚文本；库中为 NULL 时归为空字符串。
	AnchorText string `json:"anchor_text"`
}

// CommentView PR 风格划词评审评论。
type CommentView struct {
	// ID 为评论主键 UUID。
	ID uuid.UUID `json:"id"`
	// DocumentID 为所属文档主键 UUID。
	DocumentID uuid.UUID `json:"document_id"`
	// ParentCommentID 为父评论 UUID；顶级评论为 nil。
	ParentCommentID *uuid.UUID `json:"parent_comment_id"`
	// AuthorID 为评论作者用户 UUID。
	AuthorID uuid.UUID `json:"author_id"`
	// QuoteText 为划词引用的原文片段；未引用原文时为 nil。
	QuoteText *string `json:"quote_text"`
	// BodyMd 为评论 Markdown 正文。
	BodyMd string `json:"body_md"`
	// ResolvedAt 为评论被标记解决的时间；未解决或重开时为 nil。
	ResolvedAt *time.Time `json:"resolved_at"`
	// CreatedAt 为评论创建时间。
	CreatedAt time.Time `json:"created_at"`
}

// DatabaseRow Frontmatter 表格/看板视图行。
type DatabaseRow struct {
	// ID 为文档主键 UUID。
	ID uuid.UUID `json:"id"`
	// Title 为文档标题。
	Title string `json:"title"`
	// Slug 为文档 URL 别名。
	Slug string `json:"slug"`
	// DocType 为文档类型标识。
	DocType string `json:"doc_type"`
	// Status 为文档状态值。
	Status string `json:"status"`
	// Tags 为文档标签列表；数据库为 NULL 时归一化为空切片。
	Tags []string `json:"tags"`
	// Frontmatter 为原始 JSON 字节；为空时归一化为 `{}`。
	Frontmatter json.RawMessage `json:"frontmatter"`
	// UpdatedAt 为文档最近更新时间。
	UpdatedAt time.Time `json:"updated_at"`
}

// SyncDocLinks 增量同步文档双链（按同空间 slug 或 title 精确匹配）。
func (s *Service) SyncDocLinks(ctx context.Context, actor space.Actor, docID uuid.UUID) (int, error) {
	// 读取文档内容并校验当前操作者的访问权限。
	d, err := s.docs.Get(ctx, actor, docID)
	if err != nil {
		return 0, err
	}
	// 从 Markdown 正文中解析并去重全部双链引用。
	refs := ExtractWikiLinks(d.ContentMd)
	// 开启数据库事务以保证清理旧链接与写入新链接的原子性。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return 0, err
	}
	// 函数提前返回或出错时回滚未提交事务；提交成功后回滚为无操作。
	defer tx.Rollback(ctx)
	// 先清空该文档现有的全部出站双链记录。
	if _, err := tx.Exec(ctx, `DELETE FROM document_links WHERE source_doc_id = $1`, docID); err != nil {
		return 0, err
	}
	// linked 统计成功匹配并写入的出站双链数量。
	linked := 0
	// 遍历每个提取出的双链并尝试在同空间内解析目标文档。
	for _, ref := range refs {
		// targetID 接收匹配到的目标文档主键。
		var targetID uuid.UUID
		// 按同空间、未删除、非自身及 slug 或 title 忽略大小写精确匹配最多一条目标文档。
		err := tx.QueryRow(ctx, `
			SELECT id FROM documents
			WHERE space_id = $1 AND deleted_at IS NULL AND id <> $2
			  AND (lower(slug) = lower($3) OR lower(title) = lower($3))
			LIMIT 1
		`, d.SpaceID, docID, ref.Target).Scan(&targetID)
		// 未命中目标或查询失败时跳过该引用继续处理其余双链。
		if err != nil {
			continue
		}
		// 插入或更新源文档到目标文档的链接及锚文本；执行失败时忽略且不计入 linked。
		if _, err := tx.Exec(ctx, `
			INSERT INTO document_links (source_doc_id, target_doc_id, anchor_text)
			VALUES ($1, $2, $3)
			ON CONFLICT (source_doc_id, target_doc_id) DO UPDATE SET anchor_text = EXCLUDED.anchor_text
		`, docID, targetID, ref.Anchor); err == nil {
			linked++
		}
	}
	// 提交事务使双链变更生效。
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	// 返回本次成功同步的链接数量。
	return linked, nil
}

// ListBacklinks 查询指向指定文档且来源文档未删除的反向链接列表（按来源文档更新时间倒序）。
func (s *Service) ListBacklinks(ctx context.Context, actor space.Actor, docID uuid.UUID) ([]BacklinkView, error) {
	// 校验目标文档存在且当前操作者具备访问权限。
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return nil, err
	}
	// 联查 document_links 与未删除的来源文档，并将空锚文本转为 ''。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT l.source_doc_id, d.title, d.slug, COALESCE(l.anchor_text, '')
		FROM document_links l
		JOIN documents d ON d.id = l.source_doc_id
		WHERE l.target_doc_id = $1 AND d.deleted_at IS NULL
		ORDER BY d.updated_at DESC
	`, docID)
	// 查询失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 函数退出前关闭游标释放连接。
	defer rows.Close()
	// out 初始化为空切片确保无反链时序列化为 []。
	out := []BacklinkView{}
	// 逐行扫描反向链接记录。
	for rows.Next() {
		// v 保存当前反链项。
		var v BacklinkView
		// 扫描失败时立即终止并返回错误。
		if err := rows.Scan(&v.SourceDocID, &v.Title, &v.Slug, &v.AnchorText); err != nil {
			return nil, err
		}
		// 追加到返回列表。
		out = append(out, v)
	}
	// 返回结果列表以及游标遍历期间可能产生的错误。
	return out, rows.Err()
}

// SaveRevision 为指定文档创建新的历史版本快照。
func (s *Service) SaveRevision(ctx context.Context, actor space.Actor, docID uuid.UUID, note string) (RevisionView, error) {
	// 读取当前文档内容并校验访问权限。
	d, err := s.docs.Get(ctx, actor, docID)
	if err != nil {
		return RevisionView{}, err
	}
	// nextVer 接收该文档下一个递增版本号。
	var nextVer int32
	// 查询当前最大版本号加一；查询错误在此被忽略（失败时 nextVer 维持零值）。
	_ = s.rt.Pool().QueryRow(ctx, `SELECT COALESCE(MAX(version_no), 0) + 1 FROM document_revisions WHERE document_id = $1`, docID).Scan(&nextVer)
	// notePtr 用于将空白备注存为 SQL NULL。
	var notePtr *string
	// 仅在备注去除首尾空白后非空时写入指针。
	if t := strings.TrimSpace(note); t != "" {
		notePtr = &t
	}
	// rv 接收新插入快照的元信息。
	var rv RevisionView
	// 插入版本快照记录并通过 RETURNING 回填生成的元信息。
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO document_revisions (document_id, version_no, title, content_md, frontmatter, change_note, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, document_id, version_no, title, change_note, created_by, created_at
	`, docID, nextVer, d.Title, d.ContentMd, d.Frontmatter, notePtr, actor.ID).Scan(
		&rv.ID, &rv.DocumentID, &rv.VersionNo, &rv.Title, &rv.ChangeNote, &rv.CreatedBy, &rv.CreatedAt,
	)
	// 返回创建结果与潜在数据库错误。
	return rv, err
}

// ListRevisions 查询指定文档最近 50 个历史版本快照元信息（按版本号倒序）。
func (s *Service) ListRevisions(ctx context.Context, actor space.Actor, docID uuid.UUID) ([]RevisionView, error) {
	// 校验文档存在及当前操作者访问权限。
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return nil, err
	}
	// 查询最近 50 条版本快照元信息（不包含正文与 frontmatter）。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, document_id, version_no, title, change_note, created_by, created_at
		FROM document_revisions WHERE document_id = $1 ORDER BY version_no DESC LIMIT 50
	`, docID)
	// 查询失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 确保函数返回时关闭结果集游标。
	defer rows.Close()
	// out 初始化为空切片保持 JSON 数组格式。
	out := []RevisionView{}
	// 逐行扫描快照元信息。
	for rows.Next() {
		// r 保存当前版本记录。
		var r RevisionView
		// 扫描字段失败时立即返回错误。
		if err := rows.Scan(&r.ID, &r.DocumentID, &r.VersionNo, &r.Title, &r.ChangeNote, &r.CreatedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		// 追加至结果切片。
		out = append(out, r)
	}
	// 返回版本列表及游标迭代错误。
	return out, rows.Err()
}

// DiffRevision 计算指定历史版本与文档当前正文之间的逐行差异。
func (s *Service) DiffRevision(ctx context.Context, actor space.Actor, docID, revID uuid.UUID) ([]DiffLine, error) {
	// 读取文档当前正文并校验访问权限。
	d, err := s.docs.Get(ctx, actor, docID)
	if err != nil {
		return nil, err
	}
	// oldMD 保存目标历史快照的 Markdown 正文。
	var oldMD string
	// 按快照 ID 与文档 ID 联合查询旧正文，未命中或出错时统一返回 ErrNotFound。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT content_md FROM document_revisions WHERE id = $1 AND document_id = $2`, revID, docID).Scan(&oldMD); err != nil {
		return nil, ErrNotFound
	}
	// 以旧快照为基准、当前文档为新版本计算逐行 Diff。
	return ComputeLineDiff(oldMD, d.ContentMd), nil
}

// RollbackRevision 将指定历史版本的标题、正文与 frontmatter 写回文档。
func (s *Service) RollbackRevision(ctx context.Context, actor space.Actor, docID, revID uuid.UUID) (doc.Document, error) {
	// 接收历史版本的标题与正文。
	var title, content string
	// 接收历史版本的 frontmatter JSON。
	var fm json.RawMessage
	// 读取指定文档下的目标版本内容；未命中或查询失败时返回 ErrNotFound。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT title, content_md, frontmatter FROM document_revisions WHERE id = $1 AND document_id = $2`, revID, docID).Scan(&title, &content, &fm); err != nil {
		return doc.Document{}, ErrNotFound
	}
	// 委托 doc.Service.Update 执行权限校验并覆盖更新文档字段。
	return s.docs.Update(ctx, actor, docID, doc.UpdateInput{
		Title:       &title,
		ContentMd:   &content,
		Frontmatter: fm,
	})
}

// ListComments 查询指定文档下的全部划词评审评论（按创建时间升序）。
func (s *Service) ListComments(ctx context.Context, actor space.Actor, docID uuid.UUID) ([]CommentView, error) {
	// 校验文档存在及当前操作者访问权限。
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return nil, err
	}
	// 按创建时间正序读取文档下全部评论。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, document_id, parent_comment_id, author_id, quote_text, body_md, resolved_at, created_at
		FROM document_comments WHERE document_id = $1 ORDER BY created_at ASC
	`, docID)
	// 查询失败时返回错误。
	if err != nil {
		return nil, err
	}
	// 退出前关闭游标释放连接。
	defer rows.Close()
	// out 初始化为空切片保证无评论时返回 []。
	out := []CommentView{}
	// 逐行扫描评论记录。
	for rows.Next() {
		// c 保存当前评论视图。
		var c CommentView
		// 扫描失败时提前返回错误。
		if err := rows.Scan(&c.ID, &c.DocumentID, &c.ParentCommentID, &c.AuthorID, &c.QuoteText, &c.BodyMd, &c.ResolvedAt, &c.CreatedAt); err != nil {
			return nil, err
		}
		// 追加评论项。
		out = append(out, c)
	}
	// 返回评论列表及迭代错误。
	return out, rows.Err()
}

// CreateComment 在指定文档下新增划词评审评论或回复，并解析保存被 @ 提及的用户 ID 列表。
func (s *Service) CreateComment(ctx context.Context, actor space.Actor, docID uuid.UUID, parentID *uuid.UUID, quote, body string) (CommentView, error) {
	// 校验文档存在及当前操作者访问权限。
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return CommentView{}, err
	}
	// 去除评论正文首尾空白并禁止空评论。
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return CommentView{}, ErrInvalid
	}
	// mentionedIDs 收集正文中匹配到真实用户的 @mention 用户 ID。
	mentionedIDs := []uuid.UUID{}
	// 遍历提取的用户名并忽略大小写反查 users 表。
	for _, uname := range ExtractMentions(trimmed) {
		var uid uuid.UUID
		// 仅在用户存在且查询成功时将 UUID 加入 mentioned_users。
		if err := s.rt.Pool().QueryRow(ctx, `SELECT id FROM users WHERE lower(username) = $1`, uname).Scan(&uid); err == nil {
			mentionedIDs = append(mentionedIDs, uid)
		}
	}
	// qPtr 将空白引用文本转为 SQL NULL。
	var qPtr *string
	if q := strings.TrimSpace(quote); q != "" {
		qPtr = &q
	}
	// c 接收新建评论的返回值。
	var c CommentView
	// 插入评论记录并通过 RETURNING 返回完整视图字段。
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO document_comments (document_id, parent_comment_id, author_id, quote_text, body_md, mentioned_users)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, document_id, parent_comment_id, author_id, quote_text, body_md, resolved_at, created_at
	`, docID, parentID, actor.ID, qPtr, trimmed, mentionedIDs).Scan(
		&c.ID, &c.DocumentID, &c.ParentCommentID, &c.AuthorID, &c.QuoteText, &c.BodyMd, &c.ResolvedAt, &c.CreatedAt,
	)
	// 返回创建结果及潜在错误。
	return c, err
}

// UpdateComment 更新评论正文及对应的 @mention 用户列表（仅限评论作者本人）。
func (s *Service) UpdateComment(ctx context.Context, actor space.Actor, commentID uuid.UUID, body string) (CommentView, error) {
	var (
		// docID 为评论所属文档 ID。
		docID uuid.UUID
		// authorID 为评论原作者 ID。
		authorID uuid.UUID
	)
	// 查询评论归属文档与作者，不存在时返回 ErrNotFound。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT document_id, author_id FROM document_comments WHERE id = $1`, commentID).Scan(&docID, &authorID); err != nil {
		return CommentView{}, ErrNotFound
	}
	// 校验操作者对所属文档仍有访问权限，无权或文档不存在时统一返回 ErrNotFound 避免信息泄漏。
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return CommentView{}, ErrNotFound
	}
	// 仅允许评论作者本人编辑评论正文。
	if authorID != actor.ID {
		return CommentView{}, ErrForbidden
	}
	// 去除首尾空白并校验正文非空。
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return CommentView{}, ErrInvalid
	}
	// 重新解析更新后正文中的 @mention 用户 ID 列表。
	mentionedIDs := []uuid.UUID{}
	for _, uname := range ExtractMentions(trimmed) {
		var uid uuid.UUID
		// 仅收集存在于 users 表中的有效用户 UUID。
		if err := s.rt.Pool().QueryRow(ctx, `SELECT id FROM users WHERE lower(username) = $1`, uname).Scan(&uid); err == nil {
			mentionedIDs = append(mentionedIDs, uid)
		}
	}
	// c 接收更新后的评论视图。
	var c CommentView
	// 更新正文与 mentioned_users 字段并返回最新记录。
	err := s.rt.Pool().QueryRow(ctx, `
		UPDATE document_comments SET body_md = $2, mentioned_users = $3 WHERE id = $1
		RETURNING id, document_id, parent_comment_id, author_id, quote_text, body_md, resolved_at, created_at
	`, commentID, trimmed, mentionedIDs).Scan(
		&c.ID, &c.DocumentID, &c.ParentCommentID, &c.AuthorID, &c.QuoteText, &c.BodyMd, &c.ResolvedAt, &c.CreatedAt,
	)
	// 返回更新后的评论及潜在错误。
	return c, err
}

// DeleteComment 删除指定评审批注（允许评论作者或具备该空间管理权限的主体执行）。
func (s *Service) DeleteComment(ctx context.Context, actor space.Actor, commentID uuid.UUID) error {
	var (
		// docID 为评论所属文档 ID。
		docID uuid.UUID
		// authorID 为评论原作者 ID。
		authorID uuid.UUID
	)
	// 查询评论归属信息，未找到时返回 ErrNotFound。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT document_id, author_id FROM document_comments WHERE id = $1`, commentID).Scan(&docID, &authorID); err != nil {
		return ErrNotFound
	}
	// 读取所属文档以校验访问权限并获取空间 ID。
	d, err := s.docs.Get(ctx, actor, docID)
	if err != nil {
		return ErrNotFound
	}
	// 非作者本人删除时需具备对应空间的管理权限。
	if authorID != actor.ID {
		// 解析当前操作者在目标空间下的成员身份与空间元数据。
		sp, member, sErr := s.spaces.ResolveAccess(ctx, actor, d.SpaceID)
		// 权限解析失败或不满足空间管理条件时拒绝删除。
		if sErr != nil || !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
			return ErrForbidden
		}
	}
	// 执行物理删除并返回错误。
	_, err = s.rt.Pool().Exec(ctx, `DELETE FROM document_comments WHERE id = $1`, commentID)
	return err
}

// ResolveComment 将指定评论标记为已解决并记录操作者与解决时间。
func (s *Service) ResolveComment(ctx context.Context, actor space.Actor, commentID uuid.UUID) error {
	// docID 保存评论所属文档 ID。
	var docID uuid.UUID
	// 查询评论所属文档，不存在时返回 ErrNotFound。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT document_id FROM document_comments WHERE id = $1`, commentID).Scan(&docID); err != nil {
		return ErrNotFound
	}
	// 校验当前操作者对所属文档的访问权限。
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return ErrNotFound
	}
	// 写入 resolved_by 与当前数据库时间作为 resolved_at。
	_, err := s.rt.Pool().Exec(ctx, `UPDATE document_comments SET resolved_by = $2, resolved_at = now() WHERE id = $1`, commentID, actor.ID)
	return err
}

// ReopenComment 重新打开已解决的评论（清空 resolved_by 与 resolved_at）。
func (s *Service) ReopenComment(ctx context.Context, actor space.Actor, commentID uuid.UUID) error {
	// docID 保存评论所属文档 ID。
	var docID uuid.UUID
	// 查询评论所属文档，不存在时返回 ErrNotFound。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT document_id FROM document_comments WHERE id = $1`, commentID).Scan(&docID); err != nil {
		return ErrNotFound
	}
	// 校验当前操作者对所属文档的访问权限。
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return ErrNotFound
	}
	// 清空解决人与解决时间使评论恢复未解决状态。
	_, err := s.rt.Pool().Exec(ctx, `UPDATE document_comments SET resolved_by = NULL, resolved_at = NULL WHERE id = $1`, commentID)
	return err
}

// DatabaseQuery 按类型、状态、标签与 Frontmatter JSON 子集筛选空间内非目录文档（最多返回 200 条）。
func (s *Service) DatabaseQuery(ctx context.Context, actor space.Actor, spaceID uuid.UUID, docType, status, tag, fmFilterJSON string) ([]DatabaseRow, error) {
	// 校验当前操作者对目标空间的访问权限，无权时返回 ErrNotFound。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, ErrNotFound
	}
	// args 保存顺序绑定的 SQL 占位符参数，默认包含 spaceID ($1)。
	args := []any{spaceID}
	// where 保存基础过滤条件：限定空间、排除已软删除项与文件夹节点。
	where := []string{"space_id = $1", "deleted_at IS NULL", "is_folder = false"}
	// addArg 追加查询参数并返回对应的 PostgreSQL 位置占位符（如 $2）。
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	// 传入文档类型时追加等值过滤条件。
	if docType != "" {
		where = append(where, "doc_type = "+addArg(docType))
	}
	// 传入文档状态时追加等值过滤条件。
	if status != "" {
		where = append(where, "status = "+addArg(status))
	}
	// 传入标签时匹配包含该标签的文档数组字段。
	if tag != "" {
		where = append(where, addArg(tag)+" = ANY(tags)")
	}
	// 传入非空且合法的 JSON 时追加 JSONB 包含匹配过滤；非法 JSON 静默忽略。
	if strings.TrimSpace(fmFilterJSON) != "" && json.Valid([]byte(fmFilterJSON)) {
		where = append(where, "frontmatter @> "+addArg(fmFilterJSON)+"::jsonb")
	}
	// 拼接最终 SQL，按更新时间倒序并限制最多 200 行。
	sql := `SELECT id, title, slug, doc_type, status, tags, frontmatter, updated_at FROM documents WHERE ` +
		strings.Join(where, " AND ") + ` ORDER BY updated_at DESC LIMIT 200`
	// 执行参数化查询。
	rows, err := s.rt.Pool().Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	// 退出前关闭游标释放连接。
	defer rows.Close()
	// out 初始化为空切片保证无结果时返回 []。
	out := []DatabaseRow{}
	// 逐行扫描查询结果并归一化空字段。
	for rows.Next() {
		// r 保存当前行数据。
		var r DatabaseRow
		// 扫描失败时提前返回错误。
		if err := rows.Scan(&r.ID, &r.Title, &r.Slug, &r.DocType, &r.Status, &r.Tags, &r.Frontmatter, &r.UpdatedAt); err != nil {
			return nil, err
		}
		// 将 nil 标签归一化为空切片以便前端稳定渲染。
		if r.Tags == nil {
			r.Tags = []string{}
		}
		// 将空 frontmatter 归一化为空 JSON 对象字面量。
		if len(r.Frontmatter) == 0 {
			r.Frontmatter = json.RawMessage(`{}`)
		}
		// 追加归一化后的文档行。
		out = append(out, r)
	}
	// 返回结果行及游标遍历错误。
	return out, rows.Err()
}

// Handler 暴露双链、版本、评审与 Database View 接口。
type Handler struct {
	// svc 为协作领域核心服务。
	svc *Service
	// audit 为可选审计日志记录服务（通过 SetAudit 注入）。
	audit *audit.Service
	// notify 为可选出站通知回调（通过 SetNotifier 注入，用于 @mention 提醒）。
	notify func(text string)
}

// NewHandler 创建绑定协作服务的 HTTP 处理器实例。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} } // 封装并返回 Handler 指针。

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) { h.audit = svc } // 保存审计服务依赖。

// SetNotifier 注入可选异步出站通知回调（用于 @mention 提醒）。
func (h *Handler) SetNotifier(fn func(text string)) { h.notify = fn } // 保存通知回调函数。

// actorFrom 从请求上下文读取当前已认证用户并构造空间访问主体。
func actorFrom(r *http.Request) space.Actor {
	// 从中间件注入的上下文提取用户信息；未命中时返回零值 user。
	user, _ := middleware.UserFrom(r.Context())
	// 将用户 ID 与全局角色映射为 space.Actor。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// SyncLinks 处理同步文档双链的 HTTP 请求。
func (h *Handler) SyncLinks(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用服务层重新同步该文档的出站双链。
	n, err := h.svc.SyncDocLinks(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回成功匹配的链接总数。
	httpx.Data(w, http.StatusOK, map[string]any{"linked_count": n})
}

// Backlinks 处理查询文档反向链接列表的 HTTP 请求。
func (h *Handler) Backlinks(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的目标文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用服务层获取反向链接集合。
	items, err := h.svc.ListBacklinks(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 输出反向链接 JSON 列表。
	httpx.Data(w, http.StatusOK, items)
}

// CreateRevision 处理为文档保存新版本快照的 HTTP 请求。
func (h *Handler) CreateRevision(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 定义可选请求体结构仅接收版本备注说明。
	var in struct{ Note string `json:"note"` }
	// 尝试解码请求体；允许空体或非 JSON 时忽略错误并使用空备注。
	_ = json.NewDecoder(r.Body).Decode(&in)
	// 调用服务层创建新快照记录。
	rv, err := h.svc.SaveRevision(r.Context(), actorFrom(r), id, in.Note)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 201 Created 返回新建快照元信息。
	httpx.Data(w, http.StatusCreated, rv)
}

// ListRevisions 处理查询文档历史版本快照列表的 HTTP 请求。
func (h *Handler) ListRevisions(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用服务层获取最近版本快照列表。
	items, err := h.svc.ListRevisions(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回快照列表。
	httpx.Data(w, http.StatusOK, items)
}

// DiffRevision 处理比对历史版本与当前文档正文差异的 HTTP 请求。
func (h *Handler) DiffRevision(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的文档 UUID。
	docID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 解析路径参数中的版本快照 UUID。
	revID, err2 := uuid.Parse(chi.URLParam(r, "revId"))
	// 任一 UUID 非法时返回 400 错误。
	if err != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 调用服务层计算逐行差异。
	diff, err := h.svc.DiffRevision(r.Context(), actorFrom(r), docID, revID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回逐行差异数组。
	httpx.Data(w, http.StatusOK, diff)
}

// RollbackRevision 处理将文档回滚到指定历史版本并记录审计日志的 HTTP 请求。
func (h *Handler) RollbackRevision(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的文档 UUID。
	docID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 解析路径参数中的目标版本快照 UUID。
	revID, err2 := uuid.Parse(chi.URLParam(r, "revId"))
	// 任一标识无效时返回 400 错误。
	if err != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 调用服务层执行历史版本回滚。
	d, err := h.svc.RollbackRevision(r.Context(), actorFrom(r), docID, revID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录文档版本回滚成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "document.revision_rollback",
		ResourceType: "document",
		ResourceID:   docID.String(),
		ResourceName: d.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "回滚文档历史版本",
		Details:      map[string]any{"revision_id": revID.String()},
	})
	// 返回回滚后的最新文档数据。
	httpx.Data(w, http.StatusOK, d)
}

// ListComments 处理获取文档评审批注列表的 HTTP 请求。
func (h *Handler) ListComments(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 调用服务层查询文档评论。
	items, err := h.svc.ListComments(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回评论列表。
	httpx.Data(w, http.StatusOK, items)
}

// CreateComment 处理新增文档评审批注、发送 @mention 通知并记录审计日志的 HTTP 请求。
func (h *Handler) CreateComment(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 定义新建评论请求体结构。
	var in struct {
		// ParentCommentID 为回复目标父评论 UUID；顶级评论为 nil。
		ParentCommentID *uuid.UUID `json:"parent_comment_id"`
		// QuoteText 为可选划词引用原文。
		QuoteText string `json:"quote_text"`
		// BodyMd 为评论 Markdown 正文。
		BodyMd string `json:"body_md"`
	}
	// 解码 JSON 请求体，格式非法时返回 400 错误。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层持久化评论记录。
	c, err := h.svc.CreateComment(r.Context(), actorFrom(r), id, in.ParentCommentID, in.QuoteText, in.BodyMd)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 若已注入通知回调，则提取 @mention 并在存在提及时触发出站通知。
	if h.notify != nil {
		if mentions := ExtractMentions(in.BodyMd); len(mentions) > 0 {
			h.notify(fmt.Sprintf("[SynapWiki] 文档评审批注提及 @%s：%s", strings.Join(mentions, " @"), strings.TrimSpace(in.BodyMd)))
		}
	}
	// 记录新增评论成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "comment.create",
		ResourceType: "comment",
		ResourceID:   c.ID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "新增文档评审批注",
		Details:      map[string]any{"document_id": id.String()},
	})
	// 以 201 Created 返回新建评论详情。
	httpx.Data(w, http.StatusCreated, c)
}

// UpdateComment 处理编辑文档评审批注正文并记录审计日志的 HTTP 请求。
func (h *Handler) UpdateComment(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的评论 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "评论标识无效")
		return
	}
	// 定义编辑评论请求体结构。
	var in struct {
		// BodyMd 为更新后的评论 Markdown 正文。
		BodyMd string `json:"body_md"`
	}
	// 解码 JSON 请求体，失败时返回 400 错误。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层校验作者权限并更新评论。
	c, err := h.svc.UpdateComment(r.Context(), actorFrom(r), id, in.BodyMd)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录编辑评论成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "comment.update",
		ResourceType: "comment",
		ResourceID:   c.ID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "编辑文档评审批注",
	})
	// 返回更新后的评论对象。
	httpx.Data(w, http.StatusOK, c)
}

// DeleteComment 处理删除文档评审批注并记录审计日志的 HTTP 请求。
func (h *Handler) DeleteComment(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的评论 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "评论标识无效")
		return
	}
	// 调用服务层校验权限并删除评论。
	if err := h.svc.DeleteComment(r.Context(), actorFrom(r), id); err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录删除评论成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "comment.delete",
		ResourceType: "comment",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除文档评审批注",
	})
	// 返回成功确认负载。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// ResolveComment 处理将评审批注标记为已解决的 HTTP 请求。
func (h *Handler) ResolveComment(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的评论 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "评论标识无效")
		return
	}
	// 调用服务层将评论设为已解决状态。
	if err := h.svc.ResolveComment(r.Context(), actorFrom(r), id); err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回操作成功响应。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// ReopenComment 处理重新打开已解决评审批注的 HTTP 请求。
func (h *Handler) ReopenComment(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的评论 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "评论标识无效")
		return
	}
	// 调用服务层清除评论解决状态。
	if err := h.svc.ReopenComment(r.Context(), actorFrom(r), id); err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回操作成功响应。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// DatabaseQuery 处理按 Frontmatter 及元信息筛选空间文档视图的 HTTP 请求。
func (h *Handler) DatabaseQuery(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 读取查询参数中的文档类型、状态、标签与 frontmatter JSON 过滤串。
	q := r.URL.Query()
	// 调用服务层执行结构化查询。
	items, err := h.svc.DatabaseQuery(r.Context(), actorFrom(r), spaceID, q.Get("doc_type"), q.Get("status"), q.Get("tag"), q.Get("frontmatter"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回匹配的文档行列表。
	httpx.Data(w, http.StatusOK, items)
}

// writeErr 将协作领域与下游错误映射为统一 HTTP 错误响应。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	// 资源不存在、文档不可见或数据库无匹配行时统一返回 404。
	case errors.Is(err, ErrNotFound), errors.Is(err, doc.ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "资源不存在或无权访问")
	// 权限不足时返回 403。
	case errors.Is(err, ErrForbidden), errors.Is(err, doc.ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权执行该操作")
	// 请求参数非法时返回 400。
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请求参数无效")
	// 其余未预期错误记录结构化错误日志并返回 500。
	default:
		slog.Error("collab error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
