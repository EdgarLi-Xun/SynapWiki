package teamsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/snippet"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	ErrNotFound      = errors.New("sync source or link not found")
	ErrForbidden     = errors.New("forbidden")
	ErrInvalid       = errors.New("invalid sync input")
	ErrTargetNotTeam = errors.New("target space must be a team space")
	ErrSyncConflict  = errors.New("target modified independently")
)

const (
	SourceDocument       = "document"
	SourceRoadmap        = "roadmap"
	SourceCheckin        = "checkin"
	SourceQuiz           = "quiz"
	SourceInbox          = "inbox"
	SourceSnippet        = "snippet"
	SourceTemplate       = "template"
	SourceQAConversation = "qa_conversation"
	SourceQAMessage      = "qa_message"

	TargetDocument = "document"
	TargetRoadmap  = "roadmap"
	TargetSnippet  = "snippet"
	TargetTemplate = "template"
)

// ValidateSourceKind 校验支持的源资源类型。
func ValidateSourceKind(v string) bool {
	switch v {
	case SourceDocument, SourceRoadmap, SourceCheckin, SourceQuiz,
		SourceInbox, SourceSnippet, SourceTemplate, SourceQAConversation, SourceQAMessage:
		return true
	}
	return false
}

// ValidateDocType 校验文档类型。
func ValidateDocType(v string) bool {
	return v == "rfc" || v == "tech_doc" || v == "faq" || v == "blog"
}

// ValidateTeamTarget 强制要求同步目标为可写的团队空间，严守「个人 -> 团队」边界。
func ValidateTeamTarget(sp space.Space, canWrite bool) error {
	if sp.SpaceType != space.TypeTeam {
		return ErrTargetNotTeam
	}
	if !canWrite {
		return ErrForbidden
	}
	return nil
}

// ComputeHash 计算同步载荷的 SHA-256 哈希。
func ComputeHash(raw string) string {
	return crypto.SHA256Hex(raw)
}

// ComputeSyncState 计算源与目标之间的同步状态。
func ComputeSyncState(sourceHash, lastSyncedHash, targetHash string, targetDeleted bool) string {
	if targetDeleted {
		return "target_deleted"
	}
	if lastSyncedHash != "" && targetHash != lastSyncedHash {
		return "conflict"
	}
	if sourceHash != lastSyncedHash {
		return "out_of_date"
	}
	return "synced"
}

// SyncLinkView 对外返回的同步映射及实时状态。
type SyncLinkView struct {
	ID              uuid.UUID `json:"id"`
	SourceKind      string    `json:"source_kind"`
	SourceID        uuid.UUID `json:"source_id"`
	TargetKind      string    `json:"target_kind"`
	TargetID        uuid.UUID `json:"target_id"`
	TargetSpaceID   uuid.UUID `json:"target_space_id"`
	TargetSpaceName string    `json:"target_space_name"`
	TargetTitle     string    `json:"target_title"`
	TargetDocType   string    `json:"target_doc_type,omitempty"`
	TargetStatus    string    `json:"target_status,omitempty"`
	TargetDeleted   bool      `json:"target_deleted"`
	AutoSync        bool      `json:"auto_sync"`
	LastSyncedHash  string    `json:"last_synced_hash"`
	LastSyncedAt    time.Time `json:"last_synced_at"`
	SyncState       string    `json:"sync_state"`
}

// SyncInput 描述单条个人资源同步到团队空间的请求。
type SyncInput struct {
	LinkID           *uuid.UUID `json:"link_id"`
	SourceKind       string     `json:"source_kind"`
	SourceID         uuid.UUID  `json:"source_id"`
	TargetSpaceID    *uuid.UUID `json:"target_space_id"`
	ExistingTargetID *uuid.UUID `json:"existing_target_id"`
	TargetTitle      string     `json:"target_title"`
	TargetDocType    string     `json:"target_doc_type"` // rfc | tech_doc | faq | blog
	TargetParentID   *uuid.UUID `json:"target_parent_id"`
	Publish          bool       `json:"publish"`
	AutoSync         *bool      `json:"auto_sync"`
	ForceOverwrite   bool       `json:"force_overwrite"`
	BypassSecretScan bool       `json:"bypass_secret_scan"`
}

// InboxBatchInput 描述多条闪念批量同步到团队文档的请求（保留原闪念不归档移除）。
type InboxBatchInput struct {
	TargetSpaceID    uuid.UUID   `json:"target_space_id"`
	ItemIDs          []uuid.UUID `json:"item_ids"`
	Title            string      `json:"title"`
	DocType          string      `json:"doc_type"`
	TargetParentID   *uuid.UUID  `json:"target_parent_id"`
	Publish          bool        `json:"publish"`
	UseAI            bool        `json:"use_ai"`
	BypassSecretScan bool        `json:"bypass_secret_scan"`
}

// SyncResult 返回同步映射结果与附件提示信息。
type SyncResult struct {
	Link            SyncLinkView `json:"link"`
	CopiedAssets    int          `json:"copied_assets"`
	Warnings        []string     `json:"warnings,omitempty"`
	TargetCreatedID uuid.UUID    `json:"target_id"`
}

// AutoSyncResult 记录自动同步的单个目标结果。
type AutoSyncResult struct {
	LinkID     uuid.UUID `json:"link_id"`
	TargetKind string    `json:"target_kind"`
	OK         bool      `json:"ok"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
}

type linkRow struct {
	id             uuid.UUID
	sourceKind     string
	sourceID       uuid.UUID
	ownerID        uuid.UUID
	targetKind     string
	targetID       uuid.UUID
	targetSpaceID  uuid.UUID
	targetSpace    string
	autoSync       bool
	lastSyncedHash string
	lastSyncedAt   time.Time
}

// Service 提供全品类「个人内容 -> 团队空间」统一同步引擎。
type Service struct {
	rt     *runtime.Runtime
	spaces *space.Service
	docs   *doc.Service
	assets *AssetCopier
	models *modelcfg.Service
	audit  *audit.Service
	llmCli *llm.Client
}

// NewService 创建团队同步服务。
func NewService(rt *runtime.Runtime, spaces *space.Service, docs *doc.Service, assets *AssetCopier, models *modelcfg.Service) *Service {
	return &Service{
		rt:     rt,
		spaces: spaces,
		docs:   docs,
		assets: assets,
		models: models,
		llmCli: llm.NewClient(45 * time.Second),
	}
}

// SetAudit 注入审计日志服务。
func (s *Service) SetAudit(svc *audit.Service) {
	s.audit = svc
}

func (s *Service) requireWritableTeamSpace(ctx context.Context, actor space.Actor, spaceID uuid.UUID) (space.Space, error) {
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return space.Space{}, ErrNotFound
	}
	accessSpace := space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}
	if err := ValidateTeamTarget(accessSpace, space.CanWrite(actor, accessSpace, member)); err != nil {
		return space.Space{}, err
	}
	return accessSpace, nil
}

// ListLinks 查询当前用户某条个人资源已建立的全部团队同步映射及实时状态。
func (s *Service) ListLinks(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID) ([]SyncLinkView, error) {
	if !ValidateSourceKind(sourceKind) || sourceID == uuid.Nil {
		return nil, ErrInvalid
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT l.id, l.source_kind, l.source_id, l.owner_id, l.target_kind, l.target_id,
		       l.target_space_id, COALESCE(sp.name, ''), l.auto_sync, l.last_synced_hash, l.last_synced_at
		FROM team_sync_links l
		LEFT JOIN spaces sp ON sp.id = l.target_space_id
		WHERE l.owner_id = $1 AND l.source_kind = $2 AND l.source_id = $3
		ORDER BY l.created_at DESC
	`, actor.ID, sourceKind, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	base := []linkRow{}
	for rows.Next() {
		var r linkRow
		if err := rows.Scan(
			&r.id, &r.sourceKind, &r.sourceID, &r.ownerID, &r.targetKind, &r.targetID,
			&r.targetSpaceID, &r.targetSpace, &r.autoSync, &r.lastSyncedHash, &r.lastSyncedAt,
		); err != nil {
			return nil, err
		}
		base = append(base, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sourceHash, sourceContent := s.currentSourceHash(ctx, actor, sourceKind, sourceID)
	out := make([]SyncLinkView, 0, len(base))
	for _, r := range base {
		effectiveHash := sourceHash
		if (r.targetKind == TargetDocument || r.targetKind == TargetTemplate) && sourceContent != "" {
			rewritten := s.assets.RewriteWithExistingAssets(ctx, r.targetSpaceID, sourceContent)
			if r.targetKind == TargetTemplate {
				effectiveHash = templateHashWithRewritten(ctx, s, r.sourceID, rewritten)
			} else {
				effectiveHash = ComputeHash(rewritten)
			}
		}
		out = append(out, s.hydrateLink(ctx, actor, r, effectiveHash))
	}
	return out, nil
}

func (s *Service) hydrateLink(ctx context.Context, actor space.Actor, r linkRow, sourceHash string) SyncLinkView {
	v := SyncLinkView{
		ID:             r.id,
		SourceKind:     r.sourceKind,
		SourceID:       r.sourceID,
		TargetKind:     r.targetKind,
		TargetID:       r.targetID,
		TargetSpaceID:  r.targetSpaceID,
		TargetSpaceName: r.targetSpace,
		AutoSync:       r.autoSync,
		LastSyncedHash: r.lastSyncedHash,
		LastSyncedAt:   r.lastSyncedAt,
	}

	var (
		targetHash    string
		targetDeleted bool
	)
	switch r.targetKind {
	case TargetDocument:
		var title, content, docType, status string
		var deletedAt *time.Time
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT title, content_md, doc_type, status, deleted_at
			FROM documents WHERE id = $1
		`, r.targetID).Scan(&title, &content, &docType, &status, &deletedAt)
		if errors.Is(err, pgx.ErrNoRows) || deletedAt != nil {
			targetDeleted = true
			v.TargetTitle = "已删除文档"
		} else if err == nil {
			v.TargetTitle = title
			v.TargetDocType = docType
			v.TargetStatus = status
			targetHash = ComputeHash(content)
		}
	case TargetRoadmap:
		snap, err := s.loadRoadmapSnapshot(ctx, r.targetID)
		if err != nil {
			targetDeleted = true
			v.TargetTitle = "已删除路线图"
		} else {
			v.TargetTitle = snap.title
			targetHash = snap.hash()
		}
	case TargetSnippet:
		var title, cmd, desc, lang, cat string
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT title, command_template, COALESCE(description, ''), language, COALESCE(category, '')
			FROM code_snippets WHERE id = $1
		`, r.targetID).Scan(&title, &cmd, &desc, &lang, &cat)
		if errors.Is(err, pgx.ErrNoRows) {
			targetDeleted = true
			v.TargetTitle = "已删除片段"
		} else if err == nil {
			v.TargetTitle = title
			targetHash = snippetHash(title, desc, lang, cat, cmd)
		}
	case TargetTemplate:
		var name, docType, content string
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT name, doc_type, content_md
			FROM document_templates WHERE id = $1
		`, r.targetID).Scan(&name, &docType, &content)
		if errors.Is(err, pgx.ErrNoRows) {
			targetDeleted = true
			v.TargetTitle = "已删除模板"
		} else if err == nil {
			v.TargetTitle = name
			v.TargetDocType = docType
			targetHash = templateHash(name, docType, content)
		}
	}

	v.TargetDeleted = targetDeleted
	v.SyncState = ComputeSyncState(sourceHash, r.lastSyncedHash, targetHash, targetDeleted)
	// 对于非纯正文哈希目标（文档已做附件 URL 改写时可能不同），保留基础判断即可。
	_ = actor
	return v
}

// Sync 执行个人资源到团队空间的创建或更新同步。
func (s *Service) Sync(ctx context.Context, actor space.Actor, in SyncInput) (SyncResult, error) {
	if !ValidateSourceKind(in.SourceKind) || in.SourceID == uuid.Nil {
		return SyncResult{}, ErrInvalid
	}

	// 若指定了 link_id，则从已有映射读取目标空间与目标 ID。
	var existingLink *linkRow
	if in.LinkID != nil {
		row, err := s.loadOwnedLink(ctx, actor.ID, *in.LinkID)
		if err != nil {
			return SyncResult{}, err
		}
		if row.sourceKind != in.SourceKind || row.sourceID != in.SourceID {
			return SyncResult{}, ErrInvalid
		}
		existingLink = &row
		tid := row.targetID
		sid := row.targetSpaceID
		in.ExistingTargetID = &tid
		in.TargetSpaceID = &sid
	}

	if in.TargetSpaceID == nil || *in.TargetSpaceID == uuid.Nil {
		return SyncResult{}, ErrInvalid
	}
	if _, err := s.requireWritableTeamSpace(ctx, actor, *in.TargetSpaceID); err != nil {
		return SyncResult{}, err
	}

	var res SyncResult
	var err error
	switch in.SourceKind {
	case SourceRoadmap:
		res, err = s.syncRoadmap(ctx, actor, in, existingLink)
	case SourceSnippet:
		res, err = s.syncSnippet(ctx, actor, in, existingLink)
	case SourceTemplate:
		res, err = s.syncTemplate(ctx, actor, in, existingLink)
	default:
		res, err = s.syncToDocument(ctx, actor, in, existingLink)
	}
	if err != nil {
		return SyncResult{}, err
	}

	s.audit.Record(ctx, audit.Entry{
		ActorID:      &actor.ID,
		ActorRole:    actor.GlobalRole,
		Category:     "space",
		Action:       "team_sync.push",
		ResourceType: res.Link.TargetKind,
		ResourceID:   res.Link.TargetID.String(),
		ResourceName: res.Link.TargetTitle,
		Outcome:      audit.OutcomeSuccess,
		Summary:      fmt.Sprintf("同步 %s 到团队空间", in.SourceKind),
		Details: map[string]any{
			"source_kind":     in.SourceKind,
			"source_id":       in.SourceID.String(),
			"target_space_id": res.Link.TargetSpaceID.String(),
			"copied_assets":   res.CopiedAssets,
		},
	})
	return res, nil
}

// SyncInboxBatch 将多条个人闪念合并并同步到团队空间文档，同时保留原闪念（不归档移除）。
func (s *Service) SyncInboxBatch(ctx context.Context, actor space.Actor, in InboxBatchInput) (SyncResult, error) {
	if len(in.ItemIDs) == 0 || in.TargetSpaceID == uuid.Nil {
		return SyncResult{}, ErrInvalid
	}
	if _, err := s.requireWritableTeamSpace(ctx, actor, in.TargetSpaceID); err != nil {
		return SyncResult{}, err
	}
	docType := strings.TrimSpace(in.DocType)
	if docType == "" {
		docType = "faq"
	}
	if !ValidateDocType(docType) {
		return SyncResult{}, ErrInvalid
	}

	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, content_md, tags, ocr_text
		FROM inbox_items
		WHERE user_id = $1 AND id = ANY($2::uuid[])
		ORDER BY created_at ASC
	`, actor.ID, in.ItemIDs)
	if err != nil {
		return SyncResult{}, err
	}
	defer rows.Close()

	selected := []inboxBrief{}
	tagSet := map[string]bool{}
	tags := []string{}
	for rows.Next() {
		var it inboxBrief
		var ocr *string
		if err := rows.Scan(&it.id, &it.contentMd, &it.tags, &ocr); err != nil {
			return SyncResult{}, err
		}
		if ocr != nil {
			it.ocrText = *ocr
		}
		for _, t := range it.tags {
			if !tagSet[t] {
				tagSet[t] = true
				tags = append(tags, t)
			}
		}
		selected = append(selected, it)
	}
	if len(selected) == 0 {
		return SyncResult{}, ErrNotFound
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "闪念同步 " + time.Now().Format("2006-01-02")
	}
	body := BuildInboxBatchMarkdown(title, selected)
	if in.UseAI && s.models != nil {
		if chatModel, ok, mErr := s.models.DefaultChat(ctx); mErr == nil && ok {
			msgs := []llm.Message{
				{Role: "system", Content: "你是技术文档整理助手。请将用户的零散闪念整理成结构化 Markdown 文档（背景/现象/排查步骤/结论与待办），保留命令、错误码、图片链接与引用。"},
				{Role: "user", Content: body},
			}
			if !chatModel.Endpoint.IsLocal {
				msgs, _ = security.RedactMessages(msgs)
			}
			var aiBuf strings.Builder
			if _, sErr := s.llmCli.ChatStream(ctx, chatModel.Endpoint, msgs, 4096, func(delta string) error {
				aiBuf.WriteString(delta)
				return nil
			}); sErr == nil && strings.TrimSpace(aiBuf.String()) != "" {
				body = aiBuf.String()
			}
		}
	}

	if err := s.checkPublicSecretScan(ctx, in.TargetSpaceID, nil, title, body, in.Publish, in.BypassSecretScan); err != nil {
		return SyncResult{}, err
	}
	rewritten, copied, warnings, err := s.assets.CloneMarkdownAssets(ctx, actor, in.TargetSpaceID, body)
	if err != nil {
		return SyncResult{}, err
	}
	if err := s.checkPublicSecretScan(ctx, in.TargetSpaceID, nil, title, rewritten, in.Publish, in.BypassSecretScan); err != nil {
		return SyncResult{}, err
	}

	created, err := s.docs.Create(ctx, actor, in.TargetSpaceID, doc.CreateInput{
		ParentID:  in.TargetParentID,
		IsFolder:  false,
		Title:     title,
		DocType:   docType,
		ContentMd: rewritten,
	})
	if err != nil {
		return SyncResult{}, err
	}
	if len(tags) > 0 {
		_, _ = s.docs.Update(ctx, actor, created.ID, doc.UpdateInput{Tags: tags})
	}
	meta, _ := json.Marshal(map[string]any{
		"origin":     "team_sync",
		"source_kind": SourceInbox,
		"item_count": len(selected),
	})
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = 'manual', source_meta = $2::jsonb WHERE id = $1`, created.ID, string(meta))
	if in.Publish {
		if _, err := s.docs.PublishWithOptions(ctx, actor, created.ID, in.BypassSecretScan); err != nil {
			return SyncResult{}, err
		}
	}

	targetHash := ComputeHash(rewritten)
	var firstLinkID uuid.UUID
	for idx, it := range selected {
		lid, err := s.upsertLink(ctx, actor.ID, SourceInbox, it.id, TargetDocument, created.ID, in.TargetSpaceID, false, targetHash)
		if err != nil {
			return SyncResult{}, err
		}
		if idx == 0 {
			firstLinkID = lid
		}
	}
	linkRow, err := s.loadOwnedLink(ctx, actor.ID, firstLinkID)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Link:            s.hydrateLink(ctx, actor, linkRow, targetHash),
		CopiedAssets:    copied,
		Warnings:        warnings,
		TargetCreatedID: created.ID,
	}, nil
}

// UpdateAutoSync 切换某条同步映射的自动同步开关。
func (s *Service) UpdateAutoSync(ctx context.Context, actor space.Actor, linkID uuid.UUID, autoSync bool) (SyncLinkView, error) {
	tag, err := s.rt.Pool().Exec(ctx, `
		UPDATE team_sync_links SET auto_sync = $3
		WHERE id = $1 AND owner_id = $2
	`, linkID, actor.ID, autoSync)
	if err != nil {
		return SyncLinkView{}, err
	}
	if tag.RowsAffected() == 0 {
		return SyncLinkView{}, ErrNotFound
	}
	row, err := s.loadOwnedLink(ctx, actor.ID, linkID)
	if err != nil {
		return SyncLinkView{}, err
	}
	srcHash, _ := s.currentSourceHash(ctx, actor, row.sourceKind, row.sourceID)
	return s.hydrateLink(ctx, actor, row, srcHash), nil
}

// DeleteLink 解除同步映射（保留目标团队空间副本与附件）。
func (s *Service) DeleteLink(ctx context.Context, actor space.Actor, linkID uuid.UUID) error {
	tag, err := s.rt.Pool().Exec(ctx, `
		DELETE FROM team_sync_links WHERE id = $1 AND owner_id = $2
	`, linkID, actor.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TriggerAutoSync 对某条源资源下所有开启 auto_sync 的团队目标执行尽力推送。
func (s *Service) TriggerAutoSync(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID) []AutoSyncResult {
	if s == nil || s.rt == nil || s.rt.Pool() == nil || !ValidateSourceKind(sourceKind) || sourceID == uuid.Nil {
		return nil
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, target_kind FROM team_sync_links
		WHERE owner_id = $1 AND source_kind = $2 AND source_id = $3 AND auto_sync = true
		ORDER BY created_at ASC
	`, actor.ID, sourceKind, sourceID)
	if err != nil {
		return nil
	}
	type item struct {
		id   uuid.UUID
		kind string
	}
	targets := []item{}
	for rows.Next() {
		var it item
		if sErr := rows.Scan(&it.id, &it.kind); sErr == nil {
			targets = append(targets, it)
		}
	}
	rows.Close()
	if len(targets) == 0 {
		return nil
	}
	results := make([]AutoSyncResult, 0, len(targets))
	for _, t := range targets {
		lid := t.id
		_, sErr := s.Sync(ctx, actor, SyncInput{
			LinkID:     &lid,
			SourceKind: sourceKind,
			SourceID:   sourceID,
		})
		if sErr != nil {
			slog.Warn("team auto sync skipped", "source_kind", sourceKind, "source_id", sourceID, "link_id", t.id, "err", sErr)
			results = append(results, AutoSyncResult{
				LinkID:     t.id,
				TargetKind: t.kind,
				OK:         false,
				Status:     errorCode(sErr),
				Error:      sErr.Error(),
			})
		} else {
			results = append(results, AutoSyncResult{
				LinkID:     t.id,
				TargetKind: t.kind,
				OK:         true,
				Status:     "synced",
			})
		}
	}
	return results
}

type docPayload struct {
	title       string
	contentMd   string
	docType     string
	tags        []string
	frontmatter json.RawMessage
	sourceType  string
	checkinID   *uuid.UUID
}

func (s *Service) loadDocSourcePayload(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID) (docPayload, error) {
	switch sourceKind {
	case SourceDocument:
		d, err := s.docs.Get(ctx, actor, sourceID)
		if err != nil {
			return docPayload{}, mapDomainErr(err)
		}
		if d.IsFolder {
			return docPayload{}, ErrInvalid
		}
		var spOwner uuid.UUID
		var spType string
		if err := s.rt.Pool().QueryRow(ctx, `SELECT space_type, owner_id FROM spaces WHERE id = $1`, d.SpaceID).Scan(&spType, &spOwner); err != nil {
			return docPayload{}, ErrNotFound
		}
		if d.OwnerID != actor.ID && !(spType == space.TypePersonal && spOwner == actor.ID) {
			return docPayload{}, ErrForbidden
		}
		return docPayload{
			title:       d.Title,
			contentMd:   d.ContentMd,
			docType:     d.DocType,
			tags:        d.Tags,
			frontmatter: d.Frontmatter,
			sourceType:  "manual",
		}, nil

	case SourceCheckin:
		var (
			nodeTitle    *string
			roadmapTitle string
			dateStr      string
			durationMin  int
			artifactRaw  json.RawMessage
			reflectionMd string
		)
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT c.checkin_date::text, c.duration_minutes, c.artifact_urls, c.reflection_md,
			       COALESCE(r.title, ''), nd.title
			FROM learning_checkins c
			LEFT JOIN roadmaps r ON r.id = c.roadmap_id
			LEFT JOIN roadmap_nodes nd ON nd.id = c.node_id
			WHERE c.id = $1 AND c.user_id = $2
		`, sourceID, actor.ID).Scan(&dateStr, &durationMin, &artifactRaw, &reflectionMd, &roadmapTitle, &nodeTitle)
		if errors.Is(err, pgx.ErrNoRows) {
			return docPayload{}, ErrNotFound
		}
		if err != nil {
			return docPayload{}, err
		}
		artifacts := []string{}
		_ = json.Unmarshal(artifactRaw, &artifacts)
		nt := ""
		if nodeTitle != nil {
			nt = *nodeTitle
		}
		title, md := BuildCheckinMarkdown(roadmapTitle, nt, dateStr, durationMin, artifacts, reflectionMd)
		cid := sourceID
		return docPayload{
			title:      title,
			contentMd:  md,
			docType:    "tech_doc",
			tags:       []string{"打卡"},
			sourceType: "checkin",
			checkinID:  &cid,
		}, nil

	case SourceQuiz:
		var (
			contentMd    string
			modelName    string
			createdAt    time.Time
			roadmapTitle string
			nodeTitle    string
		)
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT q.content_md, q.model_name, q.created_at, r.title, n.title
			FROM roadmap_node_quizzes q
			JOIN roadmaps r ON r.id = q.roadmap_id
			JOIN roadmap_nodes n ON n.id = q.node_id
			WHERE q.id = $1 AND q.user_id = $2
		`, sourceID, actor.ID).Scan(&contentMd, &modelName, &createdAt, &roadmapTitle, &nodeTitle)
		if errors.Is(err, pgx.ErrNoRows) {
			return docPayload{}, ErrNotFound
		}
		if err != nil {
			return docPayload{}, err
		}
		title, md := BuildQuizMarkdown(roadmapTitle, nodeTitle, modelName, createdAt.Format("2006-01-02 15:04"), contentMd)
		return docPayload{
			title:      title,
			contentMd:  md,
			docType:    "faq",
			tags:       []string{"自测"},
			sourceType: "roadmap",
		}, nil

	case SourceInbox:
		var (
			contentMd string
			tags      []string
			ocrText   *string
		)
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT content_md, tags, ocr_text FROM inbox_items WHERE id = $1 AND user_id = $2
		`, sourceID, actor.ID).Scan(&contentMd, &tags, &ocrText)
		if errors.Is(err, pgx.ErrNoRows) {
			return docPayload{}, ErrNotFound
		}
		if err != nil {
			return docPayload{}, err
		}
		ocr := ""
		if ocrText != nil {
			ocr = *ocrText
		}
		firstLine := strings.TrimSpace(strings.TrimLeft(strings.Split(strings.TrimSpace(contentMd), "\n")[0], "# "))
		if len([]rune(firstLine)) > 48 {
			firstLine = string([]rune(firstLine)[:48])
		}
		if firstLine == "" {
			firstLine = "闪念同步 " + time.Now().Format("2006-01-02")
		}
		body := BuildInboxBatchMarkdown(firstLine, []inboxBrief{{id: sourceID, contentMd: contentMd, tags: tags, ocrText: ocr}})
		return docPayload{
			title:      firstLine,
			contentMd:  body,
			docType:    "faq",
			tags:       tags,
			sourceType: "manual",
		}, nil

	case SourceQAConversation:
		var convTitle string
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT COALESCE(title, 'AI 问答记录') FROM qa_conversations WHERE id = $1 AND user_id = $2
		`, sourceID, actor.ID).Scan(&convTitle)
		if errors.Is(err, pgx.ErrNoRows) {
			return docPayload{}, ErrNotFound
		}
		if err != nil {
			return docPayload{}, err
		}
		rows, err := s.rt.Pool().Query(ctx, `
			SELECT role, content_md, citations FROM qa_messages
			WHERE conversation_id = $1 ORDER BY created_at ASC
		`, sourceID)
		if err != nil {
			return docPayload{}, err
		}
		defer rows.Close()
		msgs := []qaBrief{}
		for rows.Next() {
			var m qaBrief
			var rawCit []byte
			if err := rows.Scan(&m.role, &m.contentMd, &rawCit); err != nil {
				return docPayload{}, err
			}
			if len(rawCit) > 0 {
				_ = json.Unmarshal(rawCit, &m.citations)
			}
			msgs = append(msgs, m)
		}
		return docPayload{
			title:      convTitle,
			contentMd:  BuildQAConversationMarkdown(convTitle, msgs),
			docType:    "faq",
			tags:       []string{"AI问答"},
			sourceType: "manual",
		}, nil

	case SourceQAMessage:
		var (
			convID    uuid.UUID
			role      string
			contentMd string
			rawCit    []byte
			createdAt time.Time
		)
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT m.conversation_id, m.role, m.content_md, m.citations, m.created_at
			FROM qa_messages m
			JOIN qa_conversations c ON c.id = m.conversation_id
			WHERE m.id = $1 AND c.user_id = $2
		`, sourceID, actor.ID).Scan(&convID, &role, &contentMd, &rawCit, &createdAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return docPayload{}, ErrNotFound
		}
		if err != nil {
			return docPayload{}, err
		}
		var question string
		if role == "assistant" {
			_ = s.rt.Pool().QueryRow(ctx, `
				SELECT content_md FROM qa_messages
				WHERE conversation_id = $1 AND role = 'user' AND created_at <= $2
				ORDER BY created_at DESC LIMIT 1
			`, convID, createdAt).Scan(&question)
		}
		cits := []qaCitation{}
		if len(rawCit) > 0 {
			_ = json.Unmarshal(rawCit, &cits)
		}
		title, md := BuildQAMessageMarkdown(question, contentMd, cits)
		return docPayload{
			title:      title,
			contentMd:  md,
			docType:    "faq",
			tags:       []string{"AI问答"},
			sourceType: "manual",
		}, nil
	}
	return docPayload{}, ErrInvalid
}

func (s *Service) syncToDocument(ctx context.Context, actor space.Actor, in SyncInput, existingLink *linkRow) (SyncResult, error) {
	payload, err := s.loadDocSourcePayload(ctx, actor, in.SourceKind, in.SourceID)
	if err != nil {
		return SyncResult{}, err
	}
	targetSpaceID := *in.TargetSpaceID
	title := strings.TrimSpace(in.TargetTitle)
	if title == "" {
		title = payload.title
	}
	docType := strings.TrimSpace(in.TargetDocType)
	if docType == "" {
		docType = payload.docType
	}
	if !ValidateDocType(docType) {
		return SyncResult{}, ErrInvalid
	}

	sourceHash := ComputeHash(payload.contentMd)
	rewritten, copied, warnings, err := s.assets.CloneMarkdownAssets(ctx, actor, targetSpaceID, payload.contentMd)
	if err != nil {
		return SyncResult{}, err
	}
	targetHash := ComputeHash(rewritten)
	meta, _ := json.Marshal(map[string]any{
		"origin":      "team_sync",
		"source_kind": in.SourceKind,
		"source_id":   in.SourceID.String(),
	})

	autoSync := false
	if existingLink != nil {
		autoSync = existingLink.autoSync
	}
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}

	var targetDocID uuid.UUID
	if in.ExistingTargetID != nil && *in.ExistingTargetID != uuid.Nil {
		existing, err := s.docs.Get(ctx, actor, *in.ExistingTargetID)
		if err != nil {
			return SyncResult{}, mapDomainErr(err)
		}
		if existing.SpaceID != targetSpaceID {
			if _, err := s.requireWritableTeamSpace(ctx, actor, existing.SpaceID); err != nil {
				return SyncResult{}, err
			}
			targetSpaceID = existing.SpaceID
		}
		if existingLink != nil && existingLink.lastSyncedHash != "" {
			state := ComputeSyncState(sourceHash, existingLink.lastSyncedHash, ComputeHash(existing.ContentMd), false)
			if state == "conflict" && !in.ForceOverwrite {
				return SyncResult{}, ErrSyncConflict
			}
		}
		shouldPublish := in.Publish || existing.Status == "published"
		if err := s.checkPublicSecretScan(ctx, targetSpaceID, existing.Visibility, title, rewritten, shouldPublish, in.BypassSecretScan); err != nil {
			return SyncResult{}, err
		}
		if _, err := s.docs.Update(ctx, actor, existing.ID, doc.UpdateInput{
			Title:            &title,
			ContentMd:        &rewritten,
			Frontmatter:      payload.frontmatter,
			Tags:             payload.tags,
			BypassSecretScan: in.BypassSecretScan,
		}); err != nil {
			return SyncResult{}, mapDomainErr(err)
		}
		if shouldPublish {
			if _, err := s.docs.PublishWithOptions(ctx, actor, existing.ID, in.BypassSecretScan); err != nil {
				return SyncResult{}, mapDomainErr(err)
			}
		}
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = $2, source_meta = $3::jsonb WHERE id = $1`, existing.ID, payload.sourceType, string(meta))
		targetDocID = existing.ID
	} else {
		if err := s.checkPublicSecretScan(ctx, targetSpaceID, nil, title, rewritten, in.Publish, in.BypassSecretScan); err != nil {
			return SyncResult{}, err
		}
		created, err := s.docs.Create(ctx, actor, targetSpaceID, doc.CreateInput{
			ParentID:    in.TargetParentID,
			IsFolder:    false,
			Title:       title,
			DocType:     docType,
			ContentMd:   rewritten,
			Frontmatter: payload.frontmatter,
		})
		if err != nil {
			return SyncResult{}, mapDomainErr(err)
		}
		if len(payload.tags) > 0 {
			_, _ = s.docs.Update(ctx, actor, created.ID, doc.UpdateInput{Tags: payload.tags})
		}
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = $2, source_meta = $3::jsonb WHERE id = $1`, created.ID, payload.sourceType, string(meta))
		if in.Publish {
			if _, err := s.docs.PublishWithOptions(ctx, actor, created.ID, in.BypassSecretScan); err != nil {
				return SyncResult{}, mapDomainErr(err)
			}
		}
		targetDocID = created.ID
	}

	if payload.checkinID != nil {
		_, _ = s.rt.Pool().Exec(ctx, `
			UPDATE learning_checkins SET promoted_doc_id = $3
			WHERE id = $1 AND user_id = $2
		`, *payload.checkinID, actor.ID, targetDocID)
	}

	// 记录 targetHash（已改写 URL 后的正文哈希），确保目标未再编辑时不会误判冲突。
	linkID, err := s.upsertLink(ctx, actor.ID, in.SourceKind, in.SourceID, TargetDocument, targetDocID, targetSpaceID, autoSync, targetHash)
	if err != nil {
		return SyncResult{}, err
	}
	lr, err := s.loadOwnedLink(ctx, actor.ID, linkID)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Link:            s.hydrateLink(ctx, actor, lr, targetHash),
		CopiedAssets:    copied,
		Warnings:        warnings,
		TargetCreatedID: targetDocID,
	}, nil
}

type roadmapNodeSnapshot struct {
	title             string
	goalMd            *string
	difficulty        string
	estimatedHours    *float64
	sortOrder         int
	externalResources json.RawMessage
}

type roadmapStageSnapshot struct {
	title          string
	description    *string
	sortOrder      int
	estimatedHours *float64
	nodes          []roadmapNodeSnapshot
}

type roadmapSnapshot struct {
	spaceID     uuid.UUID
	ownerID     uuid.UUID
	title       string
	description *string
	stages      []roadmapStageSnapshot
	unstaged    []roadmapNodeSnapshot
}

func (rs roadmapSnapshot) hash() string {
	b, _ := json.Marshal(struct {
		Title    string
		Desc     *string
		Stages   []roadmapStageSnapshot
		Unstaged []roadmapNodeSnapshot
	}{Title: rs.title, Desc: rs.description, Stages: rs.stages, Unstaged: rs.unstaged})
	return ComputeHash(string(b))
}

func (s *Service) loadRoadmapSnapshot(ctx context.Context, roadmapID uuid.UUID) (roadmapSnapshot, error) {
	var rs roadmapSnapshot
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, owner_id, title, description FROM roadmaps WHERE id = $1
	`, roadmapID).Scan(&rs.spaceID, &rs.ownerID, &rs.title, &rs.description)
	if errors.Is(err, pgx.ErrNoRows) {
		return roadmapSnapshot{}, ErrNotFound
	}
	if err != nil {
		return roadmapSnapshot{}, err
	}
	sRows, err := s.rt.Pool().Query(ctx, `
		SELECT id, title, description, sort_order, estimated_hours::float8
		FROM roadmap_stages WHERE roadmap_id = $1 ORDER BY sort_order, title
	`, roadmapID)
	if err != nil {
		return roadmapSnapshot{}, err
	}
	stageIdx := map[uuid.UUID]int{}
	rs.stages = []roadmapStageSnapshot{}
	for sRows.Next() {
		var id uuid.UUID
		var st roadmapStageSnapshot
		if err := sRows.Scan(&id, &st.title, &st.description, &st.sortOrder, &st.estimatedHours); err != nil {
			sRows.Close()
			return roadmapSnapshot{}, err
		}
		st.nodes = []roadmapNodeSnapshot{}
		stageIdx[id] = len(rs.stages)
		rs.stages = append(rs.stages, st)
	}
	sRows.Close()

	nRows, err := s.rt.Pool().Query(ctx, `
		SELECT stage_id, title, goal_md, difficulty, estimated_hours::float8, sort_order, external_resources
		FROM roadmap_nodes WHERE roadmap_id = $1 ORDER BY sort_order, title
	`, roadmapID)
	if err != nil {
		return roadmapSnapshot{}, err
	}
	defer nRows.Close()
	rs.unstaged = []roadmapNodeSnapshot{}
	for nRows.Next() {
		var stageID *uuid.UUID
		var n roadmapNodeSnapshot
		if err := nRows.Scan(&stageID, &n.title, &n.goalMd, &n.difficulty, &n.estimatedHours, &n.sortOrder, &n.externalResources); err != nil {
			return roadmapSnapshot{}, err
		}
		if len(n.externalResources) == 0 {
			n.externalResources = json.RawMessage(`[]`)
		}
		if stageID != nil {
			if idx, ok := stageIdx[*stageID]; ok {
				rs.stages[idx].nodes = append(rs.stages[idx].nodes, n)
				continue
			}
		}
		rs.unstaged = append(rs.unstaged, n)
	}
	return rs, nRows.Err()
}

func (s *Service) syncRoadmap(ctx context.Context, actor space.Actor, in SyncInput, existingLink *linkRow) (SyncResult, error) {
	src, err := s.loadRoadmapSnapshot(ctx, in.SourceID)
	if err != nil {
		return SyncResult{}, err
	}
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, src.spaceID); err != nil {
		return SyncResult{}, ErrNotFound
	}
	if src.ownerID != actor.ID {
		return SyncResult{}, ErrForbidden
	}

	targetSpaceID := *in.TargetSpaceID
	title := strings.TrimSpace(in.TargetTitle)
	if title == "" {
		title = src.title
	}
	srcCopy := src
	srcCopy.title = title
	srcHash := srcCopy.hash()

	autoSync := false
	if existingLink != nil {
		autoSync = existingLink.autoSync
	}
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}

	var targetRMID uuid.UUID
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	defer tx.Rollback(ctx)

	if in.ExistingTargetID != nil && *in.ExistingTargetID != uuid.Nil {
		targetRMID = *in.ExistingTargetID
		existing, err := s.loadRoadmapSnapshot(ctx, targetRMID)
		if err != nil {
			return SyncResult{}, err
		}
		if existing.spaceID != targetSpaceID {
			if _, err := s.requireWritableTeamSpace(ctx, actor, existing.spaceID); err != nil {
				return SyncResult{}, err
			}
			targetSpaceID = existing.spaceID
		}
		if existingLink != nil && existingLink.lastSyncedHash != "" {
			if ComputeSyncState(srcHash, existingLink.lastSyncedHash, existing.hash(), false) == "conflict" && !in.ForceOverwrite {
				return SyncResult{}, ErrSyncConflict
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE roadmaps SET title = $2, description = $3, is_team_shared = true, updated_at = now()
			WHERE id = $1
		`, targetRMID, title, src.description); err != nil {
			return SyncResult{}, err
		}
	} else {
		if err := tx.QueryRow(ctx, `
			INSERT INTO roadmaps (space_id, owner_id, title, description, forked_from_id, is_team_shared)
			VALUES ($1, $2, $3, $4, $5, true) RETURNING id
		`, targetSpaceID, actor.ID, title, src.description, in.SourceID).Scan(&targetRMID); err != nil {
			return SyncResult{}, err
		}
	}

	// 按标题幂等合并阶段与节点，避免破坏团队成员在已有节点上的学习进度。
	stageMap := map[string]uuid.UUID{}
	stRows, err := tx.Query(ctx, `SELECT id, title FROM roadmap_stages WHERE roadmap_id = $1`, targetRMID)
	if err != nil {
		return SyncResult{}, err
	}
	for stRows.Next() {
		var id uuid.UUID
		var t string
		if err := stRows.Scan(&id, &t); err == nil {
			stageMap[t] = id
		}
	}
	stRows.Close()

	nodeKey := func(stageID *uuid.UUID, title string) string {
		if stageID == nil {
			return "|" + title
		}
		return stageID.String() + "|" + title
	}
	nodeMap := map[string]uuid.UUID{}
	ndRows, err := tx.Query(ctx, `SELECT id, stage_id, title FROM roadmap_nodes WHERE roadmap_id = $1`, targetRMID)
	if err != nil {
		return SyncResult{}, err
	}
	for ndRows.Next() {
		var id uuid.UUID
		var sid *uuid.UUID
		var t string
		if err := ndRows.Scan(&id, &sid, &t); err == nil {
			nodeMap[nodeKey(sid, t)] = id
		}
	}
	ndRows.Close()

	upsertNode := func(stageID *uuid.UUID, n roadmapNodeSnapshot) error {
		key := nodeKey(stageID, n.title)
		if existingID, ok := nodeMap[key]; ok {
			_, err := tx.Exec(ctx, `
				UPDATE roadmap_nodes
				SET goal_md = $2, difficulty = $3, estimated_hours = $4, sort_order = $5, external_resources = $6
				WHERE id = $1
			`, existingID, n.goalMd, n.difficulty, n.estimatedHours, n.sortOrder, n.externalResources)
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO roadmap_nodes (roadmap_id, stage_id, title, goal_md, difficulty, estimated_hours, sort_order, external_resources)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		`, targetRMID, stageID, n.title, n.goalMd, n.difficulty, n.estimatedHours, n.sortOrder, n.externalResources)
		return err
	}

	for _, st := range src.stages {
		var stageID uuid.UUID
		if existingID, ok := stageMap[st.title]; ok {
			stageID = existingID
			if _, err := tx.Exec(ctx, `
				UPDATE roadmap_stages SET description = $2, sort_order = $3, estimated_hours = $4
				WHERE id = $1
			`, stageID, st.description, st.sortOrder, st.estimatedHours); err != nil {
				return SyncResult{}, err
			}
		} else {
			if err := tx.QueryRow(ctx, `
				INSERT INTO roadmap_stages (roadmap_id, title, description, sort_order, estimated_hours)
				VALUES ($1, $2, $3, $4, $5) RETURNING id
			`, targetRMID, st.title, st.description, st.sortOrder, st.estimatedHours).Scan(&stageID); err != nil {
				return SyncResult{}, err
			}
			stageMap[st.title] = stageID
		}
		for _, n := range st.nodes {
			if err := upsertNode(&stageID, n); err != nil {
				return SyncResult{}, err
			}
		}
	}
	for _, n := range src.unstaged {
		if err := upsertNode(nil, n); err != nil {
			return SyncResult{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return SyncResult{}, err
	}

	after, err := s.loadRoadmapSnapshot(ctx, targetRMID)
	afterHash := srcHash
	if err == nil {
		afterHash = after.hash()
	}
	linkID, err := s.upsertLink(ctx, actor.ID, SourceRoadmap, in.SourceID, TargetRoadmap, targetRMID, targetSpaceID, autoSync, afterHash)
	if err != nil {
		return SyncResult{}, err
	}
	lr, err := s.loadOwnedLink(ctx, actor.ID, linkID)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Link:            s.hydrateLink(ctx, actor, lr, afterHash),
		TargetCreatedID: targetRMID,
	}, nil
}

func snippetHash(title, desc, lang, cat, cmd string) string {
	return ComputeHash(strings.Join([]string{title, desc, lang, cat, cmd}, "\x00"))
}

func (s *Service) syncSnippet(ctx context.Context, actor space.Actor, in SyncInput, existingLink *linkRow) (SyncResult, error) {
	var (
		srcSpaceID uuid.UUID
		ownerID    uuid.UUID
		title      string
		desc       *string
		lang       string
		cat        *string
		cmd        string
		tags       []string
	)
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, owner_id, title, description, language, category, command_template, tags
		FROM code_snippets WHERE id = $1
	`, in.SourceID).Scan(&srcSpaceID, &ownerID, &title, &desc, &lang, &cat, &cmd, &tags)
	if errors.Is(err, pgx.ErrNoRows) {
		return SyncResult{}, ErrNotFound
	}
	if err != nil {
		return SyncResult{}, err
	}
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, srcSpaceID); err != nil {
		return SyncResult{}, ErrNotFound
	}
	if ownerID != actor.ID {
		return SyncResult{}, ErrForbidden
	}
	targetTitle := strings.TrimSpace(in.TargetTitle)
	if targetTitle == "" {
		targetTitle = title
	}
	descStr := ""
	if desc != nil {
		descStr = *desc
	}
	catStr := ""
	if cat != nil {
		catStr = *cat
	}
	srcHash := snippetHash(targetTitle, descStr, lang, catStr, cmd)
	varsJSON, _ := json.Marshal(snippet.ExtractVariables(cmd))
	if tags == nil {
		tags = []string{}
	}

	targetSpaceID := *in.TargetSpaceID
	autoSync := false
	if existingLink != nil {
		autoSync = existingLink.autoSync
	}
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}

	var targetID uuid.UUID
	if in.ExistingTargetID != nil && *in.ExistingTargetID != uuid.Nil {
		targetID = *in.ExistingTargetID
		var tSpaceID uuid.UUID
		var tTitle, tCmd, tDesc, tLang, tCat string
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT space_id, title, command_template, COALESCE(description, ''), language, COALESCE(category, '')
			FROM code_snippets WHERE id = $1
		`, targetID).Scan(&tSpaceID, &tTitle, &tCmd, &tDesc, &tLang, &tCat)
		if errors.Is(err, pgx.ErrNoRows) {
			return SyncResult{}, ErrNotFound
		}
		if err != nil {
			return SyncResult{}, err
		}
		if tSpaceID != targetSpaceID {
			if _, err := s.requireWritableTeamSpace(ctx, actor, tSpaceID); err != nil {
				return SyncResult{}, err
			}
			targetSpaceID = tSpaceID
		}
		if existingLink != nil && existingLink.lastSyncedHash != "" {
			if ComputeSyncState(srcHash, existingLink.lastSyncedHash, snippetHash(tTitle, tDesc, tLang, tCat, tCmd), false) == "conflict" && !in.ForceOverwrite {
				return SyncResult{}, ErrSyncConflict
			}
		}
		if _, err := s.rt.Pool().Exec(ctx, `
			UPDATE code_snippets
			SET title = $2, description = $3, language = $4, category = $5,
			    command_template = $6, variables_schema = $7, tags = $8, updated_at = now()
			WHERE id = $1
		`, targetID, targetTitle, desc, lang, cat, cmd, varsJSON, tags); err != nil {
			return SyncResult{}, err
		}
	} else {
		if err := s.rt.Pool().QueryRow(ctx, `
			INSERT INTO code_snippets (space_id, owner_id, title, description, language, category, command_template, variables_schema, tags)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id
		`, targetSpaceID, actor.ID, targetTitle, desc, lang, cat, cmd, varsJSON, tags).Scan(&targetID); err != nil {
			return SyncResult{}, err
		}
	}

	linkID, err := s.upsertLink(ctx, actor.ID, SourceSnippet, in.SourceID, TargetSnippet, targetID, targetSpaceID, autoSync, srcHash)
	if err != nil {
		return SyncResult{}, err
	}
	lr, err := s.loadOwnedLink(ctx, actor.ID, linkID)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Link:            s.hydrateLink(ctx, actor, lr, srcHash),
		TargetCreatedID: targetID,
	}, nil
}

func templateHash(name, docType, content string) string {
	return ComputeHash(strings.Join([]string{name, docType, content}, "\x00"))
}

func (s *Service) syncTemplate(ctx context.Context, actor space.Actor, in SyncInput, existingLink *linkRow) (SyncResult, error) {
	var (
		srcSpaceID  *uuid.UUID
		ownerID     uuid.UUID
		name        string
		docType     string
		contentMd   string
		frontmatter json.RawMessage
	)
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, owner_id, name, doc_type, content_md, frontmatter
		FROM document_templates WHERE id = $1
	`, in.SourceID).Scan(&srcSpaceID, &ownerID, &name, &docType, &contentMd, &frontmatter)
	if errors.Is(err, pgx.ErrNoRows) {
		return SyncResult{}, ErrNotFound
	}
	if err != nil {
		return SyncResult{}, err
	}
	if ownerID != actor.ID {
		return SyncResult{}, ErrForbidden
	}
	if srcSpaceID != nil {
		if _, _, err := s.spaces.ResolveAccess(ctx, actor, *srcSpaceID); err != nil {
			return SyncResult{}, ErrNotFound
		}
	}
	targetName := strings.TrimSpace(in.TargetTitle)
	if targetName == "" {
		targetName = name
	}
	if len(frontmatter) == 0 {
		frontmatter = json.RawMessage(`{}`)
	}
	targetSpaceID := *in.TargetSpaceID
	rewritten, copied, warnings, err := s.assets.CloneMarkdownAssets(ctx, actor, targetSpaceID, contentMd)
	if err != nil {
		return SyncResult{}, err
	}
	targetHash := templateHash(targetName, docType, rewritten)

	autoSync := false
	if existingLink != nil {
		autoSync = existingLink.autoSync
	}
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}

	var targetID uuid.UUID
	if in.ExistingTargetID != nil && *in.ExistingTargetID != uuid.Nil {
		targetID = *in.ExistingTargetID
		var tSpaceID *uuid.UUID
		var tName, tType, tContent string
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT space_id, name, doc_type, content_md FROM document_templates WHERE id = $1
		`, targetID).Scan(&tSpaceID, &tName, &tType, &tContent)
		if errors.Is(err, pgx.ErrNoRows) || tSpaceID == nil {
			return SyncResult{}, ErrNotFound
		}
		if err != nil {
			return SyncResult{}, err
		}
		if *tSpaceID != targetSpaceID {
			if _, err := s.requireWritableTeamSpace(ctx, actor, *tSpaceID); err != nil {
				return SyncResult{}, err
			}
			targetSpaceID = *tSpaceID
		}
		if existingLink != nil && existingLink.lastSyncedHash != "" {
			if ComputeSyncState(targetHash, existingLink.lastSyncedHash, templateHash(tName, tType, tContent), false) == "conflict" && !in.ForceOverwrite {
				return SyncResult{}, ErrSyncConflict
			}
		}
		if _, err := s.rt.Pool().Exec(ctx, `
			UPDATE document_templates SET name = $2, doc_type = $3, content_md = $4, frontmatter = $5
			WHERE id = $1
		`, targetID, targetName, docType, rewritten, frontmatter); err != nil {
			return SyncResult{}, err
		}
	} else {
		if err := s.rt.Pool().QueryRow(ctx, `
			INSERT INTO document_templates (space_id, owner_id, name, doc_type, content_md, frontmatter)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id
		`, targetSpaceID, actor.ID, targetName, docType, rewritten, frontmatter).Scan(&targetID); err != nil {
			return SyncResult{}, err
		}
	}

	linkID, err := s.upsertLink(ctx, actor.ID, SourceTemplate, in.SourceID, TargetTemplate, targetID, targetSpaceID, autoSync, targetHash)
	if err != nil {
		return SyncResult{}, err
	}
	lr, err := s.loadOwnedLink(ctx, actor.ID, linkID)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Link:            s.hydrateLink(ctx, actor, lr, targetHash),
		CopiedAssets:    copied,
		Warnings:        warnings,
		TargetCreatedID: targetID,
	}, nil
}

func templateHashWithRewritten(ctx context.Context, s *Service, templateID uuid.UUID, rewrittenContent string) string {
	var name, docType string
	if err := s.rt.Pool().QueryRow(ctx, `SELECT name, doc_type FROM document_templates WHERE id = $1`, templateID).Scan(&name, &docType); err != nil {
		return ComputeHash(rewrittenContent)
	}
	return templateHash(name, docType, rewrittenContent)
}

func (s *Service) currentSourceHash(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID) (string, string) {
	switch sourceKind {
	case SourceRoadmap:
		snap, err := s.loadRoadmapSnapshot(ctx, sourceID)
		if err != nil {
			return "", ""
		}
		return snap.hash(), ""
	case SourceSnippet:
		var title, desc, lang, cat, cmd string
		if err := s.rt.Pool().QueryRow(ctx, `
			SELECT title, COALESCE(description, ''), language, COALESCE(category, ''), command_template
			FROM code_snippets WHERE id = $1
		`, sourceID).Scan(&title, &desc, &lang, &cat, &cmd); err != nil {
			return "", ""
		}
		return snippetHash(title, desc, lang, cat, cmd), ""
	case SourceTemplate:
		var name, docType, content string
		if err := s.rt.Pool().QueryRow(ctx, `
			SELECT name, doc_type, content_md FROM document_templates WHERE id = $1
		`, sourceID).Scan(&name, &docType, &content); err != nil {
			return "", ""
		}
		return templateHash(name, docType, content), content
	default:
		payload, err := s.loadDocSourcePayload(ctx, actor, sourceKind, sourceID)
		if err != nil {
			return "", ""
		}
		return ComputeHash(payload.contentMd), payload.contentMd
	}
}

func (s *Service) upsertLink(ctx context.Context, ownerID uuid.UUID, sourceKind string, sourceID uuid.UUID, targetKind string, targetID, targetSpaceID uuid.UUID, autoSync bool, lastHash string) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO team_sync_links (
			source_kind, source_id, owner_id, target_kind, target_id,
			target_space_id, auto_sync, last_synced_hash, last_synced_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT (source_kind, source_id, target_kind, target_id)
		DO UPDATE SET target_space_id = EXCLUDED.target_space_id,
		              auto_sync = EXCLUDED.auto_sync,
		              last_synced_hash = EXCLUDED.last_synced_hash,
		              last_synced_at = now()
		RETURNING id
	`, sourceKind, sourceID, ownerID, targetKind, targetID, targetSpaceID, autoSync, lastHash).Scan(&id)
	return id, err
}

func (s *Service) loadOwnedLink(ctx context.Context, ownerID, linkID uuid.UUID) (linkRow, error) {
	var r linkRow
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT l.id, l.source_kind, l.source_id, l.owner_id, l.target_kind, l.target_id,
		       l.target_space_id, COALESCE(sp.name, ''), l.auto_sync, l.last_synced_hash, l.last_synced_at
		FROM team_sync_links l
		LEFT JOIN spaces sp ON sp.id = l.target_space_id
		WHERE l.id = $1 AND l.owner_id = $2
	`, linkID, ownerID).Scan(
		&r.id, &r.sourceKind, &r.sourceID, &r.ownerID, &r.targetKind, &r.targetID,
		&r.targetSpaceID, &r.targetSpace, &r.autoSync, &r.lastSyncedHash, &r.lastSyncedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return linkRow{}, ErrNotFound
	}
	return r, err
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

type inboxBrief struct {
	id        uuid.UUID
	contentMd string
	tags      []string
	ocrText   string
}

type qaCitation struct {
	Index       int    `json:"index"`
	Title       string `json:"title"`
	HeadingPath string `json:"heading_path"`
	Snippet     string `json:"snippet"`
}

type qaBrief struct {
	role      string
	contentMd string
	citations []qaCitation
}

// BuildCheckinMarkdown 格式化单条学习打卡为可同步到团队空间的 Markdown。
func BuildCheckinMarkdown(roadmapTitle, nodeTitle, date string, durationMinutes int, artifacts []string, reflectionMd string) (string, string) {
	d := strings.TrimSpace(date)
	if d == "" {
		d = time.Now().Format("2006-01-02")
	}
	title := "学习打卡 · " + d
	if nt := strings.TrimSpace(nodeTitle); nt != "" {
		title = nt + " · 打卡 " + d
	}
	lines := []string{"# " + title, ""}
	if rt := strings.TrimSpace(roadmapTitle); rt != "" {
		lines = append(lines, "- 路线图："+rt)
	}
	if nt := strings.TrimSpace(nodeTitle); nt != "" {
		lines = append(lines, "- 节点："+nt)
	}
	lines = append(lines, fmt.Sprintf("- 时长：%d 分钟", durationMinutes))
	for _, u := range artifacts {
		if trimmed := strings.TrimSpace(u); trimmed != "" {
			lines = append(lines, "- 产出："+trimmed)
		}
	}
	lines = append(lines, "")
	if ref := strings.TrimSpace(reflectionMd); ref != "" {
		lines = append(lines, ref)
	} else {
		lines = append(lines, "（无心得备注）")
	}
	return title, strings.Join(lines, "\n")
}

// BuildQuizMarkdown 格式化单条节点自测题为可同步到团队空间的 Markdown。
func BuildQuizMarkdown(roadmapTitle, nodeTitle, modelName, createdAt, contentMd string) (string, string) {
	nt := strings.TrimSpace(nodeTitle)
	if nt == "" {
		nt = "学习节点"
	}
	title := nt + " · 自测题"
	lines := []string{"# " + title, ""}
	if rt := strings.TrimSpace(roadmapTitle); rt != "" {
		lines = append(lines, "- 路线图："+rt)
	}
	lines = append(lines, "- 节点："+nt)
	if m := strings.TrimSpace(modelName); m != "" {
		lines = append(lines, "- 生成模型："+m)
	}
	if c := strings.TrimSpace(createdAt); c != "" {
		lines = append(lines, "- 生成时间："+c)
	}
	lines = append(lines, "", strings.TrimSpace(contentMd))
	return title, strings.Join(lines, "\n")
}

// BuildInboxBatchMarkdown 将单条或多条闪念组装为文档正文（不移除原闪念）。
func BuildInboxBatchMarkdown(title string, items []inboxBrief) string {
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(strings.TrimSpace(title))
	b.WriteString("\n\n")
	if len(items) == 1 {
		it := items[0]
		b.WriteString(strings.TrimSpace(it.contentMd))
		if strings.TrimSpace(it.ocrText) != "" {
			b.WriteString("\n\n## 图片 OCR\n\n")
			b.WriteString(strings.TrimSpace(it.ocrText))
		}
		return b.String()
	}
	b.WriteString("## 闪念记录汇总\n\n")
	for _, it := range items {
		b.WriteString("- ")
		b.WriteString(strings.TrimSpace(it.contentMd))
		b.WriteString("\n")
		if strings.TrimSpace(it.ocrText) != "" {
			b.WriteString("  - OCR: ")
			b.WriteString(strings.TrimSpace(it.ocrText))
			b.WriteString("\n")
		}
	}
	return b.String()
}

// BuildQAConversationMarkdown 将整段 AI 问答会话格式化为团队 FAQ Markdown。
func BuildQAConversationMarkdown(convTitle string, msgs []qaBrief) string {
	var b strings.Builder
	title := strings.TrimSpace(convTitle)
	if title == "" {
		title = "AI 问答沉淀"
	}
	b.WriteString("# ")
	b.WriteString(title)
	b.WriteString("\n\n")
	for _, m := range msgs {
		if m.role == "user" {
			b.WriteString("## 提问\n\n")
			b.WriteString(strings.TrimSpace(m.contentMd))
			b.WriteString("\n\n")
			continue
		}
		b.WriteString("### 回答\n\n")
		b.WriteString(strings.TrimSpace(m.contentMd))
		b.WriteString("\n\n")
		if len(m.citations) > 0 {
			b.WriteString("**参考来源**\n\n")
			for _, c := range m.citations {
				fmt.Fprintf(&b, "- [%d] %s", c.Index, c.Title)
				if c.HeadingPath != "" {
					fmt.Fprintf(&b, " (%s)", c.HeadingPath)
				}
				b.WriteString("\n")
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimSpace(b.String())
}

// BuildQAMessageMarkdown 将单条 AI 回答与上一条提问格式化为团队 FAQ Markdown。
func BuildQAMessageMarkdown(question, answer string, citations []qaCitation) (string, string) {
	q := strings.TrimSpace(question)
	title := "AI 问答沉淀 " + time.Now().Format("2006-01-02")
	if q != "" {
		r := []rune(q)
		if len(r) > 48 {
			title = string(r[:48])
		} else {
			title = q
		}
	}
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(title)
	b.WriteString("\n\n")
	if q != "" {
		b.WriteString("## 问题\n\n")
		b.WriteString(q)
		b.WriteString("\n\n")
	}
	b.WriteString("## 解答\n\n")
	b.WriteString(strings.TrimSpace(answer))
	b.WriteString("\n")
	if len(citations) > 0 {
		b.WriteString("\n## 参考来源\n\n")
		for _, c := range citations {
			fmt.Fprintf(&b, "- [%d] %s", c.Index, c.Title)
			if c.HeadingPath != "" {
				fmt.Fprintf(&b, " (%s)", c.HeadingPath)
			}
			b.WriteString("\n")
		}
	}
	return title, strings.TrimSpace(b.String())
}

func mapDomainErr(err error) error {
	switch {
	case errors.Is(err, doc.ErrNotFound), errors.Is(err, space.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, doc.ErrForbidden), errors.Is(err, space.ErrForbidden):
		return ErrForbidden
	case errors.Is(err, doc.ErrInvalid):
		return ErrInvalid
	default:
		return err
	}
}

func errorCode(err error) string {
	var scanErr *doc.SecretScanError
	switch {
	case errors.As(err, &scanErr):
		return "SECRET_DETECTED"
	case errors.Is(err, ErrSyncConflict):
		return "SYNC_CONFLICT"
	case errors.Is(err, ErrTargetNotTeam):
		return "TARGET_NOT_TEAM"
	case errors.Is(err, ErrForbidden):
		return "FORBIDDEN"
	case errors.Is(err, ErrNotFound):
		return "NOT_FOUND"
	default:
		return "SYNC_FAILED"
	}
}
