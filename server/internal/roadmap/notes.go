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
	ID      uuid.UUID `json:"id"`
	SpaceID uuid.UUID `json:"space_id"`
	Title   string    `json:"title"`
	DocType string    `json:"doc_type"`
	Status  string    `json:"status"`
}

// NoteSyncView 描述路线图笔记与目标文档/闪念的同步映射及实时状态。
type NoteSyncView struct {
	ID              uuid.UUID  `json:"id"`
	NoteID          uuid.UUID  `json:"note_id"`
	TargetKind      string     `json:"target_kind"`
	DocumentID      *uuid.UUID `json:"document_id,omitempty"`
	InboxItemID     *uuid.UUID `json:"inbox_item_id,omitempty"`
	TargetSpaceID   *uuid.UUID `json:"target_space_id,omitempty"`
	TargetSpaceName string     `json:"target_space_name,omitempty"`
	TargetDocType   *string    `json:"target_doc_type,omitempty"`
	TargetParentID  *uuid.UUID `json:"target_parent_id,omitempty"`
	TargetTitle     string     `json:"target_title"`
	TargetStatus    string     `json:"target_status,omitempty"`
	TargetDeleted   bool       `json:"target_deleted"`
	AutoSync        bool       `json:"auto_sync"`
	LastSyncedHash  string     `json:"last_synced_hash"`
	LastSyncedAt    time.Time  `json:"last_synced_at"`
	SyncState       string     `json:"sync_state"`
}

// NoteView 描述一条路线图学习笔记及其同步目标清单。
type NoteView struct {
	ID          uuid.UUID      `json:"id"`
	RoadmapID   uuid.UUID      `json:"roadmap_id"`
	NodeID      *uuid.UUID     `json:"node_id"`
	NodeTitle   *string        `json:"node_title,omitempty"`
	AuthorID    uuid.UUID      `json:"author_id"`
	AuthorName  string         `json:"author_name,omitempty"`
	CanEdit     bool           `json:"can_edit"`
	Title       string         `json:"title"`
	ContentMd   string         `json:"content_md"`
	Tags        []string       `json:"tags"`
	Visibility  string         `json:"visibility"`
	ContentHash string         `json:"content_hash"`
	Syncs       []NoteSyncView `json:"syncs"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// NoteInput 是创建路线图笔记的请求载荷。
type NoteInput struct {
	NodeID     *uuid.UUID `json:"node_id"`
	Title      string     `json:"title"`
	ContentMd  string     `json:"content_md"`
	Tags       []string   `json:"tags"`
	Visibility string     `json:"visibility"`
}

// NotePatchInput 是更新路线图笔记的请求载荷。
type NotePatchInput struct {
	NodeID       *uuid.UUID `json:"node_id"`
	ClearNodeID  bool       `json:"clear_node_id"`
	Title        *string    `json:"title"`
	ContentMd    *string    `json:"content_md"`
	Tags         []string   `json:"tags"`
	Visibility   *string    `json:"visibility"`
	SkipAutoSync bool       `json:"skip_auto_sync"`
}

// AutoSyncResult 记录保存笔记后单个自动同步目标的执行结果。
type AutoSyncResult struct {
	SyncID      uuid.UUID `json:"sync_id"`
	TargetKind  string    `json:"target_kind"`
	TargetTitle string    `json:"target_title"`
	OK          bool      `json:"ok"`
	Status      string    `json:"status"`
	Error       string    `json:"error,omitempty"`
}

// NoteSaveResult 返回更新后的笔记及自动同步结果列表。
type NoteSaveResult struct {
	Note            NoteView         `json:"note"`
	AutoSyncResults []AutoSyncResult `json:"auto_sync_results"`
}

// SyncNoteInput 是创建、关联或重新推送同步目标的请求载荷。
type SyncNoteInput struct {
	SyncID             *uuid.UUID `json:"sync_id"`
	TargetKind         string     `json:"target_kind"` // document | inbox
	ExistingDocumentID *uuid.UUID `json:"existing_document_id"`
	TargetSpaceID      *uuid.UUID `json:"target_space_id"`
	TargetDocType      string     `json:"target_doc_type"` // rfc | tech_doc | faq | blog
	TargetParentID     *uuid.UUID `json:"target_parent_id"`
	TargetTitle        string     `json:"target_title"`
	Publish            bool       `json:"publish"`
	AutoSync           *bool      `json:"auto_sync"`
	LinkOnly           bool       `json:"link_only"`
	ForceOverwrite     bool       `json:"force_overwrite"`
	BypassSecretScan   bool       `json:"bypass_secret_scan"`
	CheckinID          *uuid.UUID `json:"checkin_id"`
}

// SyncNoteResult 返回同步操作结果与最新笔记视图。
type SyncNoteResult struct {
	Sync NoteSyncView `json:"sync"`
	Note NoteView     `json:"note"`
}

type noteRow struct {
	id          uuid.UUID
	roadmapID   uuid.UUID
	nodeID      *uuid.UUID
	nodeTitle   *string
	authorID    uuid.UUID
	authorName  string
	title       string
	contentMd   string
	tags        []string
	visibility  string
	contentHash string
	createdAt   time.Time
	updatedAt   time.Time
}

// SetNoteDeps 注入文档与闪念服务，启用路线图笔记多目标同步。
func (s *Service) SetNoteDeps(docs *doc.Service, inboxSvc *inbox.Service) {
	s.docs = docs
	s.inbox = inboxSvc
}

func isValidNoteVisibility(v string) bool {
	return v == "private" || v == "roadmap"
}

func isValidTargetKind(v string) bool {
	return v == "document" || v == "inbox"
}

func isValidDocType(v string) bool {
	return v == "rfc" || v == "tech_doc" || v == "faq" || v == "blog"
}

func normalizeNoteTags(raw []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range raw {
		t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(item), "#"))
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
		if len(out) >= 20 {
			break
		}
	}
	return out
}

// ComputeNoteHash 计算路线图笔记正文的 SHA-256 摘要。
func ComputeNoteHash(contentMd string) string {
	return crypto.SHA256Hex(contentMd)
}

// BuildInboxPayload 生成同步到闪念收集箱的 Markdown 文本（避免重复一级标题）。
func BuildInboxPayload(title, contentMd string) string {
	t := strings.TrimSpace(title)
	body := strings.TrimSpace(contentMd)
	if t == "" {
		return body
	}
	if body == "" {
		return "# " + t
	}
	if strings.HasPrefix(body, "# ") || strings.HasPrefix(body, "#\t") {
		return body
	}
	return "# " + t + "\n\n" + body
}

// ComputeSyncState 根据源载荷哈希、上次同步哈希和目标内容哈希计算同步状态。
func ComputeSyncState(notePayloadHash, lastSyncedHash, targetContentHash string, targetDeleted bool) string {
	if targetDeleted {
		return "target_deleted"
	}
	if lastSyncedHash != "" && targetContentHash != lastSyncedHash {
		return "conflict"
	}
	if notePayloadHash != lastSyncedHash {
		return "out_of_date"
	}
	return "synced"
}

// BuildCheckinNoteDraft 将一条学习打卡记录组装为路线图笔记标题与 Markdown 正文。
func BuildCheckinNoteDraft(roadmapTitle, nodeTitle, checkinDate string, durationMinutes int, artifactURLs []string, reflectionMd string) (string, string) {
	date := strings.TrimSpace(checkinDate)
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	title := "学习记录 · " + date
	if nt := strings.TrimSpace(nodeTitle); nt != "" {
		title = nt + " · " + date
	}
	lines := []string{
		"# " + title,
		"",
	}
	if rt := strings.TrimSpace(roadmapTitle); rt != "" {
		lines = append(lines, "- 路线图："+rt)
	}
	if nt := strings.TrimSpace(nodeTitle); nt != "" {
		lines = append(lines, "- 节点："+nt)
	}
	lines = append(lines, fmt.Sprintf("- 时长：%d 分钟", durationMinutes))
	for _, u := range artifactURLs {
		trimmed := strings.TrimSpace(u)
		if trimmed != "" {
			lines = append(lines, "- 产出："+trimmed)
		}
	}
	lines = append(lines, "")
	if ref := strings.TrimSpace(reflectionMd); ref != "" {
		lines = append(lines, ref)
	} else {
		lines = append(lines, "（待补充学习笔记与核心收获）")
	}
	return title, strings.Join(lines, "\n")
}

func (s *Service) canWriteSpace(ctx context.Context, actor space.Actor, spaceID uuid.UUID) (bool, error) {
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return false, ErrNotFound
	}
	return space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member), nil
}

func (s *Service) ensureNodeInRoadmap(ctx context.Context, roadmapID, nodeID uuid.UUID) error {
	var exists bool
	if err := s.rt.Pool().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM roadmap_nodes WHERE id = $1 AND roadmap_id = $2)`, nodeID, roadmapID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	return nil
}

// ListNotes 查询路线图下当前用户可见的笔记及同步目标状态（可按节点过滤）。
func (s *Service) ListNotes(ctx context.Context, actor space.Actor, roadmapID uuid.UUID, nodeID *uuid.UUID) ([]NoteView, error) {
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return nil, err
	}
	query := `
		SELECT n.id, n.roadmap_id, n.node_id, nd.title, n.author_id, COALESCE(u.display_name, u.username, ''),
		       n.title, n.content_md, n.tags, n.visibility, n.content_hash, n.created_at, n.updated_at
		FROM roadmap_notes n
		LEFT JOIN roadmap_nodes nd ON nd.id = n.node_id
		LEFT JOIN users u ON u.id = n.author_id
		WHERE n.roadmap_id = $1
		  AND (n.author_id = $2 OR n.visibility = 'roadmap')
	`
	args := []any{roadmapID, actor.ID}
	if nodeID != nil {
		query += ` AND n.node_id = $3`
		args = append(args, *nodeID)
	}
	query += ` ORDER BY n.updated_at DESC, n.created_at DESC LIMIT 300`

	rows, err := s.rt.Pool().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	base := []noteRow{}
	for rows.Next() {
		var nr noteRow
		if err := rows.Scan(
			&nr.id, &nr.roadmapID, &nr.nodeID, &nr.nodeTitle, &nr.authorID, &nr.authorName,
			&nr.title, &nr.contentMd, &nr.tags, &nr.visibility, &nr.contentHash,
			&nr.createdAt, &nr.updatedAt,
		); err != nil {
			return nil, err
		}
		if nr.tags == nil {
			nr.tags = []string{}
		}
		base = append(base, nr)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.hydrateNoteViews(ctx, actor, base)
}

// GetNote 查询单条路线图笔记详情（严格执行作者私有与路线图共享权限）。
func (s *Service) GetNote(ctx context.Context, actor space.Actor, roadmapID, noteID uuid.UUID) (NoteView, error) {
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return NoteView{}, err
	}
	nr, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return NoteView{}, err
	}
	if nr.authorID != actor.ID && nr.visibility != "roadmap" {
		return NoteView{}, ErrNotFound
	}
	views, err := s.hydrateNoteViews(ctx, actor, []noteRow{nr})
	if err != nil {
		return NoteView{}, err
	}
	return views[0], nil
}

func (s *Service) loadNoteRow(ctx context.Context, roadmapID, noteID uuid.UUID) (noteRow, error) {
	var nr noteRow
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
	if errors.Is(err, pgx.ErrNoRows) {
		return noteRow{}, ErrNotFound
	}
	if err != nil {
		return noteRow{}, err
	}
	if nr.tags == nil {
		nr.tags = []string{}
	}
	return nr, nil
}

func (s *Service) hydrateNoteViews(ctx context.Context, actor space.Actor, list []noteRow) ([]NoteView, error) {
	out := make([]NoteView, 0, len(list))
	if len(list) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(list))
	noteMap := map[uuid.UUID]*noteRow{}
	for i := range list {
		ids[i] = list[i].id
		noteMap[list[i].id] = &list[i]
	}

	syncMap := map[uuid.UUID][]NoteSyncView{}
	spaceAccessCache := map[uuid.UUID]bool{}
	canReadSpace := func(spaceID uuid.UUID) bool {
		if ok, hit := spaceAccessCache[spaceID]; hit {
			return ok
		}
		_, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
		ok := err == nil
		spaceAccessCache[spaceID] = ok
		return ok
	}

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
	defer sRows.Close()

	for sRows.Next() {
		var (
			sv            NoteSyncView
			docTitle      *string
			docStatus     *string
			docContent    *string
			docVis        *string
			docOwnerID    *uuid.UUID
			docDeleted    bool
			inboxUserID   *uuid.UUID
			inboxContent  *string
			inboxDeleted  bool
		)
		if err := sRows.Scan(
			&sv.ID, &sv.NoteID, &sv.TargetKind, &sv.DocumentID, &sv.InboxItemID,
			&sv.TargetSpaceID, &sv.TargetSpaceName, &sv.TargetDocType, &sv.TargetParentID,
			&sv.AutoSync, &sv.LastSyncedHash, &sv.LastSyncedAt,
			&docTitle, &docStatus, &docContent, &docVis, &docOwnerID, &docDeleted,
			&inboxUserID, &inboxContent, &inboxDeleted,
		); err != nil {
			return nil, err
		}
		nr := noteMap[sv.NoteID]
		if nr == nil {
			continue
		}
		isAuthor := nr.authorID == actor.ID
		if sv.TargetKind == "inbox" {
			// 闪念属于个人私密收集箱，非本人一律不暴露。
			if !isAuthor || (inboxUserID != nil && *inboxUserID != actor.ID) {
				continue
			}
			sv.TargetTitle = "闪念收集箱"
			sv.TargetDeleted = inboxDeleted
			expected := ComputeNoteHash(BuildInboxPayload(nr.title, nr.contentMd))
			targetHash := ""
			if !inboxDeleted && inboxContent != nil {
				targetHash = ComputeNoteHash(*inboxContent)
			}
			sv.SyncState = ComputeSyncState(expected, sv.LastSyncedHash, targetHash, inboxDeleted)
		} else {
			if !isAuthor {
				if sv.TargetSpaceID == nil || !canReadSpace(*sv.TargetSpaceID) {
					continue
				}
				if docVis != nil && *docVis == space.VisPrivate && (docOwnerID == nil || *docOwnerID != actor.ID) {
					continue
				}
			}
			sv.TargetDeleted = docDeleted
			if docTitle != nil {
				sv.TargetTitle = *docTitle
			} else {
				sv.TargetTitle = "已删除文档"
			}
			if docStatus != nil {
				sv.TargetStatus = *docStatus
			}
			expected := ComputeNoteHash(nr.contentMd)
			targetHash := ""
			if !docDeleted && docContent != nil {
				targetHash = ComputeNoteHash(*docContent)
			}
			sv.SyncState = ComputeSyncState(expected, sv.LastSyncedHash, targetHash, docDeleted)
		}
		syncMap[sv.NoteID] = append(syncMap[sv.NoteID], sv)
	}
	if err := sRows.Err(); err != nil {
		return nil, err
	}

	for _, nr := range list {
		syncs := syncMap[nr.id]
		if syncs == nil {
			syncs = []NoteSyncView{}
		}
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
	return out, nil
}

// CreateNote 在路线图（或指定学习节点）下新增一条学习笔记。
func (s *Service) CreateNote(ctx context.Context, actor space.Actor, roadmapID uuid.UUID, in NoteInput) (NoteView, error) {
	spaceID, err := s.requireReadableRoadmap(ctx, actor, roadmapID)
	if err != nil {
		return NoteView{}, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return NoteView{}, ErrInvalid
	}
	vis := strings.TrimSpace(in.Visibility)
	if vis == "" {
		vis = "private"
	}
	if !isValidNoteVisibility(vis) {
		return NoteView{}, ErrInvalid
	}
	if vis == "roadmap" {
		canWrite, wErr := s.canWriteSpace(ctx, actor, spaceID)
		if wErr != nil {
			return NoteView{}, wErr
		}
		if !canWrite {
			return NoteView{}, ErrForbidden
		}
	}
	if in.NodeID != nil {
		if err := s.ensureNodeInRoadmap(ctx, roadmapID, *in.NodeID); err != nil {
			return NoteView{}, err
		}
	}
	tags := normalizeNoteTags(in.Tags)
	hash := ComputeNoteHash(in.ContentMd)

	var noteID uuid.UUID
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmap_notes (roadmap_id, node_id, author_id, title, content_md, tags, visibility, content_hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id
	`, roadmapID, in.NodeID, actor.ID, title, in.ContentMd, tags, vis, hash).Scan(&noteID)
	if err != nil {
		return NoteView{}, err
	}
	return s.GetNote(ctx, actor, roadmapID, noteID)
}

// UpdateNote 更新本人路线图笔记，并在需要时触发已启用自动同步的目标推送。
func (s *Service) UpdateNote(ctx context.Context, actor space.Actor, roadmapID, noteID uuid.UUID, in NotePatchInput) (NoteSaveResult, error) {
	spaceID, err := s.requireReadableRoadmap(ctx, actor, roadmapID)
	if err != nil {
		return NoteSaveResult{}, err
	}
	cur, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return NoteSaveResult{}, err
	}
	if cur.authorID != actor.ID {
		return NoteSaveResult{}, ErrForbidden
	}

	nextTitle := cur.title
	if in.Title != nil {
		trimmed := strings.TrimSpace(*in.Title)
		if trimmed == "" {
			return NoteSaveResult{}, ErrInvalid
		}
		nextTitle = trimmed
	}
	nextContent := cur.contentMd
	if in.ContentMd != nil {
		nextContent = *in.ContentMd
	}
	nextTags := cur.tags
	if in.Tags != nil {
		nextTags = normalizeNoteTags(in.Tags)
	}
	nextVis := cur.visibility
	if in.Visibility != nil {
		trimmed := strings.TrimSpace(*in.Visibility)
		if !isValidNoteVisibility(trimmed) {
			return NoteSaveResult{}, ErrInvalid
		}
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
	nextNodeID := cur.nodeID
	if in.ClearNodeID {
		nextNodeID = nil
	} else if in.NodeID != nil {
		if err := s.ensureNodeInRoadmap(ctx, roadmapID, *in.NodeID); err != nil {
			return NoteSaveResult{}, err
		}
		nextNodeID = in.NodeID
	}

	nextHash := ComputeNoteHash(nextContent)
	if _, err := s.rt.Pool().Exec(ctx, `
		UPDATE roadmap_notes
		SET node_id = $3, title = $4, content_md = $5, tags = $6, visibility = $7,
		    content_hash = $8, updated_at = now()
		WHERE id = $1 AND roadmap_id = $2
	`, noteID, roadmapID, nextNodeID, nextTitle, nextContent, nextTags, nextVis, nextHash); err != nil {
		return NoteSaveResult{}, err
	}

	autoResults := []AutoSyncResult{}
	contentChanged := nextTitle != cur.title || nextContent != cur.contentMd || !sameStringSlice(nextTags, cur.tags)
	if contentChanged && !in.SkipAutoSync {
		rows, qErr := s.rt.Pool().Query(ctx, `
			SELECT id, target_kind FROM roadmap_note_syncs
			WHERE note_id = $1 AND auto_sync = true
			ORDER BY created_at ASC
		`, noteID)
		if qErr == nil {
			type autoTarget struct {
				id   uuid.UUID
				kind string
			}
			targets := []autoTarget{}
			for rows.Next() {
				var t autoTarget
				if sErr := rows.Scan(&t.id, &t.kind); sErr == nil {
					targets = append(targets, t)
				}
			}
			rows.Close()
			for _, t := range targets {
				sid := t.id
				res, sErr := s.SyncNote(ctx, actor, roadmapID, noteID, SyncNoteInput{
					SyncID:     &sid,
					TargetKind: t.kind,
				})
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

	updated, err := s.GetNote(ctx, actor, roadmapID, noteID)
	if err != nil {
		return NoteSaveResult{}, err
	}
	return NoteSaveResult{Note: updated, AutoSyncResults: autoResults}, nil
}

// DeleteNote 删除本人路线图笔记（保留已同步到博客/方案/手册/闪念的目标内容）。
func (s *Service) DeleteNote(ctx context.Context, actor space.Actor, roadmapID, noteID uuid.UUID) error {
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	cur, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return err
	}
	if cur.authorID != actor.ID {
		return ErrForbidden
	}
	_, err = s.rt.Pool().Exec(ctx, `DELETE FROM roadmap_notes WHERE id = $1 AND roadmap_id = $2`, noteID, roadmapID)
	return err
}

// CreateNoteFromCheckin 将本人一条学习打卡心得一键转为路线图笔记。
func (s *Service) CreateNoteFromCheckin(ctx context.Context, actor space.Actor, roadmapID, checkinID uuid.UUID) (NoteView, error) {
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return NoteView{}, err
	}
	var (
		nodeID       *uuid.UUID
		checkinDate  string
		durationMin  int
		artifactRaw  json.RawMessage
		reflectionMd string
		roadmapTitle string
		nodeTitle    *string
	)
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
	if errors.Is(err, pgx.ErrNoRows) {
		return NoteView{}, ErrNotFound
	}
	if err != nil {
		return NoteView{}, err
	}
	artifacts := []string{}
	_ = json.Unmarshal(artifactRaw, &artifacts)
	nt := ""
	if nodeTitle != nil {
		nt = *nodeTitle
	}
	title, content := BuildCheckinNoteDraft(roadmapTitle, nt, checkinDate, durationMin, artifacts, reflectionMd)
	return s.CreateNote(ctx, actor, roadmapID, NoteInput{
		NodeID:     nodeID,
		Title:      title,
		ContentMd:  content,
		Tags:       []string{"打卡"},
		Visibility: "private",
	})
}

// SyncNote 将路线图笔记创建或同步到博客/技术方案/工程手册/排障 FAQ/闪念收集箱。
func (s *Service) SyncNote(ctx context.Context, actor space.Actor, roadmapID, noteID uuid.UUID, in SyncNoteInput) (SyncNoteResult, error) {
	roadmapSpaceID, err := s.requireReadableRoadmap(ctx, actor, roadmapID)
	if err != nil {
		return SyncNoteResult{}, err
	}
	nr, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return SyncNoteResult{}, err
	}
	if nr.authorID != actor.ID {
		return SyncNoteResult{}, ErrForbidden
	}

	kind := strings.TrimSpace(in.TargetKind)
	if kind == "" {
		kind = "document"
	}
	if !isValidTargetKind(kind) {
		return SyncNoteResult{}, ErrInvalid
	}

	var syncID uuid.UUID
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
	if err != nil {
		return SyncNoteResult{}, err
	}

	note, err := s.GetNote(ctx, actor, roadmapID, noteID)
	if err != nil {
		return SyncNoteResult{}, err
	}
	var matched NoteSyncView
	for _, sv := range note.Syncs {
		if sv.ID == syncID {
			matched = sv
			break
		}
	}
	return SyncNoteResult{Sync: matched, Note: note}, nil
}

func (s *Service) syncNoteToInbox(ctx context.Context, actor space.Actor, nr noteRow, in SyncNoteInput) (uuid.UUID, error) {
	payload := BuildInboxPayload(nr.title, nr.contentMd)
	payloadHash := ComputeNoteHash(payload)

	if in.SyncID != nil {
		var (
			inboxItemID    *uuid.UUID
			lastSyncedHash string
			curAuto        bool
		)
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT inbox_item_id, last_synced_hash, auto_sync
			FROM roadmap_note_syncs
			WHERE id = $1 AND note_id = $2 AND target_kind = 'inbox'
		`, *in.SyncID, nr.id).Scan(&inboxItemID, &lastSyncedHash, &curAuto)
		if errors.Is(err, pgx.ErrNoRows) || inboxItemID == nil {
			return uuid.Nil, ErrNotFound
		}
		if err != nil {
			return uuid.Nil, err
		}
		var existingContent string
		err = s.rt.Pool().QueryRow(ctx, `
			SELECT content_md FROM inbox_items WHERE id = $1 AND user_id = $2
		`, *inboxItemID, actor.ID).Scan(&existingContent)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrNotFound
		}
		if err != nil {
			return uuid.Nil, err
		}
		state := ComputeSyncState(payloadHash, lastSyncedHash, ComputeNoteHash(existingContent), false)
		if state == "conflict" && !in.ForceOverwrite {
			return uuid.Nil, ErrSyncConflict
		}
		if _, err := s.inbox.Update(ctx, actor.ID, *inboxItemID, &payload, nr.tags); err != nil {
			return uuid.Nil, err
		}
		nextAuto := curAuto
		if in.AutoSync != nil {
			nextAuto = *in.AutoSync
		}
		if _, err := s.rt.Pool().Exec(ctx, `
			UPDATE roadmap_note_syncs
			SET last_synced_hash = $2, last_synced_at = now(), auto_sync = $3
			WHERE id = $1
		`, *in.SyncID, payloadHash, nextAuto); err != nil {
			return uuid.Nil, err
		}
		return *in.SyncID, nil
	}

	item, err := s.inbox.Create(ctx, actor.ID, payload, nr.tags, "")
	if err != nil {
		return uuid.Nil, err
	}
	autoSync := false
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}
	var syncID uuid.UUID
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmap_note_syncs (
			note_id, target_kind, inbox_item_id, auto_sync, last_synced_hash, last_synced_at
		)
		VALUES ($1, 'inbox', $2, $3, $4, now())
		RETURNING id
	`, nr.id, item.ID, autoSync, payloadHash).Scan(&syncID)
	return syncID, err
}

func (s *Service) syncNoteToDocument(ctx context.Context, actor space.Actor, roadmapSpaceID uuid.UUID, nr noteRow, in SyncNoteInput) (uuid.UUID, error) {
	noteHash := ComputeNoteHash(nr.contentMd)
	sourceMeta, _ := json.Marshal(map[string]any{
		"origin":     "roadmap_note",
		"roadmap_id": nr.roadmapID.String(),
		"node_id":    uuidStringPtr(nr.nodeID),
		"note_id":    nr.id.String(),
	})

	var (
		syncID         uuid.UUID
		targetDocID    uuid.UUID
		targetSpaceID  uuid.UUID
		targetDocType  string
		targetParentID *uuid.UUID
		autoSync       bool
		lastSyncedHash string
	)

	// Case A: 推送更新既有同步映射。
	if in.SyncID != nil {
		var docIDPtr *uuid.UUID
		var spaceIDPtr *uuid.UUID
		var docTypePtr *string
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT id, document_id, target_space_id, target_doc_type, target_parent_id, auto_sync, last_synced_hash
			FROM roadmap_note_syncs
			WHERE id = $1 AND note_id = $2 AND target_kind = 'document'
		`, *in.SyncID, nr.id).Scan(&syncID, &docIDPtr, &spaceIDPtr, &docTypePtr, &targetParentID, &autoSync, &lastSyncedHash)
		if errors.Is(err, pgx.ErrNoRows) || docIDPtr == nil {
			return uuid.Nil, ErrNotFound
		}
		if err != nil {
			return uuid.Nil, err
		}
		targetDocID = *docIDPtr
		existing, err := s.docs.Get(ctx, actor, targetDocID)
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
		targetSpaceID = existing.SpaceID
		targetDocType = existing.DocType

		state := ComputeSyncState(noteHash, lastSyncedHash, ComputeNoteHash(existing.ContentMd), false)
		if state == "conflict" && !in.ForceOverwrite {
			return uuid.Nil, ErrSyncConflict
		}

		nextTitle := existing.Title
		if t := strings.TrimSpace(in.TargetTitle); t != "" {
			nextTitle = t
		} else if strings.TrimSpace(nr.title) != "" {
			nextTitle = nr.title
		}
		content := nr.contentMd
		if s.assets != nil && targetSpaceID != roadmapSpaceID {
			if rewritten, _, _, cErr := s.assets.CloneMarkdownAssets(ctx, actor, targetSpaceID, content); cErr == nil {
				content = rewritten
			}
		}
		targetHash := ComputeNoteHash(content)
		shouldPublish := in.Publish || existing.Status == "published"
		if err := s.checkPublicSecretScan(ctx, targetSpaceID, existing.Visibility, nextTitle, content, shouldPublish, in.BypassSecretScan); err != nil {
			return uuid.Nil, err
		}
		if _, err := s.docs.Update(ctx, actor, targetDocID, doc.UpdateInput{
			Title:            &nextTitle,
			ContentMd:        &content,
			Tags:             nr.tags,
			BypassSecretScan: in.BypassSecretScan,
		}); err != nil {
			return uuid.Nil, err
		}
		if shouldPublish {
			if _, err := s.docs.PublishWithOptions(ctx, actor, targetDocID, in.BypassSecretScan); err != nil {
				return uuid.Nil, err
			}
		}
		_, _ = s.rt.Pool().Exec(ctx, `
			UPDATE documents SET source_type = 'roadmap', source_meta = $2::jsonb WHERE id = $1
		`, targetDocID, string(sourceMeta))
		if in.AutoSync != nil {
			autoSync = *in.AutoSync
		}
		if _, err := s.rt.Pool().Exec(ctx, `
			UPDATE roadmap_note_syncs
			SET target_space_id = $2, target_doc_type = $3, auto_sync = $4,
			    last_synced_hash = $5, last_synced_at = now()
			WHERE id = $1
		`, syncID, targetSpaceID, targetDocType, autoSync, targetHash); err != nil {
			return uuid.Nil, err
		}
		s.ensureNodeLinkedDoc(ctx, nr.nodeID, targetDocID)
		s.maybeSetCheckinPromotedDoc(ctx, actor.ID, in.CheckinID, targetDocID)
		return syncID, nil
	}

	// Case B: 绑定已有文档（可选仅建立关联或覆盖推送）。
	if in.ExistingDocumentID != nil {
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
		targetDocID = existing.ID
		targetSpaceID = existing.SpaceID
		targetDocType = existing.DocType
		targetParentID = existing.ParentID

		var existingSyncID uuid.UUID
		if err := s.rt.Pool().QueryRow(ctx, `
			SELECT id FROM roadmap_note_syncs WHERE note_id = $1 AND document_id = $2
		`, nr.id, targetDocID).Scan(&existingSyncID); err == nil {
			in.SyncID = &existingSyncID
			return s.syncNoteToDocument(ctx, actor, roadmapSpaceID, nr, in)
		}

		syncedHash := noteHash
		if in.LinkOnly {
			syncedHash = ComputeNoteHash(existing.ContentMd)
		} else {
			existingHash := ComputeNoteHash(existing.ContentMd)
			if strings.TrimSpace(existing.ContentMd) != "" && existingHash != noteHash && !in.ForceOverwrite {
				return uuid.Nil, ErrSyncConflict
			}
			nextTitle := existing.Title
			if t := strings.TrimSpace(in.TargetTitle); t != "" {
				nextTitle = t
			}
			content := nr.contentMd
			if s.assets != nil && targetSpaceID != roadmapSpaceID {
				if rewritten, _, _, cErr := s.assets.CloneMarkdownAssets(ctx, actor, targetSpaceID, content); cErr == nil {
					content = rewritten
				}
			}
			syncedHash = ComputeNoteHash(content)
			shouldPublish := in.Publish || existing.Status == "published"
			if err := s.checkPublicSecretScan(ctx, targetSpaceID, existing.Visibility, nextTitle, content, shouldPublish, in.BypassSecretScan); err != nil {
				return uuid.Nil, err
			}
			if _, err := s.docs.Update(ctx, actor, targetDocID, doc.UpdateInput{
				Title:            &nextTitle,
				ContentMd:        &content,
				Tags:             nr.tags,
				BypassSecretScan: in.BypassSecretScan,
			}); err != nil {
				return uuid.Nil, err
			}
			if shouldPublish {
				if _, err := s.docs.PublishWithOptions(ctx, actor, targetDocID, in.BypassSecretScan); err != nil {
					return uuid.Nil, err
				}
			}
			_, _ = s.rt.Pool().Exec(ctx, `
				UPDATE documents SET source_type = 'roadmap', source_meta = $2::jsonb WHERE id = $1
			`, targetDocID, string(sourceMeta))
		}
		if in.AutoSync != nil {
			autoSync = *in.AutoSync
		}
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
		s.ensureNodeLinkedDoc(ctx, nr.nodeID, targetDocID)
		s.maybeSetCheckinPromotedDoc(ctx, actor.ID, in.CheckinID, targetDocID)
		return syncID, nil
	}

	// Case C: 在目标空间新建博客 / 方案 / 手册 / FAQ 文档并同步。
	targetSpaceID = roadmapSpaceID
	if in.TargetSpaceID != nil && *in.TargetSpaceID != uuid.Nil {
		targetSpaceID = *in.TargetSpaceID
	}
	targetDocType = strings.TrimSpace(in.TargetDocType)
	if targetDocType == "" {
		targetDocType = "tech_doc"
	}
	if !isValidDocType(targetDocType) {
		return uuid.Nil, ErrInvalid
	}
	canWrite, wErr := s.canWriteSpace(ctx, actor, targetSpaceID)
	if wErr != nil {
		return uuid.Nil, wErr
	}
	if !canWrite {
		return uuid.Nil, ErrForbidden
	}
	title := strings.TrimSpace(in.TargetTitle)
	if title == "" {
		title = nr.title
	}
	createContent := nr.contentMd
	if s.assets != nil && targetSpaceID != roadmapSpaceID {
		if rewritten, _, _, cErr := s.assets.CloneMarkdownAssets(ctx, actor, targetSpaceID, createContent); cErr == nil {
			createContent = rewritten
		}
	}
	createdHash := ComputeNoteHash(createContent)
	// 创建前预检公开空间密钥扫描，避免被阻断后留下多余草稿。
	if err := s.checkPublicSecretScan(ctx, targetSpaceID, nil, title, createContent, in.Publish, in.BypassSecretScan); err != nil {
		return uuid.Nil, err
	}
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
	if len(nr.tags) > 0 {
		_, _ = s.docs.Update(ctx, actor, created.ID, doc.UpdateInput{Tags: nr.tags})
	}
	_, _ = s.rt.Pool().Exec(ctx, `
		UPDATE documents SET source_type = 'roadmap', source_meta = $2::jsonb WHERE id = $1
	`, created.ID, string(sourceMeta))
	if in.Publish {
		if _, err := s.docs.PublishWithOptions(ctx, actor, created.ID, in.BypassSecretScan); err != nil {
			return uuid.Nil, err
		}
	}
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}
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
	s.ensureNodeLinkedDoc(ctx, nr.nodeID, created.ID)
	s.maybeSetCheckinPromotedDoc(ctx, actor.ID, in.CheckinID, created.ID)
	return syncID, nil
}

// UpdateNoteSync 切换某条同步映射的自动同步开关。
func (s *Service) UpdateNoteSync(ctx context.Context, actor space.Actor, roadmapID, noteID, syncID uuid.UUID, autoSync bool) (NoteView, error) {
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return NoteView{}, err
	}
	nr, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return NoteView{}, err
	}
	if nr.authorID != actor.ID {
		return NoteView{}, ErrForbidden
	}
	tag, err := s.rt.Pool().Exec(ctx, `
		UPDATE roadmap_note_syncs SET auto_sync = $3 WHERE id = $1 AND note_id = $2
	`, syncID, noteID, autoSync)
	if err != nil {
		return NoteView{}, err
	}
	if tag.RowsAffected() == 0 {
		return NoteView{}, ErrNotFound
	}
	return s.GetNote(ctx, actor, roadmapID, noteID)
}

// DeleteNoteSync 解除同步映射（保留目标文档或闪念本身）。
func (s *Service) DeleteNoteSync(ctx context.Context, actor space.Actor, roadmapID, noteID, syncID uuid.UUID, unlinkNode bool) (NoteView, error) {
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return NoteView{}, err
	}
	nr, err := s.loadNoteRow(ctx, roadmapID, noteID)
	if err != nil {
		return NoteView{}, err
	}
	if nr.authorID != actor.ID {
		return NoteView{}, ErrForbidden
	}
	var docID *uuid.UUID
	err = s.rt.Pool().QueryRow(ctx, `
		DELETE FROM roadmap_note_syncs
		WHERE id = $1 AND note_id = $2
		RETURNING document_id
	`, syncID, noteID).Scan(&docID)
	if errors.Is(err, pgx.ErrNoRows) {
		return NoteView{}, ErrNotFound
	}
	if err != nil {
		return NoteView{}, err
	}
	if unlinkNode && nr.nodeID != nil && docID != nil {
		var stillLinked bool
		_ = s.rt.Pool().QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM roadmap_note_syncs sy
				JOIN roadmap_notes rn ON rn.id = sy.note_id
				WHERE rn.node_id = $1 AND sy.document_id = $2
			)
		`, *nr.nodeID, *docID).Scan(&stillLinked)
		if !stillLinked {
			_, _ = s.rt.Pool().Exec(ctx, `
				UPDATE roadmap_nodes
				SET linked_doc_ids = array_remove(linked_doc_ids, $2)
				WHERE id = $1
			`, *nr.nodeID, *docID)
		}
	}
	return s.GetNote(ctx, actor, roadmapID, noteID)
}

func (s *Service) checkPublicSecretScan(ctx context.Context, spaceID uuid.UUID, docVis *string, title, content string, publishing, bypass bool) error {
	if !publishing && (docVis == nil || *docVis != space.VisPublic) {
		return nil
	}
	var spaceVis string
	var rawSettings []byte
	if err := s.rt.Pool().QueryRow(ctx, `SELECT visibility, settings FROM spaces WHERE id = $1`, spaceID).Scan(&spaceVis, &rawSettings); err != nil {
		return err
	}
	effVis := spaceVis
	if docVis != nil && *docVis != "" {
		effVis = *docVis
	}
	if effVis != space.VisPublic {
		return nil
	}
	if !security.ParseSpacePolicy(rawSettings).SecretScanEnabled {
		return nil
	}
	res := security.Scan(title + "\n" + content)
	if res.HasBlockingFindings() && !bypass {
		return &doc.SecretScanError{Result: res}
	}
	return nil
}

func (s *Service) ensureNodeLinkedDoc(ctx context.Context, nodeID *uuid.UUID, docID uuid.UUID) {
	if nodeID == nil {
		return
	}
	_, _ = s.rt.Pool().Exec(ctx, `
		UPDATE roadmap_nodes
		SET linked_doc_ids = array_append(linked_doc_ids, $2)
		WHERE id = $1 AND NOT ($2 = ANY(linked_doc_ids))
	`, *nodeID, docID)
}

func (s *Service) maybeSetCheckinPromotedDoc(ctx context.Context, userID uuid.UUID, checkinID *uuid.UUID, docID uuid.UUID) {
	if checkinID == nil {
		return
	}
	_, _ = s.rt.Pool().Exec(ctx, `
		UPDATE learning_checkins
		SET promoted_doc_id = $3
		WHERE id = $1 AND user_id = $2
	`, *checkinID, userID, docID)
}

func (s *Service) loadLinkedDocSummaries(ctx context.Context, actor space.Actor, ids []uuid.UUID) (map[uuid.UUID]LinkedDocSummary, error) {
	out := map[uuid.UUID]LinkedDocSummary{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, space_id, title, doc_type, status, visibility, owner_id
		FROM documents
		WHERE id = ANY($1::uuid[]) AND deleted_at IS NULL
	`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	spaceAccess := map[uuid.UUID]bool{}
	canRead := func(spaceID uuid.UUID) bool {
		if ok, hit := spaceAccess[spaceID]; hit {
			return ok
		}
		_, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
		ok := err == nil
		spaceAccess[spaceID] = ok
		return ok
	}

	for rows.Next() {
		var (
			item    LinkedDocSummary
			vis     *string
			ownerID uuid.UUID
		)
		if err := rows.Scan(&item.ID, &item.SpaceID, &item.Title, &item.DocType, &item.Status, &vis, &ownerID); err != nil {
			return nil, err
		}
		if !canRead(item.SpaceID) {
			continue
		}
		if vis != nil && *vis == space.VisPrivate && ownerID != actor.ID {
			continue
		}
		out[item.ID] = item
	}
	return out, rows.Err()
}

func uuidStringPtr(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return id.String()
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func syncErrorCode(err error) string {
	var scanErr *doc.SecretScanError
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

func syncErrorMessage(err error) string {
	var scanErr *doc.SecretScanError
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

// ListNotes 返回路线图下可见笔记列表（支持 ?node_id= 过滤）。
func (h *Handler) ListNotes(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	var nodeID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("node_id")); raw != "" {
		parsed, pErr := uuid.Parse(raw)
		if pErr != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "节点标识无效")
			return
		}
		nodeID = &parsed
	}
	items, err := h.svc.ListNotes(r.Context(), actorFrom(r), id, nodeID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// CreateNote 新增路线图或节点笔记。
func (h *Handler) CreateNote(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	var in NoteInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	item, err := h.svc.CreateNote(r.Context(), actorFrom(r), id, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, item)
}

// UpdateNote 更新路线图笔记并触发已启用的自动同步。
func (h *Handler) UpdateNote(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	noteID, err2 := uuid.Parse(chi.URLParam(r, "noteId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	var in NotePatchInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	res, err := h.svc.UpdateNote(r.Context(), actorFrom(r), id, noteID, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, res)
}

// DeleteNote 删除路线图笔记（保留已同步的目标文档/闪念）。
func (h *Handler) DeleteNote(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	noteID, err2 := uuid.Parse(chi.URLParam(r, "noteId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	if err := h.svc.DeleteNote(r.Context(), actorFrom(r), id, noteID); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// CreateNoteFromCheckin 将打卡记录转为路线图笔记。
func (h *Handler) CreateNoteFromCheckin(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	checkinID, err2 := uuid.Parse(chi.URLParam(r, "checkinId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	item, err := h.svc.CreateNoteFromCheckin(r.Context(), actorFrom(r), id, checkinID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, item)
}

// SyncNote 将路线图笔记同步到博客、技术方案、工程手册、排障 FAQ 或闪念收集箱。
func (h *Handler) SyncNote(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	noteID, err2 := uuid.Parse(chi.URLParam(r, "noteId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	var in SyncNoteInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	res, err := h.svc.SyncNote(r.Context(), actorFrom(r), id, noteID, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, res)
}

// UpdateNoteSync 更新同步映射的自动同步开关。
func (h *Handler) UpdateNoteSync(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	noteID, err2 := uuid.Parse(chi.URLParam(r, "noteId"))
	syncID, err3 := uuid.Parse(chi.URLParam(r, "syncId"))
	if err1 != nil || err2 != nil || err3 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	var in struct {
		AutoSync bool `json:"auto_sync"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	note, err := h.svc.UpdateNoteSync(r.Context(), actorFrom(r), id, noteID, syncID, in.AutoSync)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, note)
}

// DeleteNoteSync 解除同步映射（保留目标文档/闪念本身）。
func (h *Handler) DeleteNoteSync(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	noteID, err2 := uuid.Parse(chi.URLParam(r, "noteId"))
	syncID, err3 := uuid.Parse(chi.URLParam(r, "syncId"))
	if err1 != nil || err2 != nil || err3 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	unlinkNode := r.URL.Query().Get("unlink_node") == "true"
	note, err := h.svc.DeleteNoteSync(r.Context(), actorFrom(r), id, noteID, syncID, unlinkNode)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, note)
}
