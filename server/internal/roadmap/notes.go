// Package roadmap 提供学习路线图、节点、学习打卡以及路线图笔记与多目标同步能力。
// 本文件实现路线图笔记的增删改查、打卡转笔记、与文档/闪念收集箱的同步及对应 HTTP 处理器。
package roadmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/inbox"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// ErrSyncConflict 表示目标文档或闪念自上次同步后已被独立修改，需用户确认覆盖。
var ErrSyncConflict = errors.New("sync target modified independently")

// LinkedDocSummary 描述路线图节点已关联或同步的文档摘要。
type LinkedDocSummary struct {
	// ID 为文档唯一标识。
	ID uuid.UUID `json:"id"`
	// SpaceID 为文档所属空间标识。
	SpaceID uuid.UUID `json:"space_id"`
	// Title 为文档标题。
	Title string `json:"title"`
	// DocType 为文档类型（如 rfc / tech_doc / faq / blog）。
	DocType string `json:"doc_type"`
	// Status 为文档发布状态（如 draft / published）。
	Status string `json:"status"`
}

// NoteSyncView 描述路线图笔记与目标文档/闪念的同步映射及实时状态。
type NoteSyncView struct {
	// ID 为同步映射记录唯一标识。
	ID uuid.UUID `json:"id"`
	// NoteID 为源路线图笔记标识。
	NoteID uuid.UUID `json:"note_id"`
	// TargetKind 为同步目标类型：document（文档）或 inbox（闪念收集箱）。
	TargetKind string `json:"target_kind"`
	// DocumentID 为关联的目标文档标识；目标为闪念时为空。
	DocumentID *uuid.UUID `json:"document_id,omitempty"`
	// InboxItemID 为关联的闪念条目标识；目标为文档时为空。
	InboxItemID *uuid.UUID `json:"inbox_item_id,omitempty"`
	// TargetSpaceID 为目标文档所属空间标识；目标为闪念时为空。
	TargetSpaceID *uuid.UUID `json:"target_space_id,omitempty"`
	// TargetSpaceName 为目标空间名称；无法取得时为空字符串。
	TargetSpaceName string `json:"target_space_name,omitempty"`
	// TargetDocType 为目标文档类型（rfc / tech_doc / faq / blog）；闪念目标为空。
	TargetDocType *string `json:"target_doc_type,omitempty"`
	// TargetParentID 为目标文档父目录标识；位于根目录或闪念目标时为空。
	TargetParentID *uuid.UUID `json:"target_parent_id,omitempty"`
	// TargetTitle 为目标展示标题（文档标题、"已删除文档" 或 "闪念收集箱"）。
	TargetTitle string `json:"target_title"`
	// TargetStatus 为目标文档当前状态；闪念或目标已删除时为空。
	TargetStatus string `json:"target_status,omitempty"`
	// TargetDeleted 标记目标文档（含软删除）或闪念是否已不存在。
	TargetDeleted bool `json:"target_deleted"`
	// AutoSync 表示笔记内容变更保存时是否自动推送到此目标。
	AutoSync bool `json:"auto_sync"`
	// LastSyncedHash 为最近一次成功同步时目标内容的 SHA-256 哈希。
	LastSyncedHash string `json:"last_synced_hash"`
	// LastSyncedAt 为最近一次同步时间。
	LastSyncedAt time.Time `json:"last_synced_at"`
	// SyncState 为实时计算的同步状态：synced / out_of_date / conflict / target_deleted。
	SyncState string `json:"sync_state"`
}

// NoteView 描述一条路线图学习笔记及其同步目标清单。
type NoteView struct {
	// ID 为笔记唯一标识。
	ID uuid.UUID `json:"id"`
	// RoadmapID 为所属路线图标识。
	RoadmapID uuid.UUID `json:"roadmap_id"`
	// NodeID 为关联的路线图节点标识；未绑定具体节点时为空。
	NodeID *uuid.UUID `json:"node_id"`
	// NodeTitle 为关联节点的标题；未绑定节点时为空。
	NodeTitle *string `json:"node_title,omitempty"`
	// AuthorID 为笔记作者用户标识。
	AuthorID uuid.UUID `json:"author_id"`
	// AuthorName 为作者展示名（优先 display_name，否则回退 username）。
	AuthorName string `json:"author_name,omitempty"`
	// CanEdit 表示当前请求用户是否有权编辑此笔记（仅作者本人为 true）。
	CanEdit bool `json:"can_edit"`
	// Title 为笔记标题。
	Title string `json:"title"`
	// ContentMd 为笔记 Markdown 正文。
	ContentMd string `json:"content_md"`
	// Tags 为标准化去重后的笔记标签列表（最多 20 个）。
	Tags []string `json:"tags"`
	// Visibility 为可见性：private（仅作者）或 roadmap（路线图共享）。
	Visibility string `json:"visibility"`
	// ContentHash 为笔记正文 content_md 的 SHA-256 摘要。
	ContentHash string `json:"content_hash"`
	// Syncs 为当前用户有权查看的同步映射列表。
	Syncs []NoteSyncView `json:"syncs"`
	// CreatedAt 为笔记创建时间。
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt 为笔记最近更新时间。
	UpdatedAt time.Time `json:"updated_at"`
}

// NoteInput 是创建路线图笔记的请求载荷。
type NoteInput struct {
	// NodeID 为可选的关联路线图节点标识。
	NodeID *uuid.UUID `json:"node_id"`
	// Title 为笔记标题（必填，去空白后不能为空）。
	Title string `json:"title"`
	// ContentMd 为笔记 Markdown 正文。
	ContentMd string `json:"content_md"`
	// Tags 为可选的标签列表，入库前会去空白、去前导 # 并去重截断至 20 条。
	Tags []string `json:"tags"`
	// Visibility 为可见性（private / roadmap）；为空时默认 private。
	Visibility string `json:"visibility"`
}

// NotePatchInput 是更新路线图笔记的请求载荷。
type NotePatchInput struct {
	// NodeID 为要重新绑定的节点标识；为空表示不修改节点（除非 ClearNodeID 为 true）。
	NodeID *uuid.UUID `json:"node_id"`
	// ClearNodeID 为 true 时解除与节点的绑定（优先于 NodeID）。
	ClearNodeID bool `json:"clear_node_id"`
	// Title 为新标题指针；为空表示不修改。
	Title *string `json:"title"`
	// ContentMd 为新 Markdown 正文指针；为空表示不修改。
	ContentMd *string `json:"content_md"`
	// Tags 为新标签切片；为 nil 时保留原标签。
	Tags []string `json:"tags"`
	// Visibility 为新可见性指针（private / roadmap）；为空表示不修改。
	Visibility *string `json:"visibility"`
	// SkipAutoSync 为 true 时本次保存跳过自动同步推送。
	SkipAutoSync bool `json:"skip_auto_sync"`
}

// AutoSyncResult 记录保存笔记后单个自动同步目标的执行结果。
type AutoSyncResult struct {
	// SyncID 为对应的同步映射标识。
	SyncID uuid.UUID `json:"sync_id"`
	// TargetKind 为同步目标类型（document / inbox）。
	TargetKind string `json:"target_kind"`
	// TargetTitle 为同步目标标题；失败分支中可能为空。
	TargetTitle string `json:"target_title"`
	// OK 表示本次自动同步是否执行成功。
	OK bool `json:"ok"`
	// Status 成功时为同步状态（如 synced），失败时为错误码（如 SYNC_CONFLICT）。
	Status string `json:"status"`
	// Error 为失败时的面向用户的错误提示；成功时为空。
	Error string `json:"error,omitempty"`
}

// NoteSaveResult 返回更新后的笔记及自动同步结果列表。
type NoteSaveResult struct {
	// Note 为更新后的最新笔记视图。
	Note NoteView `json:"note"`
	// AutoSyncResults 为本次保存触发的各自动同步目标执行结果。
	AutoSyncResults []AutoSyncResult `json:"auto_sync_results"`
}

// SyncNoteInput 是创建、关联或重新推送同步目标的请求载荷。
type SyncNoteInput struct {
	// SyncID 为既有同步映射标识；非空时表示推送更新该映射。
	SyncID *uuid.UUID `json:"sync_id"`
	// TargetKind 为目标类型：document | inbox；为空时默认 document。
	TargetKind string `json:"target_kind"` // document | inbox
	// ExistingDocumentID 为要绑定的既有文档标识；非空且 SyncID 为空时进入关联分支。
	ExistingDocumentID *uuid.UUID `json:"existing_document_id"`
	// TargetSpaceID 为新建目标文档时的空间标识；为空时沿用路线图所属空间。
	TargetSpaceID *uuid.UUID `json:"target_space_id"`
	// TargetDocType 为新建文档类型：rfc | tech_doc | faq | blog；为空时默认 tech_doc。
	TargetDocType string `json:"target_doc_type"` // rfc | tech_doc | faq | blog
	// TargetParentID 为新建文档时的父目录标识；为空时置于空间根目录。
	TargetParentID *uuid.UUID `json:"target_parent_id"`
	// TargetTitle 为目标文档标题覆盖值；为空时按既有标题或笔记标题取值。
	TargetTitle string `json:"target_title"`
	// Publish 为 true 时在同步后发布目标文档。
	Publish bool `json:"publish"`
	// AutoSync 为可选的自动同步开关；非空时更新映射的 auto_sync 字段。
	AutoSync *bool `json:"auto_sync"`
	// LinkOnly 为 true 且绑定既有文档时仅建立映射不覆盖目标内容。
	LinkOnly bool `json:"link_only"`
	// ForceOverwrite 为 true 时忽略冲突检测强制覆盖目标内容。
	ForceOverwrite bool `json:"force_overwrite"`
	// BypassSecretScan 为 true 时跳过公开内容敏感凭证扫描拦截。
	BypassSecretScan bool `json:"bypass_secret_scan"`
	// CheckinID 为可选来源打卡记录标识，同步成功后回填其 promoted_doc_id。
	CheckinID *uuid.UUID `json:"checkin_id"`
}

// SyncNoteResult 返回同步操作结果与最新笔记视图。
type SyncNoteResult struct {
	// Sync 为本次操作对应的同步映射最新状态。
	Sync NoteSyncView `json:"sync"`
	// Note 为包含最新同步清单的笔记详情视图。
	Note NoteView `json:"note"`
}

// noteRow 对应从 roadmap_notes 联表查询出的原始行数据。
type noteRow struct {
	// id 为笔记主键。
	id uuid.UUID
	// roadmapID 为所属路线图主键。
	roadmapID uuid.UUID
	// nodeID 为关联节点主键，可为空。
	nodeID *uuid.UUID
	// nodeTitle 为关联节点标题，左连接未命中时为空。
	nodeTitle *string
	// authorID 为作者用户主键。
	authorID uuid.UUID
	// authorName 为作者显示名称或用户名，缺失时为空字符串。
	authorName string
	// title 为笔记标题。
	title string
	// contentMd 为笔记 Markdown 正文。
	contentMd string
	// tags 为笔记标签切片（查询后保证非 nil）。
	tags []string
	// visibility 为笔记可见性（private / roadmap）。
	visibility string
	// contentHash 为存储的正文 SHA-256 哈希。
	contentHash string
	// createdAt 为创建时间。
	createdAt time.Time
	// updatedAt 为最近更新时间。
	updatedAt time.Time
}

// SetNoteDeps 注入文档与闪念服务，启用路线图笔记多目标同步。
func (s *Service) SetNoteDeps(docs *doc.Service, inboxSvc *inbox.Service) {
	// 注入文档服务依赖，用于读写及发布目标文档。
	s.docs = docs
	// 注入闪念服务依赖，用于创建与更新个人收集箱条目。
	s.inbox = inboxSvc
}

// isValidNoteVisibility 校验笔记可见性取值是否合法。
func isValidNoteVisibility(v string) bool {
	// 仅允许作者私有（private）或路线图共享（roadmap）。
	return v == "private" || v == "roadmap"
}

// isValidTargetKind 校验同步目标类型取值是否合法。
func isValidTargetKind(v string) bool {
	// 仅允许文档（document）或闪念收集箱（inbox）。
	return v == "document" || v == "inbox"
}

// isValidDocType 校验新建同步目标文档的类型是否合法。
func isValidDocType(v string) bool {
	// 仅允许技术方案、工程手册、排障 FAQ 和博客四类文档。
	return v == "rfc" || v == "tech_doc" || v == "faq" || v == "blog"
}

// normalizeNoteTags 对原始标签执行去空白、剥离前导 #、去重及上限截断（最多 20 个）。
func normalizeNoteTags(raw []string) []string {
	// seen 记录已出现过的标准化标签以实现保序去重。
	seen := map[string]bool{}
	// out 保存标准化后的结果切片（始终初始化为非 nil 空切片）。
	out := []string{}
	// 遍历调用方传入的每一个原始标签字符串。
	for _, item := range raw {
		// 先去除首尾空白，再剥离前导 # 号并再次去除空白。
		t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(item), "#"))
		// 空标签或重复标签直接跳过。
		if t == "" || seen[t] {
			continue
		}
		// 标记该标签已收录并追加至结果切片。
		seen[t] = true
		out = append(out, t)
		// 最多保留 20 个标签，防止标签数量失控。
		if len(out) >= 20 {
			break
		}
	}
	// 返回标准化后的标签列表。
	return out
}

// ComputeNoteHash 计算路线图笔记正文的 SHA-256 摘要。
func ComputeNoteHash(contentMd string) string {
	// 调用平台加密工具生成十六进制 SHA-256 摘要。
	return crypto.SHA256Hex(contentMd)
}

// BuildInboxPayload 生成同步到闪念收集箱的 Markdown 文本（避免重复一级标题）。
func BuildInboxPayload(title, contentMd string) string {
	// 去除标题和正文首尾空白便于后续拼接判断。
	t := strings.TrimSpace(title)
	body := strings.TrimSpace(contentMd)
	// 标题为空时直接返回正文。
	if t == "" {
		return body
	}
	// 正文为空时仅以一级标题作为闪念内容。
	if body == "" {
		return "# " + t
	}
	// 正文已以一级 Markdown 标题开头时不再重复补标题。
	if strings.HasPrefix(body, "# ") || strings.HasPrefix(body, "#\t") {
		return body
	}
	// 将标题作为一级标题与正文以空行分隔拼接。
	return "# " + t + "\n\n" + body
}

// ComputeSyncState 根据源载荷哈希、上次同步哈希和目标内容哈希计算同步状态。
func ComputeSyncState(notePayloadHash, lastSyncedHash, targetContentHash string, targetDeleted bool) string {
	// 目标已被删除（含文档软删除）时优先返回 target_deleted。
	if targetDeleted {
		return "target_deleted"
	}
	// 上次同步哈希非空且当前目标内容已偏离基准值时判定为 conflict。
	if lastSyncedHash != "" && targetContentHash != lastSyncedHash {
		return "conflict"
	}
	// 目标未冲突但源笔记载荷与上次同步基准不同时判定为 out_of_date。
	if notePayloadHash != lastSyncedHash {
		return "out_of_date"
	}
	// 源载荷与目标内容均与基准一致，返回 synced。
	return "synced"
}

// BuildCheckinNoteDraft 将一条学习打卡记录组装为路线图笔记标题与 Markdown 正文。
func BuildCheckinNoteDraft(roadmapTitle, nodeTitle, checkinDate string, durationMinutes int, artifactURLs []string, reflectionMd string) (string, string) {
	return BuildCheckinNoteDraftForLocale(roadmapTitle, nodeTitle, checkinDate, durationMinutes, artifactURLs, reflectionMd, httpx.LocaleZH)
}

// BuildCheckinNoteDraftForLocale 按请求语言组装学习打卡笔记标题与 Markdown 正文。
func BuildCheckinNoteDraftForLocale(roadmapTitle, nodeTitle, checkinDate string, durationMinutes int, artifactURLs []string, reflectionMd, locale string) (string, string) {
	date := strings.TrimSpace(checkinDate)
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	if httpx.NormalizeLocale(locale) == httpx.LocaleEN {
		title := "Study Log · " + date
		if nt := strings.TrimSpace(nodeTitle); nt != "" {
			title = nt + " · " + date
		}
		lines := []string{"# " + title, ""}
		if rt := strings.TrimSpace(roadmapTitle); rt != "" {
			lines = append(lines, "- Roadmap: "+rt)
		}
		if nt := strings.TrimSpace(nodeTitle); nt != "" {
			lines = append(lines, "- Node: "+nt)
		}
		lines = append(lines, fmt.Sprintf("- Duration: %d min", durationMinutes))
		for _, u := range artifactURLs {
			trimmed := strings.TrimSpace(u)
			if trimmed != "" {
				lines = append(lines, "- Deliverable: "+trimmed)
			}
		}
		lines = append(lines, "")
		if ref := strings.TrimSpace(reflectionMd); ref != "" {
			lines = append(lines, ref)
		} else {
			lines = append(lines, "(Add study notes and key takeaways)")
		}
		return title, strings.Join(lines, "\n")
	}
	// 构造默认笔记标题。
	title := "学习记录 · " + date
	// 关联节点标题非空时用节点标题作为前缀。
	if nt := strings.TrimSpace(nodeTitle); nt != "" {
		title = nt + " · " + date
	}
	// 初始化 Markdown 行切片，首行写入一级标题并留出空行。
	lines := []string{
		"# " + title,
		"",
	}
	// 路线图标题非空时追加元数据行。
	if rt := strings.TrimSpace(roadmapTitle); rt != "" {
		lines = append(lines, "- 路线图："+rt)
	}
	// 节点标题非空时追加元数据行。
	if nt := strings.TrimSpace(nodeTitle); nt != "" {
		lines = append(lines, "- 节点："+nt)
	}
	// 追加学习时长元数据行（单位：分钟）。
	lines = append(lines, fmt.Sprintf("- 时长：%d 分钟", durationMinutes))
	// 遍历产出链接列表，逐条忽略空项后写入列表。
	for _, u := range artifactURLs {
		trimmed := strings.TrimSpace(u)
		if trimmed != "" {
			lines = append(lines, "- 产出："+trimmed)
		}
	}
	// 元数据块与心得正文之间插入空行。
	lines = append(lines, "")
	// 若存在学习心得则直接写入，否则写入占位提示文本。
	if ref := strings.TrimSpace(reflectionMd); ref != "" {
		lines = append(lines, ref)
	} else {
		lines = append(lines, "（待补充学习笔记与核心收获）")
	}
	// 返回组装后的标题以及以换行符拼接的 Markdown 正文。
	return title, strings.Join(lines, "\n")
}

// canWriteSpace 判断当前操作者是否具备指定空间的写入权限。
func (s *Service) canWriteSpace(ctx context.Context, actor space.Actor, spaceID uuid.UUID) (bool, error) {
	// 先解析当前用户对该空间的访问身份与成员信息。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	// 解析失败（不存在或不可见）统一映射为 ErrNotFound。
	if err != nil {
		return false, ErrNotFound
	}
	// 交由 space 包统一判定写入权限。
	return space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member), nil
}

// ensureNodeInRoadmap 校验指定节点确实属于给定路线图。
func (s *Service) ensureNodeInRoadmap(ctx context.Context, roadmapID, nodeID uuid.UUID) error {
	// exists 保存节点归属存在性查询结果。
	var exists bool
	// 执行 SQL EXISTS 查询校验节点与路线图的归属关系。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM roadmap_nodes WHERE id = $1 AND roadmap_id = $2)`, nodeID, roadmapID).Scan(&exists); err != nil {
		return err
	}
	// 节点不存在或不属于该路线图时返回 ErrNotFound。
	if !exists {
		return ErrNotFound
	}
	// 校验通过返回 nil。
	return nil
}

// ListNotes 查询路线图下当前用户可见的笔记及同步目标状态（可按节点过滤）。
func (s *Service) ListNotes(ctx context.Context, actor space.Actor, roadmapID uuid.UUID, nodeID *uuid.UUID) ([]NoteView, error) {
	// 先校验当前用户具备该路线图的读取权限。
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return nil, err
	}
	// 构建笔记列表查询：仅返回作者本人笔记或设为 roadmap 共享的笔记。
	query := `
		SELECT n.id, n.roadmap_id, n.node_id, nd.title, n.author_id, COALESCE(u.display_name, u.username, ''),
		       n.title, n.content_md, n.tags, n.visibility, n.content_hash, n.created_at, n.updated_at
		FROM roadmap_notes n
		LEFT JOIN roadmap_nodes nd ON nd.id = n.node_id
		LEFT JOIN users u ON u.id = n.author_id
		WHERE n.roadmap_id = $1
		  AND (n.author_id = $2 OR n.visibility = 'roadmap')
	`
	// 初始化 SQL 位置参数切片（$1 路线图 ID，$2 当前用户 ID）。
	args := []any{roadmapID, actor.ID}
	// 指定节点过滤条件时动态追加 WHERE 条件与 $3 参数。
	if nodeID != nil {
		query += ` AND n.node_id = $3`
		args = append(args, *nodeID)
	}
	// 按更新时间与创建时间倒序排列，并限制单次最多返回 300 条。
	query += ` ORDER BY n.updated_at DESC, n.created_at DESC LIMIT 300`

	// 执行查询获取结果集。
	rows, err := s.rt.Pool().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	// 确保函数退出前释放数据库连接资源。
	defer rows.Close()

	// base 暂存从主表读取到的基础笔记行切片。
	base := []noteRow{}
	// 逐行扫描笔记基础字段。
	for rows.Next() {
		var nr noteRow
		// 将当前行各列映射到 noteRow 结构体字段。
		if err := rows.Scan(
			&nr.id, &nr.roadmapID, &nr.nodeID, &nr.nodeTitle, &nr.authorID, &nr.authorName,
			&nr.title, &nr.contentMd, &nr.tags, &nr.visibility, &nr.contentHash,
			&nr.createdAt, &nr.updatedAt,
		); err != nil {
			return nil, err
		}
		// 数据库数组为 NULL 时兜底为空切片，避免 JSON 序列化输出 null。
		if nr.tags == nil {
			nr.tags = []string{}
		}
		// 追加到基础笔记列表。
		base = append(base, nr)
	}
	// 检查游标迭代过程中是否发生读取错误。
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 批量补齐同步目标映射与实时同步状态后返回完整视图。
	return s.hydrateNoteViews(ctx, actor, base)
}

// GetNote 查询单条路线图笔记详情（严格执行作者私有与路线图共享权限）。
func (s *Service) GetNote(ctx context.Context, actor space.Actor, roadmapID, noteID uuid.UUID) (NoteView, error) {
	// 先校验当前用户可读取该路线图。
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return NoteView{}, err
	}
	// 查询目标笔记基础记录。
	nr, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return NoteView{}, err
	}
	// 私有笔记对非作者返回 ErrNotFound，避免泄露存在性。
	if nr.authorID != actor.ID && nr.visibility != "roadmap" {
		return NoteView{}, ErrNotFound
	}
	// 水合该笔记的同步映射视图。
	views, err := s.hydrateNoteViews(ctx, actor, []noteRow{nr})
	if err != nil {
		return NoteView{}, err
	}
	// 单条查询必然返回长度 1 的切片，取首元素返回。
	return views[0], nil
}

// loadNoteRow 按路线图与笔记标识加载单条笔记基础行记录。
func (s *Service) loadNoteRow(ctx context.Context, roadmapID, noteID uuid.UUID) (noteRow, error) {
	// nr 接收联表查询结果。
	var nr noteRow
	// 按笔记 ID 与路线图 ID 执行单行联表查询，附带节点标题与作者名称。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT n.id, n.roadmap_id, n.node_id, nd.title, n.author_id, COALESCE(u.display_name, u.username, ''),
		       n.title, n.content_md, n.tags, n.visibility, n.content_hash, n.created_at, n.updated_at
		FROM roadmap_notes n
		LEFT JOIN roadmap_nodes nd ON nd.id = n.node_id
		LEFT JOIN users u ON u.id = n.author_id
		WHERE n.id = $1 AND n.roadmap_id = $2
	`, noteID, roadmapID).Scan(
		&nr.id, &nr.roadmapID, &nr.nodeID, &nr.nodeTitle, &nr.authorID, &nr.authorName,
		&nr.title, &nr.contentMd, &nr.tags, &nr.visibility, &nr.contentHash,
		&nr.createdAt, &nr.updatedAt,
	)
	// 未命中记录统一映射为领域错误 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return noteRow{}, ErrNotFound
	}
	// 其他数据库错误直接透传。
	if err != nil {
		return noteRow{}, err
	}
	// 标签为 NULL 时归一化为空切片。
	if nr.tags == nil {
		nr.tags = []string{}
	}
	// 返回加载好的笔记基础行。
	return nr, nil
}

// hydrateNoteViews 批量查询同步映射、校验目标可见性并计算实时同步状态以组装 NoteView 列表。
func (s *Service) hydrateNoteViews(ctx context.Context, actor space.Actor, list []noteRow) ([]NoteView, error) {
	// 预分配输出切片容量，保证空列表返回 [] 而非 nil。
	out := make([]NoteView, 0, len(list))
	// 入参为空时直接返回，避免无意义的 SQL 查询。
	if len(list) == 0 {
		return out, nil
	}
	// ids 用于批量 SQL 查询，noteMap 用于按笔记 ID 快速反查源内容与作者。
	ids := make([]uuid.UUID, len(list))
	noteMap := map[uuid.UUID]*noteRow{}
	// 建立索引并收集所有笔记 ID。
	for i := range list {
		ids[i] = list[i].id
		noteMap[list[i].id] = &list[i]
	}

	// syncMap 按 note_id 分组保存当前用户可见的同步目标视图。
	syncMap := map[uuid.UUID][]NoteSyncView{}
	// spaceAccessCache 缓存当前请求中空间可读性判定结果，避免重复查询权限。
	spaceAccessCache := map[uuid.UUID]bool{}
	// canReadSpace 带缓存判断当前用户是否可读取指定空间。
	canReadSpace := func(spaceID uuid.UUID) bool {
		// 命中缓存直接返回结果。
		if ok, hit := spaceAccessCache[spaceID]; hit {
			return ok
		}
		// 未命中时调用空间服务校验访问权。
		_, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
		ok := err == nil
		// 将判定结果写入本批次缓存。
		spaceAccessCache[spaceID] = ok
		return ok
	}

	// 批量查询所有笔记的同步映射并左连接目标文档、空间和闪念条目以计算同步状态。
	sRows, err := s.rt.Pool().Query(ctx, `
		SELECT sy.id, sy.note_id, sy.target_kind, sy.document_id, sy.inbox_item_id,
		       sy.target_space_id, COALESCE(sp.name, ''), sy.target_doc_type, sy.target_parent_id,
		       sy.auto_sync, sy.last_synced_hash, sy.last_synced_at,
		       d.title, d.status, d.content_md, d.visibility, d.owner_id, (d.id IS NULL OR d.deleted_at IS NOT NULL),
		       ib.user_id, ib.content_md, (ib.id IS NULL)
		FROM roadmap_note_syncs sy
		LEFT JOIN documents d ON d.id = sy.document_id
		LEFT JOIN spaces sp ON sp.id = sy.target_space_id
		LEFT JOIN inbox_items ib ON ib.id = sy.inbox_item_id
		WHERE sy.note_id = ANY($1::uuid[])
		ORDER BY sy.created_at ASC
	`, ids)
	if err != nil {
		return nil, err
	}
	// 及时关闭同步映射查询游标。
	defer sRows.Close()

	// 逐条解析同步映射并结合权限过滤与哈希比对得出 SyncState。
	for sRows.Next() {
		var (
			// sv 为待装配的同步映射视图。
			sv NoteSyncView
			// docTitle 为目标文档标题（左连接未命中时为 nil）。
			docTitle *string
			// docStatus 为目标文档发布状态。
			docStatus *string
			// docContent 为目标文档当前 Markdown 正文。
			docContent *string
			// docVis 为目标文档可见性覆盖值。
			docVis *string
			// docOwnerID 为目标文档所有者用户 ID。
			docOwnerID *uuid.UUID
			// docDeleted 标记目标文档不存在或已被软删除。
			docDeleted bool
			// inboxUserID 为关联闪念所属用户 ID。
			inboxUserID *uuid.UUID
			// inboxContent 为关联闪念当前正文内容。
			inboxContent *string
			// inboxDeleted 标记关联闪念是否已被删除。
			inboxDeleted bool
		)
		// 将查询列依次扫描到视图字段与临时变量。
		if err := sRows.Scan(
			&sv.ID, &sv.NoteID, &sv.TargetKind, &sv.DocumentID, &sv.InboxItemID,
			&sv.TargetSpaceID, &sv.TargetSpaceName, &sv.TargetDocType, &sv.TargetParentID,
			&sv.AutoSync, &sv.LastSyncedHash, &sv.LastSyncedAt,
			&docTitle, &docStatus, &docContent, &docVis, &docOwnerID, &docDeleted,
			&inboxUserID, &inboxContent, &inboxDeleted,
		); err != nil {
			return nil, err
		}
		// 反查对应的源笔记行，防御性跳过找不到归属的映射。
		nr := noteMap[sv.NoteID]
		if nr == nil {
			continue
		}
		// 判断当前请求者是否为该笔记作者本人。
		isAuthor := nr.authorID == actor.ID
		// 区分闪念收集箱目标与文档目标分别执行权限裁剪与哈希计算。
		if sv.TargetKind == "inbox" {
			// 闪念属于个人私密收集箱，非本人一律不暴露。
			if !isAuthor || (inboxUserID != nil && *inboxUserID != actor.ID) {
				continue
			}
			// 闪念目标使用固定展示名并回填删除标记。
			sv.TargetTitle = "闪念收集箱"
			sv.TargetDeleted = inboxDeleted
			// 计算按闪念格式拼接后的期望载荷哈希。
			expected := ComputeNoteHash(BuildInboxPayload(nr.title, nr.contentMd))
			// 若闪念仍存在，则计算其当前正文哈希用于冲突检测。
			targetHash := ""
			if !inboxDeleted && inboxContent != nil {
				targetHash = ComputeNoteHash(*inboxContent)
			}
			// 根据三方哈希与删除标记确定实时同步状态。
			sv.SyncState = ComputeSyncState(expected, sv.LastSyncedHash, targetHash, inboxDeleted)
		} else {
			// 非作者访问文档目标时需同时满足目标空间可读且目标文档非他人私有。
			if !isAuthor {
				// 无空间 ID 或当前用户无空间读权限时跳过该映射。
				if sv.TargetSpaceID == nil || !canReadSpace(*sv.TargetSpaceID) {
					continue
				}
				// 目标文档设为私有且所有者不是当前用户时跳过暴露。
				if docVis != nil && *docVis == space.VisPrivate && (docOwnerID == nil || *docOwnerID != actor.ID) {
					continue
				}
			}
			// 回填文档删除标记与展示标题。
			sv.TargetDeleted = docDeleted
			if docTitle != nil {
				sv.TargetTitle = *docTitle
			} else {
				sv.TargetTitle = "已删除文档"
			}
			// 文档存在状态值时写入视图。
			if docStatus != nil {
				sv.TargetStatus = *docStatus
			}
			// 计算源笔记正文的期望哈希。
			expected := ComputeNoteHash(nr.contentMd)
			// 若目标文档仍有效，则计算其当前正文哈希。
			targetHash := ""
			if !docDeleted && docContent != nil {
				targetHash = ComputeNoteHash(*docContent)
			}
			// 计算文档同步状态。
			sv.SyncState = ComputeSyncState(expected, sv.LastSyncedHash, targetHash, docDeleted)
		}
		// 将可见的同步视图挂载到对应笔记 ID 分组下。
		syncMap[sv.NoteID] = append(syncMap[sv.NoteID], sv)
	}
	// 检查同步映射游标读取是否发生错误。
	if err := sRows.Err(); err != nil {
		return nil, err
	}

	// 按输入顺序构造最终返回给调用方的 NoteView 切片。
	for _, nr := range list {
		syncs := syncMap[nr.id]
		// 无可见同步映射时兜底为空切片，避免 JSON 返回 null。
		if syncs == nil {
			syncs = []NoteSyncView{}
		}
		// 组装单条笔记完整视图，CanEdit 仅在当前用户为作者时置为 true。
		out = append(out, NoteView{
			ID:          nr.id,
			RoadmapID:   nr.roadmapID,
			NodeID:      nr.nodeID,
			NodeTitle:   nr.nodeTitle,
			AuthorID:    nr.authorID,
			AuthorName:  nr.authorName,
			CanEdit:     nr.authorID == actor.ID,
			Title:       nr.title,
			ContentMd:   nr.contentMd,
			Tags:        nr.tags,
			Visibility:  nr.visibility,
			ContentHash: nr.contentHash,
			Syncs:       syncs,
			CreatedAt:   nr.createdAt,
			UpdatedAt:   nr.updatedAt,
		})
	}
	// 返回水合后的笔记视图列表。
	return out, nil
}

// CreateNote 在路线图（或指定学习节点）下新增一条学习笔记。
func (s *Service) CreateNote(ctx context.Context, actor space.Actor, roadmapID uuid.UUID, in NoteInput) (NoteView, error) {
	// 校验当前用户对路线图的可读权并取得所属空间 ID。
	spaceID, err := s.requireReadableRoadmap(ctx, actor, roadmapID)
	if err != nil {
		return NoteView{}, err
	}
	// 去除标题首尾空白，标题不能为空。
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return NoteView{}, ErrInvalid
	}
	// 解析并规范化可见性，未传入时默认为作者私有 private。
	vis := strings.TrimSpace(in.Visibility)
	if vis == "" {
		vis = "private"
	}
	// 拒绝非法的可见性枚举值。
	if !isValidNoteVisibility(vis) {
		return NoteView{}, ErrInvalid
	}
	// 将笔记设为路线图共享前，要求当前用户具备所属空间的写入权限。
	if vis == "roadmap" {
		canWrite, wErr := s.canWriteSpace(ctx, actor, spaceID)
		if wErr != nil {
			return NoteView{}, wErr
		}
		if !canWrite {
			return NoteView{}, ErrForbidden
		}
	}
	// 若绑定了节点，则校验节点确实归属于当前路线图。
	if in.NodeID != nil {
		if err := s.ensureNodeInRoadmap(ctx, roadmapID, *in.NodeID); err != nil {
			return NoteView{}, err
		}
	}
	// 标准化标签并计算正文 SHA-256 哈希。
	tags := normalizeNoteTags(in.Tags)
	hash := ComputeNoteHash(in.ContentMd)

	// noteID 接收新建笔记返回的主键。
	var noteID uuid.UUID
	// 插入笔记记录并通过 RETURNING id 取回新主键。
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmap_notes (roadmap_id, node_id, author_id, title, content_md, tags, visibility, content_hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id
	`, roadmapID, in.NodeID, actor.ID, title, in.ContentMd, tags, vis, hash).Scan(&noteID)
	if err != nil {
		return NoteView{}, err
	}
	// 回查并返回完整的笔记视图。
	return s.GetNote(ctx, actor, roadmapID, noteID)
}

// UpdateNote 更新本人路线图笔记，并在需要时触发已启用自动同步的目标推送。
func (s *Service) UpdateNote(ctx context.Context, actor space.Actor, roadmapID, noteID uuid.UUID, in NotePatchInput) (NoteSaveResult, error) {
	// 校验路线图可读性并获取所属空间 ID。
	spaceID, err := s.requireReadableRoadmap(ctx, actor, roadmapID)
	if err != nil {
		return NoteSaveResult{}, err
	}
	// 加载待更新笔记的当前状态。
	cur, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return NoteSaveResult{}, err
	}
	// 仅允许笔记作者本人执行修改。
	if cur.authorID != actor.ID {
		return NoteSaveResult{}, ErrForbidden
	}

	// 标题默认沿用原值；若传入新标题则校验非空。
	nextTitle := cur.title
	if in.Title != nil {
		trimmed := strings.TrimSpace(*in.Title)
		if trimmed == "" {
			return NoteSaveResult{}, ErrInvalid
		}
		nextTitle = trimmed
	}
	// 正文默认沿用原值；若传入指针则替换为新正文。
	nextContent := cur.contentMd
	if in.ContentMd != nil {
		nextContent = *in.ContentMd
	}
	// 标签默认沿用原值；传入非 nil 切片时重新标准化（允许传空切片清空标签）。
	nextTags := cur.tags
	if in.Tags != nil {
		nextTags = normalizeNoteTags(in.Tags)
	}
	// 可见性默认沿用原值。
	nextVis := cur.visibility
	if in.Visibility != nil {
		trimmed := strings.TrimSpace(*in.Visibility)
		// 校验新可见性枚举是否合法。
		if !isValidNoteVisibility(trimmed) {
			return NoteSaveResult{}, ErrInvalid
		}
		// 由私有切换为路线图共享时，校验当前用户对该空间具有写权限。
		if trimmed == "roadmap" && cur.visibility != "roadmap" {
			canWrite, wErr := s.canWriteSpace(ctx, actor, spaceID)
			if wErr != nil {
				return NoteSaveResult{}, wErr
			}
			if !canWrite {
				return NoteSaveResult{}, ErrForbidden
			}
		}
		nextVis = trimmed
	}
	// 节点绑定默认沿用原值；ClearNodeID 优先于 NodeID。
	nextNodeID := cur.nodeID
	if in.ClearNodeID {
		nextNodeID = nil
	} else if in.NodeID != nil {
		// 更换绑定节点前确认新节点属于当前路线图。
		if err := s.ensureNodeInRoadmap(ctx, roadmapID, *in.NodeID); err != nil {
			return NoteSaveResult{}, err
		}
		nextNodeID = in.NodeID
	}

	// 按最终正文重新计算内容哈希。
	nextHash := ComputeNoteHash(nextContent)
	// 执行 UPDATE 写回笔记各字段并刷新 updated_at。
	if _, err := s.rt.Pool().Exec(ctx, `
		UPDATE roadmap_notes
		SET node_id = $3, title = $4, content_md = $5, tags = $6, visibility = $7,
		    content_hash = $8, updated_at = now()
		WHERE id = $1 AND roadmap_id = $2
	`, noteID, roadmapID, nextNodeID, nextTitle, nextContent, nextTags, nextVis, nextHash); err != nil {
		return NoteSaveResult{}, err
	}

	// autoResults 收集本次保存触发的所有自动同步结果。
	autoResults := []AutoSyncResult{}
	// 仅当标题、正文或标签任一发生变化时才认为内容已变更。
	contentChanged := nextTitle != cur.title || nextContent != cur.contentMd || !sameStringSlice(nextTags, cur.tags)
	// 内容有变更且未显式跳过自动同步时，查询并依次推送启用 auto_sync 的映射。
	if contentChanged && !in.SkipAutoSync {
		rows, qErr := s.rt.Pool().Query(ctx, `
			SELECT id, target_kind FROM roadmap_note_syncs
			WHERE note_id = $1 AND auto_sync = true
			ORDER BY created_at ASC
		`, noteID)
		// 查询自动同步目标失败时不阻塞笔记保存本身。
		if qErr == nil {
			// autoTarget 暂存单个待自动推送的同步映射标识与目标类型。
			type autoTarget struct {
				// id 为同步映射记录 ID。
				id uuid.UUID
				// kind 为目标类型（document / inbox）。
				kind string
			}
			// targets 先完整读出待同步列表再释放连接，避免在持游标期间发起嵌套写查询。
			targets := []autoTarget{}
			for rows.Next() {
				var t autoTarget
				if sErr := rows.Scan(&t.id, &t.kind); sErr == nil {
					targets = append(targets, t)
				}
			}
			// 主动关闭游标以归还数据库连接池槽位。
			rows.Close()
			// 逐个执行同步并记录成功或失败结果，单个失败不影响后续目标。
			for _, t := range targets {
				sid := t.id
				res, sErr := s.SyncNote(ctx, actor, roadmapID, noteID, SyncNoteInput{
					SyncID:     &sid,
					TargetKind: t.kind,
				})
				// 根据同步结果记录错误码/提示或最新同步状态。
				if sErr != nil {
					autoResults = append(autoResults, AutoSyncResult{
						SyncID:     t.id,
						TargetKind: t.kind,
						OK:         false,
						Status:     syncErrorCode(sErr),
						Error:      syncErrorMessage(sErr),
					})
				} else {
					autoResults = append(autoResults, AutoSyncResult{
						SyncID:      res.Sync.ID,
						TargetKind:  res.Sync.TargetKind,
						TargetTitle: res.Sync.TargetTitle,
						OK:          true,
						Status:      res.Sync.SyncState,
					})
				}
			}
		}
	}

	// 重新加载笔记视图以返回最新同步状态与更新时间。
	updated, err := s.GetNote(ctx, actor, roadmapID, noteID)
	if err != nil {
		return NoteSaveResult{}, err
	}
	// 返回更新后的笔记及自动同步结果数组。
	return NoteSaveResult{Note: updated, AutoSyncResults: autoResults}, nil
}

// DeleteNote 删除本人路线图笔记（保留已同步到博客/方案/手册/闪念的目标内容）。
func (s *Service) DeleteNote(ctx context.Context, actor space.Actor, roadmapID, noteID uuid.UUID) error {
	// 校验路线图可读性。
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	// 加载待删除笔记记录。
	cur, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return err
	}
	// 仅允许笔记作者本人删除。
	if cur.authorID != actor.ID {
		return ErrForbidden
	}
	// 仅删除路线图笔记主表记录，目标文档与闪念保持独立留存。
	_, err = s.rt.Pool().Exec(ctx, `DELETE FROM roadmap_notes WHERE id = $1 AND roadmap_id = $2`, noteID, roadmapID)
	return err
}

// CreateNoteFromCheckin 将本人一条学习打卡心得一键转为路线图笔记。
func (s *Service) CreateNoteFromCheckin(ctx context.Context, actor space.Actor, roadmapID, checkinID uuid.UUID) (NoteView, error) {
	// 校验当前用户可访问该路线图。
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return NoteView{}, err
	}
	var (
		// nodeID 为打卡关联的节点 ID，可为空。
		nodeID *uuid.UUID
		// checkinDate 为打卡日期文本。
		checkinDate string
		// durationMin 为学习时长（分钟）。
		durationMin int
		// artifactRaw 为产出链接 JSON 数组原始字节。
		artifactRaw json.RawMessage
		// reflectionMd 为学习心得 Markdown 正文。
		reflectionMd string
		// roadmapTitle 为所属路线图标题。
		roadmapTitle string
		// nodeTitle 为关联节点标题，可为空。
		nodeTitle *string
	)
	// 限定仅允许读取当前用户自己在指定路线图下的打卡记录。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT c.node_id, c.checkin_date::text, c.duration_minutes, c.artifact_urls, c.reflection_md,
		       COALESCE(r.title, ''), nd.title
		FROM learning_checkins c
		LEFT JOIN roadmaps r ON r.id = c.roadmap_id
		LEFT JOIN roadmap_nodes nd ON nd.id = c.node_id
		WHERE c.id = $1 AND c.user_id = $2 AND c.roadmap_id = $3
	`, checkinID, actor.ID, roadmapID).Scan(
		&nodeID, &checkinDate, &durationMin, &artifactRaw, &reflectionMd, &roadmapTitle, &nodeTitle,
	)
	// 打卡不存在或非本人记录统一返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return NoteView{}, ErrNotFound
	}
	// 其他数据库错误直接返回。
	if err != nil {
		return NoteView{}, err
	}
	// 尝试将产出链接 JSON 反序列化为字符串切片（解析失败时保持空切片）。
	artifacts := []string{}
	_ = json.Unmarshal(artifactRaw, &artifacts)
	// 解引用可空的节点标题指针。
	nt := ""
	if nodeTitle != nil {
		nt = *nodeTitle
	}
	// 将打卡元数据与心得组装为笔记标题和 Markdown 正文。
	loc := httpx.LocaleFromContext(ctx)
	title, content := BuildCheckinNoteDraftForLocale(roadmapTitle, nt, checkinDate, durationMin, artifacts, reflectionMd, loc)
	tag := "打卡"
	if loc == httpx.LocaleEN {
		tag = "check-in"
	}
	// 复用 CreateNote 创建一条带标签的私有笔记。
	return s.CreateNote(ctx, actor, roadmapID, NoteInput{
		NodeID:     nodeID,
		Title:      title,
		ContentMd:  content,
		Tags:       []string{tag},
		Visibility: "private",
	})
}

// SyncNote 将路线图笔记创建或同步到博客/技术方案/工程手册/排障 FAQ/闪念收集箱。
func (s *Service) SyncNote(ctx context.Context, actor space.Actor, roadmapID, noteID uuid.UUID, in SyncNoteInput) (SyncNoteResult, error) {
	// 校验路线图可读性并记录路线图所属空间 ID（用于新建默认目标空间与附件跨空间拷贝判断）。
	roadmapSpaceID, err := s.requireReadableRoadmap(ctx, actor, roadmapID)
	if err != nil {
		return SyncNoteResult{}, err
	}
	// 读取源笔记记录。
	nr, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return SyncNoteResult{}, err
	}
	// 仅允许笔记作者本人发起同步。
	if nr.authorID != actor.ID {
		return SyncNoteResult{}, ErrForbidden
	}

	// 规范化同步目标类型，未指定时默认同步到文档。
	kind := strings.TrimSpace(in.TargetKind)
	if kind == "" {
		kind = "document"
	}
	// 拒绝非法目标类型。
	if !isValidTargetKind(kind) {
		return SyncNoteResult{}, ErrInvalid
	}

	// syncID 接收本次创建或更新后的同步映射 ID。
	var syncID uuid.UUID
	// 按目标类型分发到闪念或文档同步实现，并校验对应服务依赖已注入。
	if kind == "inbox" {
		if s.inbox == nil {
			return SyncNoteResult{}, errors.New("inbox service not configured")
		}
		syncID, err = s.syncNoteToInbox(ctx, actor, nr, in)
	} else {
		if s.docs == nil {
			return SyncNoteResult{}, errors.New("document service not configured")
		}
		syncID, err = s.syncNoteToDocument(ctx, actor, roadmapSpaceID, nr, in)
	}
	// 同步过程失败直接返回错误（包括冲突、权限、敏感凭证拦截等）。
	if err != nil {
		return SyncNoteResult{}, err
	}

	// 重新获取完整笔记视图以便返回最新同步清单。
	note, err := s.GetNote(ctx, actor, roadmapID, noteID)
	if err != nil {
		return SyncNoteResult{}, err
	}
	// 从最新同步列表中找到本次操作的映射记录。
	var matched NoteSyncView
	for _, sv := range note.Syncs {
		if sv.ID == syncID {
			matched = sv
			break
		}
	}
	// 返回目标同步映射视图与最新笔记视图。
	return SyncNoteResult{Sync: matched, Note: note}, nil
}

// syncNoteToInbox 将笔记内容创建为新闪念或更新已关联的闪念条目。
func (s *Service) syncNoteToInbox(ctx context.Context, actor space.Actor, nr noteRow, in SyncNoteInput) (uuid.UUID, error) {
	// 组装避免重复一级标题的闪念 Markdown 载荷并计算哈希。
	payload := BuildInboxPayload(nr.title, nr.contentMd)
	payloadHash := ComputeNoteHash(payload)

	// 若指定 SyncID，则走更新既有闪念同步映射分支。
	if in.SyncID != nil {
		var (
			// inboxItemID 为关联的闪念记录主键指针。
			inboxItemID *uuid.UUID
			// lastSyncedHash 为上次同步时记录的基准哈希。
			lastSyncedHash string
			// curAuto 为当前映射保存的自动同步开关状态。
			curAuto bool
		)
		// 查询映射记录，确保其归属于当前笔记且目标类型为 inbox。
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT inbox_item_id, last_synced_hash, auto_sync
			FROM roadmap_note_syncs
			WHERE id = $1 AND note_id = $2 AND target_kind = 'inbox'
		`, *in.SyncID, nr.id).Scan(&inboxItemID, &lastSyncedHash, &curAuto)
		// 映射不存在或未关联闪念 ID 时返回 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) || inboxItemID == nil {
			return uuid.Nil, ErrNotFound
		}
		// 其他数据库错误直接返回。
		if err != nil {
			return uuid.Nil, err
		}
		// existingContent 接收闪念当前的正文内容用于冲突检测。
		var existingContent string
		// 限定仅能访问当前用户自己的闪念条目。
		err = s.rt.Pool().QueryRow(ctx, `
			SELECT content_md FROM inbox_items WHERE id = $1 AND user_id = $2
		`, *inboxItemID, actor.ID).Scan(&existingContent)
		// 闪念已不存在时返回 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrNotFound
		}
		// 其他查询错误直接透传。
		if err != nil {
			return uuid.Nil, err
		}
		// 校验目标是否被独立修改；冲突且未确认强制覆盖时阻断。
		state := ComputeSyncState(payloadHash, lastSyncedHash, ComputeNoteHash(existingContent), false)
		if state == "conflict" && !in.ForceOverwrite {
			return uuid.Nil, ErrSyncConflict
		}
		// 调用闪念服务更新正文与标签。
		if _, err := s.inbox.Update(ctx, actor.ID, *inboxItemID, &payload, nr.tags); err != nil {
			return uuid.Nil, err
		}
		// 自动同步开关默认沿用原值；请求显式传入时以请求为准。
		nextAuto := curAuto
		if in.AutoSync != nil {
			nextAuto = *in.AutoSync
		}
		// 刷新映射表的基准哈希、同步时间和自动同步开关。
		if _, err := s.rt.Pool().Exec(ctx, `
			UPDATE roadmap_note_syncs
			SET last_synced_hash = $2, last_synced_at = now(), auto_sync = $3
			WHERE id = $1
		`, *in.SyncID, payloadHash, nextAuto); err != nil {
			return uuid.Nil, err
		}
		// 返回已更新的映射 ID。
		return *in.SyncID, nil
	}

	// 新建同步映射：先调用闪念服务创建一条新的个人闪念（来源 URL 留空）。
	item, err := s.inbox.Create(ctx, actor.ID, payload, nr.tags, "")
	if err != nil {
		return uuid.Nil, err
	}
	// 新映射默认关闭自动同步，除非请求显式开启。
	autoSync := false
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}
	// syncID 接收新插入映射记录的主键。
	var syncID uuid.UUID
	// 插入闪念同步映射记录并返回生成的 ID。
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmap_note_syncs (
			note_id, target_kind, inbox_item_id, auto_sync, last_synced_hash, last_synced_at
		)
		VALUES ($1, 'inbox', $2, $3, $4, now())
		RETURNING id
	`, nr.id, item.ID, autoSync, payloadHash).Scan(&syncID)
	// 返回新建映射 ID 与可能的写入错误。
	return syncID, err
}

// syncNoteToDocument 执行笔记到文档的同步（支持更新既有映射、绑定已有文档和新建文档三种模式）。
func (s *Service) syncNoteToDocument(ctx context.Context, actor space.Actor, roadmapSpaceID uuid.UUID, nr noteRow, in SyncNoteInput) (uuid.UUID, error) {
	// 计算源笔记正文哈希用于冲突检测。
	noteHash := ComputeNoteHash(nr.contentMd)
	// 构造写回目标文档 source_meta 的溯源 JSON 元数据（忽略 marshal 错误因字段均为基础字符串/nil）。
	sourceMeta, _ := json.Marshal(map[string]any{
		"origin":     "roadmap_note",
		"roadmap_id": nr.roadmapID.String(),
		"node_id":    uuidStringPtr(nr.nodeID),
		"note_id":    nr.id.String(),
	})

	var (
		// syncID 为最终创建或更新的同步映射 ID。
		syncID uuid.UUID
		// targetDocID 为目标文档 ID。
		targetDocID uuid.UUID
		// targetSpaceID 为目标文档所属空间 ID。
		targetSpaceID uuid.UUID
		// targetDocType 为目标文档类型。
		targetDocType string
		// targetParentID 为目标文档父目录 ID。
		targetParentID *uuid.UUID
		// autoSync 为同步映射的自动同步开关状态。
		autoSync bool
		// lastSyncedHash 为上次同步时保存的基准哈希。
		lastSyncedHash string
	)

	// Case A: 推送更新既有同步映射。
	if in.SyncID != nil {
		// docIDPtr/spaceIDPtr/docTypePtr 接收数据库中可为空的关联列。
		var docIDPtr *uuid.UUID
		var spaceIDPtr *uuid.UUID
		var docTypePtr *string
		// 读取既有文档同步映射详情，限定归属于当前笔记且目标类型为 document。
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT id, document_id, target_space_id, target_doc_type, target_parent_id, auto_sync, last_synced_hash
			FROM roadmap_note_syncs
			WHERE id = $1 AND note_id = $2 AND target_kind = 'document'
		`, *in.SyncID, nr.id).Scan(&syncID, &docIDPtr, &spaceIDPtr, &docTypePtr, &targetParentID, &autoSync, &lastSyncedHash)
		// 映射不存在或未关联文档 ID 时返回 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) || docIDPtr == nil {
			return uuid.Nil, ErrNotFound
		}
		// 其他数据库错误直接透传。
		if err != nil {
			return uuid.Nil, err
		}
		// 解引用目标文档 ID 并通过文档服务读取目标文档现状。
		targetDocID = *docIDPtr
		existing, err := s.docs.Get(ctx, actor, targetDocID)
		if err != nil {
			return uuid.Nil, err
		}
		// 校验当前用户是否具备目标文档所属空间的写权限。
		canWrite, wErr := s.canWriteSpace(ctx, actor, existing.SpaceID)
		if wErr != nil {
			return uuid.Nil, wErr
		}
		if !canWrite {
			return uuid.Nil, ErrForbidden
		}
		// 以目标文档当前真实的空间与文档类型为准。
		targetSpaceID = existing.SpaceID
		targetDocType = existing.DocType

		// 执行冲突判定；若目标文档已被独立修改且未强制覆盖则返回冲突错误。
		state := ComputeSyncState(noteHash, lastSyncedHash, ComputeNoteHash(existing.ContentMd), false)
		if state == "conflict" && !in.ForceOverwrite {
			return uuid.Nil, ErrSyncConflict
		}

		// 标题优先采用请求覆盖值，其次沿用笔记标题，最后保留原文档标题。
		nextTitle := existing.Title
		if t := strings.TrimSpace(in.TargetTitle); t != "" {
			nextTitle = t
		} else if strings.TrimSpace(nr.title) != "" {
			nextTitle = nr.title
		}
		// 默认使用笔记正文；若跨空间且存在附件服务则尝试克隆附件并重写 Markdown 引用链接。
		content := nr.contentMd
		if s.assets != nil && targetSpaceID != roadmapSpaceID {
			if rewritten, _, _, cErr := s.assets.CloneMarkdownAssets(ctx, actor, targetSpaceID, content); cErr == nil {
				content = rewritten
			}
		}
		// 使用最终落盘内容（含可能重写后的附件链接）计算同步基准哈希。
		targetHash := ComputeNoteHash(content)
		// 若请求要求发布或目标文档原本已发布，则同步后继续保持发布状态。
		shouldPublish := in.Publish || existing.Status == "published"
		// 若涉及公开内容或发布操作，先执行敏感凭证扫描预检。
		if err := s.checkPublicSecretScan(ctx, targetSpaceID, existing.Visibility, nextTitle, content, shouldPublish, in.BypassSecretScan); err != nil {
			return uuid.Nil, err
		}
		// 更新目标文档标题、正文和标签。
		if _, err := s.docs.Update(ctx, actor, targetDocID, doc.UpdateInput{
			Title:            &nextTitle,
			ContentMd:        &content,
			Tags:             nr.tags,
			BypassSecretScan: in.BypassSecretScan,
		}); err != nil {
			return uuid.Nil, err
		}
		// 需要发布时调用文档服务发布接口并透传跳过扫描选项。
		if shouldPublish {
			if _, err := s.docs.PublishWithOptions(ctx, actor, targetDocID, in.BypassSecretScan); err != nil {
				return uuid.Nil, err
			}
		}
		// 回填目标文档来源类型为 roadmap 及溯源 JSON（非核心失败不阻断同步主流程）。
		_, _ = s.rt.Pool().Exec(ctx, `
			UPDATE documents SET source_type = 'roadmap', source_meta = $2::jsonb WHERE id = $1
		`, targetDocID, string(sourceMeta))
		// 请求显式指定自动同步开关时覆盖原设置。
		if in.AutoSync != nil {
			autoSync = *in.AutoSync
		}
		// 更新同步映射的空间、类型、自动同步开关、基准哈希与同步时间戳。
		if _, err := s.rt.Pool().Exec(ctx, `
			UPDATE roadmap_note_syncs
			SET target_space_id = $2, target_doc_type = $3, auto_sync = $4,
			    last_synced_hash = $5, last_synced_at = now()
			WHERE id = $1
		`, syncID, targetSpaceID, targetDocType, autoSync, targetHash); err != nil {
			return uuid.Nil, err
		}
		// 确保路线图节点记录了该关联文档，并按需回填打卡记录的推广文档 ID。
		s.ensureNodeLinkedDoc(ctx, nr.nodeID, targetDocID)
		s.maybeSetCheckinPromotedDoc(ctx, actor.ID, in.CheckinID, targetDocID)
		return syncID, nil
	}

	// Case B: 绑定已有文档（可选仅建立关联或覆盖推送）。
	if in.ExistingDocumentID != nil {
		// 读取待绑定的既有文档并校验空间写权限。
		existing, err := s.docs.Get(ctx, actor, *in.ExistingDocumentID)
		if err != nil {
			return uuid.Nil, err
		}
		canWrite, wErr := s.canWriteSpace(ctx, actor, existing.SpaceID)
		if wErr != nil {
			return uuid.Nil, wErr
		}
		if !canWrite {
			return uuid.Nil, ErrForbidden
		}
		// 记录目标文档的空间、类型与父目录信息。
		targetDocID = existing.ID
		targetSpaceID = existing.SpaceID
		targetDocType = existing.DocType
		targetParentID = existing.ParentID

		// 若该笔记与文档之间已存在映射，则复用 Case A 逻辑直接更新既有映射。
		var existingSyncID uuid.UUID
		if err := s.rt.Pool().QueryRow(ctx, `
			SELECT id FROM roadmap_note_syncs WHERE note_id = $1 AND document_id = $2
		`, nr.id, targetDocID).Scan(&existingSyncID); err == nil {
			in.SyncID = &existingSyncID
			return s.syncNoteToDocument(ctx, actor, roadmapSpaceID, nr, in)
		}

		// syncedHash 保存本次映射建立后的初始基准哈希。
		syncedHash := noteHash
		// LinkOnly 模式下不覆盖文档内容，基准哈希取目标文档现有正文哈希。
		if in.LinkOnly {
			syncedHash = ComputeNoteHash(existing.ContentMd)
		} else {
			// 非仅关联模式：目标文档已有内容且与笔记不一致时，未确认覆盖则报冲突。
			existingHash := ComputeNoteHash(existing.ContentMd)
			if strings.TrimSpace(existing.ContentMd) != "" && existingHash != noteHash && !in.ForceOverwrite {
				return uuid.Nil, ErrSyncConflict
			}
			// 标题默认保留原文档标题，请求显式传入 TargetTitle 时覆盖。
			nextTitle := existing.Title
			if t := strings.TrimSpace(in.TargetTitle); t != "" {
				nextTitle = t
			}
			// 跨空间时尝试克隆笔记中引用的 Markdown 附件资源。
			content := nr.contentMd
			if s.assets != nil && targetSpaceID != roadmapSpaceID {
				if rewritten, _, _, cErr := s.assets.CloneMarkdownAssets(ctx, actor, targetSpaceID, content); cErr == nil {
					content = rewritten
				}
			}
			// 以最终写入内容计算基准哈希，并判定是否需要发布。
			syncedHash = ComputeNoteHash(content)
			shouldPublish := in.Publish || existing.Status == "published"
			// 写前执行公开内容敏感凭证扫描预检。
			if err := s.checkPublicSecretScan(ctx, targetSpaceID, existing.Visibility, nextTitle, content, shouldPublish, in.BypassSecretScan); err != nil {
				return uuid.Nil, err
			}
			// 调用文档服务覆盖更新目标文档。
			if _, err := s.docs.Update(ctx, actor, targetDocID, doc.UpdateInput{
				Title:            &nextTitle,
				ContentMd:        &content,
				Tags:             nr.tags,
				BypassSecretScan: in.BypassSecretScan,
			}); err != nil {
				return uuid.Nil, err
			}
			// 若需要保持或变为已发布状态，则调用发布接口。
			if shouldPublish {
				if _, err := s.docs.PublishWithOptions(ctx, actor, targetDocID, in.BypassSecretScan); err != nil {
					return uuid.Nil, err
				}
			}
			// 回填目标文档来源字段与溯源 JSON。
			_, _ = s.rt.Pool().Exec(ctx, `
				UPDATE documents SET source_type = 'roadmap', source_meta = $2::jsonb WHERE id = $1
			`, targetDocID, string(sourceMeta))
		}
		// 若请求指定了自动同步开关则采用请求值（未指定默认 false）。
		if in.AutoSync != nil {
			autoSync = *in.AutoSync
		}
		// 写入新的文档同步映射记录并返回生成的 syncID。
		if err := s.rt.Pool().QueryRow(ctx, `
			INSERT INTO roadmap_note_syncs (
				note_id, target_kind, document_id, target_space_id, target_doc_type,
				target_parent_id, auto_sync, last_synced_hash, last_synced_at
			)
			VALUES ($1, 'document', $2, $3, $4, $5, $6, $7, now())
			RETURNING id
		`, nr.id, targetDocID, targetSpaceID, targetDocType, targetParentID, autoSync, syncedHash).Scan(&syncID); err != nil {
			return uuid.Nil, err
		}
		// 维护节点关联文档列表并按需更新打卡推广文档 ID。
		s.ensureNodeLinkedDoc(ctx, nr.nodeID, targetDocID)
		s.maybeSetCheckinPromotedDoc(ctx, actor.ID, in.CheckinID, targetDocID)
		return syncID, nil
	}

	// Case C: 在目标空间新建博客 / 方案 / 手册 / FAQ 文档并同步。
	// 目标空间未指定或为零值 UUID 时默认沿用路线图所属空间。
	targetSpaceID = roadmapSpaceID
	if in.TargetSpaceID != nil && *in.TargetSpaceID != uuid.Nil {
		targetSpaceID = *in.TargetSpaceID
	}
	// 目标文档类型未指定时默认为技术文档 tech_doc。
	targetDocType = strings.TrimSpace(in.TargetDocType)
	if targetDocType == "" {
		targetDocType = "tech_doc"
	}
	// 拒绝不支持的文档类型。
	if !isValidDocType(targetDocType) {
		return uuid.Nil, ErrInvalid
	}
	// 校验当前用户对目标空间具备写入权限。
	canWrite, wErr := s.canWriteSpace(ctx, actor, targetSpaceID)
	if wErr != nil {
		return uuid.Nil, wErr
	}
	if !canWrite {
		return uuid.Nil, ErrForbidden
	}
	// 新建文档标题优先采用请求传入值，为空则回退至笔记标题。
	title := strings.TrimSpace(in.TargetTitle)
	if title == "" {
		title = nr.title
	}
	// 跨空间新建时尝试克隆正文内引用的附件资源并重写路径。
	createContent := nr.contentMd
	if s.assets != nil && targetSpaceID != roadmapSpaceID {
		if rewritten, _, _, cErr := s.assets.CloneMarkdownAssets(ctx, actor, targetSpaceID, createContent); cErr == nil {
			createContent = rewritten
		}
	}
	// 使用最终正文计算首次同步的基准哈希。
	createdHash := ComputeNoteHash(createContent)
	// 创建前预检公开空间密钥扫描，避免被阻断后留下多余草稿。
	if err := s.checkPublicSecretScan(ctx, targetSpaceID, nil, title, createContent, in.Publish, in.BypassSecretScan); err != nil {
		return uuid.Nil, err
	}
	// 调用文档服务创建非目录类型的目标文档。
	created, err := s.docs.Create(ctx, actor, targetSpaceID, doc.CreateInput{
		ParentID:  in.TargetParentID,
		IsFolder:  false,
		Title:     title,
		DocType:   targetDocType,
		ContentMd: createContent,
	})
	if err != nil {
		return uuid.Nil, err
	}
	// 源笔记含标签时补充更新新建文档标签（忽略次要失败以免留下孤立文档或中断流程）。
	if len(nr.tags) > 0 {
		_, _ = s.docs.Update(ctx, actor, created.ID, doc.UpdateInput{Tags: nr.tags})
	}
	// 记录文档来源于路线图笔记及溯源 JSON。
	_, _ = s.rt.Pool().Exec(ctx, `
		UPDATE documents SET source_type = 'roadmap', source_meta = $2::jsonb WHERE id = $1
	`, created.ID, string(sourceMeta))
	// 若请求勾选立即发布，则调用发布接口。
	if in.Publish {
		if _, err := s.docs.PublishWithOptions(ctx, actor, created.ID, in.BypassSecretScan); err != nil {
			return uuid.Nil, err
		}
	}
	// 若请求显式指定自动同步开关则采用请求值。
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}
	// 插入新建文档对应的同步映射记录并返回 syncID。
	if err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmap_note_syncs (
			note_id, target_kind, document_id, target_space_id, target_doc_type,
			target_parent_id, auto_sync, last_synced_hash, last_synced_at
		)
		VALUES ($1, 'document', $2, $3, $4, $5, $6, $7, now())
		RETURNING id
	`, nr.id, created.ID, targetSpaceID, targetDocType, in.TargetParentID, autoSync, createdHash).Scan(&syncID); err != nil {
		return uuid.Nil, err
	}
	// 将新建文档挂入路线图节点关联列表并按需回填打卡记录的推广文档 ID。
	s.ensureNodeLinkedDoc(ctx, nr.nodeID, created.ID)
	s.maybeSetCheckinPromotedDoc(ctx, actor.ID, in.CheckinID, created.ID)
	return syncID, nil
}

// UpdateNoteSync 切换某条同步映射的自动同步开关。
func (s *Service) UpdateNoteSync(ctx context.Context, actor space.Actor, roadmapID, noteID, syncID uuid.UUID, autoSync bool) (NoteView, error) {
	// 校验路线图可读性。
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return NoteView{}, err
	}
	// 加载源笔记记录。
	nr, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return NoteView{}, err
	}
	// 仅允许笔记作者本人调整同步开关。
	if nr.authorID != actor.ID {
		return NoteView{}, ErrForbidden
	}
	// 按映射 ID 与笔记 ID 执行更新。
	tag, err := s.rt.Pool().Exec(ctx, `
		UPDATE roadmap_note_syncs SET auto_sync = $3 WHERE id = $1 AND note_id = $2
	`, syncID, noteID, autoSync)
	if err != nil {
		return NoteView{}, err
	}
	// 未命中任何记录时返回 ErrNotFound。
	if tag.RowsAffected() == 0 {
		return NoteView{}, ErrNotFound
	}
	// 回查并返回更新后的笔记完整视图。
	return s.GetNote(ctx, actor, roadmapID, noteID)
}

// DeleteNoteSync 解除同步映射（保留目标文档或闪念本身）。
func (s *Service) DeleteNoteSync(ctx context.Context, actor space.Actor, roadmapID, noteID, syncID uuid.UUID, unlinkNode bool) (NoteView, error) {
	// 校验路线图可读性。
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return NoteView{}, err
	}
	// 读取源笔记记录。
	nr, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return NoteView{}, err
	}
	// 仅允许笔记作者本人解除同步映射。
	if nr.authorID != actor.ID {
		return NoteView{}, ErrForbidden
	}
	// docID 接收被删除映射原本关联的文档 ID（闪念映射为 nil）。
	var docID *uuid.UUID
	// 删除映射记录并通过 RETURNING document_id 判断是否涉及节点关联文档解绑。
	err = s.rt.Pool().QueryRow(ctx, `
		DELETE FROM roadmap_note_syncs
		WHERE id = $1 AND note_id = $2
		RETURNING document_id
	`, syncID, noteID).Scan(&docID)
	// 未找到对应映射时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return NoteView{}, ErrNotFound
	}
	// 其他数据库错误直接返回。
	if err != nil {
		return NoteView{}, err
	}
	// 若要求同时解绑节点关联文档，且当前笔记绑定了节点且映射指向了文档，则检查是否还有其他笔记仍引用该文档。
	if unlinkNode && nr.nodeID != nil && docID != nil {
		var stillLinked bool
		// 查询同节点下是否仍存在其他指向同一文档的同步映射。
		_ = s.rt.Pool().QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM roadmap_note_syncs sy
				JOIN roadmap_notes rn ON rn.id = sy.note_id
				WHERE rn.node_id = $1 AND sy.document_id = $2
			)
		`, *nr.nodeID, *docID).Scan(&stillLinked)
		// 已无任何笔记继续同步到此文档时，从节点的 linked_doc_ids 数组中移除该文档 ID。
		if !stillLinked {
			_, _ = s.rt.Pool().Exec(ctx, `
				UPDATE roadmap_nodes
				SET linked_doc_ids = array_remove(linked_doc_ids, $2)
				WHERE id = $1
			`, *nr.nodeID, *docID)
		}
	}
	// 返回解除映射后的最新笔记视图。
	return s.GetNote(ctx, actor, roadmapID, noteID)
}

// checkPublicSecretScan 在写入或发布公开文档前按空间策略执行敏感凭证扫描拦截。
func (s *Service) checkPublicSecretScan(ctx context.Context, spaceID uuid.UUID, docVis *string, title, content string, publishing, bypass bool) error {
	// 既不发布且文档可见性也非公开时无需预检，直接放行。
	if !publishing && (docVis == nil || *docVis != space.VisPublic) {
		return nil
	}
	// spaceVis 接收空间默认可见性，rawSettings 接收空间策略 JSON 配置。
	var spaceVis string
	var rawSettings []byte
	// 读取目标空间可见性与设置。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT visibility, settings FROM spaces WHERE id = $1`, spaceID).Scan(&spaceVis, &rawSettings); err != nil {
		return err
	}
	// 文档显式设置了可见性时优先以文档可见性为准，否则继承空间可见性。
	effVis := spaceVis
	if docVis != nil && *docVis != "" {
		effVis = *docVis
	}
	// 有效可见性非公开时跳过密钥扫描。
	if effVis != space.VisPublic {
		return nil
	}
	// 空间策略未启用密钥扫描时直接放行。
	if !security.ParseSpacePolicy(rawSettings).SecretScanEnabled {
		return nil
	}
	// 合并标题与正文执行敏感凭证扫描。
	res := security.Scan(title + "\n" + content)
	// 命中阻断级发现且未传入 bypass 标志时返回 SecretScanError。
	if res.HasBlockingFindings() && !bypass {
		return &doc.SecretScanError{Result: res}
	}
	// 未命中阻断或已允许绕过，校验通过。
	return nil
}

// ensureNodeLinkedDoc 幂等地将目标文档 ID 追加到路线图节点的 linked_doc_ids 数组中。
func (s *Service) ensureNodeLinkedDoc(ctx context.Context, nodeID *uuid.UUID, docID uuid.UUID) {
	// 笔记未绑定节点时无需更新。
	if nodeID == nil {
		return
	}
	// 仅在文档 ID 尚未存在于数组时追加，避免重复元素（忽略非关键更新错误）。
	_, _ = s.rt.Pool().Exec(ctx, `
		UPDATE roadmap_nodes
		SET linked_doc_ids = array_append(linked_doc_ids, $2)
		WHERE id = $1 AND NOT ($2 = ANY(linked_doc_ids))
	`, *nodeID, docID)
}

// maybeSetCheckinPromotedDoc 在同步来源于学习打卡时，将目标文档 ID 回填为打卡的 promoted_doc_id。
func (s *Service) maybeSetCheckinPromotedDoc(ctx context.Context, userID uuid.UUID, checkinID *uuid.UUID, docID uuid.UUID) {
	// 未关联打卡记录时直接跳过。
	if checkinID == nil {
		return
	}
	// 限定仅更新当前用户本人名下的打卡记录（忽略非关键回填错误）。
	_, _ = s.rt.Pool().Exec(ctx, `
		UPDATE learning_checkins
		SET promoted_doc_id = $3
		WHERE id = $1 AND user_id = $2
	`, *checkinID, userID, docID)
}

// loadLinkedDocSummaries 批量查询给定文档 ID 集合中当前用户可见的未删除文档摘要映射。
func (s *Service) loadLinkedDocSummaries(ctx context.Context, actor space.Actor, ids []uuid.UUID) (map[uuid.UUID]LinkedDocSummary, error) {
	// 初始化返回映射（键为文档 ID）。
	out := map[uuid.UUID]LinkedDocSummary{}
	// 输入为空时直接返回空映射，跳过 SQL 查询。
	if len(ids) == 0 {
		return out, nil
	}
	// 批量查询未软删除的目标文档摘要及可见性判定所需字段。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, space_id, title, doc_type, status, visibility, owner_id
		FROM documents
		WHERE id = ANY($1::uuid[]) AND deleted_at IS NULL
	`, ids)
	if err != nil {
		return nil, err
	}
	// 确保释放查询游标。
	defer rows.Close()

	// spaceAccess 缓存本批次空间可读性判定，减少重复访问控制查询。
	spaceAccess := map[uuid.UUID]bool{}
	// canRead 带缓存检查当前操作者是否有权读取指定空间。
	canRead := func(spaceID uuid.UUID) bool {
		if ok, hit := spaceAccess[spaceID]; hit {
			return ok
		}
		_, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
		ok := err == nil
		spaceAccess[spaceID] = ok
		return ok
	}

	// 逐行扫描并过滤掉无空间权限或他人私有的文档。
	for rows.Next() {
		var (
			// item 为待写入映射的文档摘要。
			item LinkedDocSummary
			// vis 为文档可见性覆盖值。
			vis *string
			// ownerID 为文档所有者用户 ID。
			ownerID uuid.UUID
		)
		if err := rows.Scan(&item.ID, &item.SpaceID, &item.Title, &item.DocType, &item.Status, &vis, &ownerID); err != nil {
			return nil, err
		}
		// 当前用户无权读取所属空间时跳过。
		if !canRead(item.SpaceID) {
			continue
		}
		// 他人私有文档不暴露给当前用户。
		if vis != nil && *vis == space.VisPrivate && ownerID != actor.ID {
			continue
		}
		// 将可见文档摘要写入输出映射。
		out[item.ID] = item
	}
	// 返回摘要映射及游标遍历期间的潜在错误。
	return out, rows.Err()
}

// uuidStringPtr 将可空 UUID 指针转为字符串值或 nil，供 JSON 序列化使用。
func uuidStringPtr(id *uuid.UUID) any {
	// 指针为空时返回 nil，避免生成零值 UUID 字符串。
	if id == nil {
		return nil
	}
	// 非空时返回标准连字符格式 UUID 字符串。
	return id.String()
}

// sameStringSlice 按顺序与长度严格比较两个字符串切片是否完全相等。
func sameStringSlice(a, b []string) bool {
	// 长度不同直接判定不相等。
	if len(a) != len(b) {
		return false
	}
	// 逐项比较对应位置的元素。
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	// 全部元素一致返回 true。
	return true
}

// syncErrorCode 将同步过程中的领域错误映射为稳定的机器可读状态码。
func syncErrorCode(err error) string {
	// scanErr 用于断言是否为敏感凭证扫描拦截错误。
	var scanErr *doc.SecretScanError
	// 按错误类型返回对应错误码字符串。
	switch {
	case errors.As(err, &scanErr):
		return "SECRET_DETECTED"
	case errors.Is(err, ErrSyncConflict):
		return "SYNC_CONFLICT"
	case errors.Is(err, ErrForbidden), errors.Is(err, doc.ErrForbidden):
		return "FORBIDDEN"
	case errors.Is(err, ErrNotFound), errors.Is(err, doc.ErrNotFound):
		return "NOT_FOUND"
	default:
		return "SYNC_FAILED"
	}
}

// syncErrorMessage 将同步过程中的领域错误映射为面向用户的中文提示文案。
func syncErrorMessage(err error) string {
	// scanErr 用于断言是否为敏感凭证扫描拦截错误。
	var scanErr *doc.SecretScanError
	// 按错误类型返回对应提示消息。
	switch {
	case errors.As(err, &scanErr):
		return "目标为公开内容且命中疑似敏感凭证，已暂停自动同步"
	case errors.Is(err, ErrSyncConflict):
		return "目标内容已被独立修改，请手动确认覆盖同步"
	case errors.Is(err, ErrForbidden), errors.Is(err, doc.ErrForbidden):
		return "无权写入目标空间或文档"
	case errors.Is(err, ErrNotFound), errors.Is(err, doc.ErrNotFound):
		return "同步目标已不存在"
	default:
		return "同步失败，请稍后手动重试"
	}
}

// syncErrorMessageENByCode 将同步错误码映射为面向用户的英文提示文案。
func syncErrorMessageENByCode(code string) string {
	switch code {
	case "SECRET_SCAN_BLOCKED":
		return "Target is public and potential secrets were detected; auto-sync paused."
	case "SYNC_CONFLICT":
		return "Target content was modified independently; please confirm overwrite manually."
	case "FORBIDDEN":
		return "No permission to write to the target space or document."
	case "NOT_FOUND":
		return "Sync target no longer exists."
	default:
		return "Sync failed. Please retry manually later."
	}
}

// ListNotes 返回路线图下可见笔记列表（支持 ?node_id= 过滤）。
func (h *Handler) ListNotes(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	// 解析可选查询参数 node_id。
	var nodeID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("node_id")); raw != "" {
		parsed, pErr := uuid.Parse(raw)
		if pErr != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "节点标识无效")
			return
		}
		nodeID = &parsed
	}
	// 调用服务层查询当前用户可见笔记。
	items, err := h.svc.ListNotes(r.Context(), actorFrom(r), id, nodeID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 及笔记视图列表。
	httpx.Data(w, http.StatusOK, items)
}

// CreateNote 新增路线图或节点笔记。
func (h *Handler) CreateNote(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	// 解码请求体 JSON 为 NoteInput。
	var in NoteInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层创建笔记。
	item, err := h.svc.CreateNote(r.Context(), actorFrom(r), id, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 201 Created 及新建笔记视图。
	httpx.Data(w, http.StatusCreated, item)
}

// UpdateNote 更新路线图笔记并触发已启用的自动同步。
func (h *Handler) UpdateNote(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 UUID 与笔记 UUID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	noteID, err2 := uuid.Parse(chi.URLParam(r, "noteId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 解码请求体 JSON 为 NotePatchInput。
	var in NotePatchInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层更新笔记并执行必要的自动同步。
	res, err := h.svc.UpdateNote(r.Context(), actorFrom(r), id, noteID, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if httpx.IsEnglish(r) {
		for i := range res.AutoSyncResults {
			if !res.AutoSyncResults[i].OK {
				res.AutoSyncResults[i].Error = syncErrorMessageENByCode(res.AutoSyncResults[i].Status)
			}
		}
	}
	// 返回 200 OK 及更新结果（含自动同步状态明细）。
	httpx.Data(w, http.StatusOK, res)
}

// DeleteNote 删除路线图笔记（保留已同步的目标文档/闪念）。
func (h *Handler) DeleteNote(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 UUID 与笔记 UUID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	noteID, err2 := uuid.Parse(chi.URLParam(r, "noteId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 调用服务层删除笔记。
	if err := h.svc.DeleteNote(r.Context(), actorFrom(r), id, noteID); err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 成功标记。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// CreateNoteFromCheckin 将打卡记录转为路线图笔记。
func (h *Handler) CreateNoteFromCheckin(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 UUID 与打卡记录 UUID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	checkinID, err2 := uuid.Parse(chi.URLParam(r, "checkinId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 调用服务层基于打卡记录生成笔记。
	item, err := h.svc.CreateNoteFromCheckin(httpx.WithLocale(r.Context(), httpx.ResolveLocale(r)), actorFrom(r), id, checkinID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 201 Created 及新建笔记视图。
	httpx.Data(w, http.StatusCreated, item)
}

// SyncNote 将路线图笔记同步到博客、技术方案、工程手册、排障 FAQ 或闪念收集箱。
func (h *Handler) SyncNote(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 UUID 与笔记 UUID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	noteID, err2 := uuid.Parse(chi.URLParam(r, "noteId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 解码请求体 JSON 为 SyncNoteInput。
	var in SyncNoteInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层执行笔记同步。
	res, err := h.svc.SyncNote(r.Context(), actorFrom(r), id, noteID, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 及同步映射和最新笔记视图。
	httpx.Data(w, http.StatusOK, res)
}

// UpdateNoteSync 更新同步映射的自动同步开关。
func (h *Handler) UpdateNoteSync(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 UUID、笔记 UUID 与同步映射 UUID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	noteID, err2 := uuid.Parse(chi.URLParam(r, "noteId"))
	syncID, err3 := uuid.Parse(chi.URLParam(r, "syncId"))
	if err1 != nil || err2 != nil || err3 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 定义并解码仅包含 auto_sync 字段的请求体结构。
	var in struct {
		// AutoSync 为目标自动同步开关状态。
		AutoSync bool `json:"auto_sync"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层更新自动同步开关。
	note, err := h.svc.UpdateNoteSync(r.Context(), actorFrom(r), id, noteID, syncID, in.AutoSync)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 及最新笔记视图。
	httpx.Data(w, http.StatusOK, note)
}

// DeleteNoteSync 解除同步映射（保留目标文档/闪念本身）。
func (h *Handler) DeleteNoteSync(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 UUID、笔记 UUID 与同步映射 UUID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	noteID, err2 := uuid.Parse(chi.URLParam(r, "noteId"))
	syncID, err3 := uuid.Parse(chi.URLParam(r, "syncId"))
	if err1 != nil || err2 != nil || err3 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 读取查询参数 unlink_node，为 "true" 时同步清理节点 linked_doc_ids 引用。
	unlinkNode := r.URL.Query().Get("unlink_node") == "true"
	// 调用服务层解除同步映射。
	note, err := h.svc.DeleteNoteSync(r.Context(), actorFrom(r), id, noteID, syncID, unlinkNode)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 及最新笔记视图。
	httpx.Data(w, http.StatusOK, note)
}
