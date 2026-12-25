package doc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	ErrNotFound  = errors.New("document not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid document")
	ErrConflict  = errors.New("document conflict")
)

// SecretScanError 表示文档在公开/发布/分享/导出前命中高或中危敏感信息。
type SecretScanError struct {
	Result security.ScanResult
}

func (e *SecretScanError) Error() string {
	return "secret detected in document"
}

// StaleDocItem 表示待复核或已废弃文档清单项。
type StaleDocItem struct {
	ID              uuid.UUID  `json:"id"`
	SpaceID         uuid.UUID  `json:"space_id"`
	SpaceName       string     `json:"space_name"`
	Title           string     `json:"title"`
	Status          string     `json:"status"`
	ReviewCycleDays *int32     `json:"review_cycle_days"`
	LastVerifiedAt  *time.Time `json:"last_verified_at"`
	NextReviewAt    *time.Time `json:"next_review_at"`
	SecretScanState string     `json:"secret_scan_state"`
}

// Indexer 抽象向量化任务入队与分块清理，避免 doc 包直接依赖 River Worker。
type Indexer interface {
	EnqueueTx(ctx context.Context, tx pgx.Tx, docID uuid.UUID, force bool) error
	ClearChunksTx(ctx context.Context, tx pgx.Tx, docID uuid.UUID) error
}

// Service 处理目录树与文档草稿。
type Service struct {
	rt      *runtime.Runtime
	spaces  *space.Service
	indexer Indexer
	audit   *audit.Service
}

// NewService 创建文档服务。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	return &Service{rt: rt, spaces: spaces}
}

// SetIndexer 注入向量化入队适配器。
func (s *Service) SetIndexer(indexer Indexer) {
	s.indexer = indexer
}

// SetAudit 注入审计日志服务。
func (s *Service) SetAudit(svc *audit.Service) {
	s.audit = svc
}

// TreeNode 是目录树轻量节点。
type TreeNode struct {
	ID        uuid.UUID  `json:"id"`
	ParentID  *uuid.UUID `json:"parent_id"`
	Title     string     `json:"title"`
	Slug      string     `json:"slug"`
	DocType   string     `json:"doc_type"`
	IsFolder  bool       `json:"is_folder"`
	Status    string     `json:"status"`
	SortOrder int32      `json:"sort_order"`
	TreePath  string     `json:"tree_path"`
}

// Document 是文档详情。
type Document struct {
	ID          uuid.UUID       `json:"id"`
	SpaceID     uuid.UUID       `json:"space_id"`
	ParentID    *uuid.UUID      `json:"parent_id"`
	Title       string          `json:"title"`
	Slug        string          `json:"slug"`
	DocType     string          `json:"doc_type"`
	IsFolder    bool            `json:"is_folder"`
	ContentMd   string          `json:"content_md"`
	Frontmatter json.RawMessage `json:"frontmatter"`
	Tags        []string        `json:"tags"`
	Status      string          `json:"status"`
	Visibility  *string         `json:"visibility"`
	OwnerID       uuid.UUID       `json:"owner_id"`
	ExcludeFromAI   bool            `json:"exclude_from_ai"`
	IndexStatus     string          `json:"index_status"`
	IndexError      *string         `json:"index_error"`
	ReviewCycleDays *int32          `json:"review_cycle_days"`
	LastVerifiedAt  *time.Time      `json:"last_verified_at"`
	NextReviewAt    *time.Time      `json:"next_review_at"`
	SecretScanState string          `json:"secret_scan_state"`
	Stale           bool            `json:"stale"`
}

// CreateInput 是新建文档或文件夹请求。
type CreateInput struct {
	ParentID    *uuid.UUID      `json:"parent_id"`
	IsFolder    bool            `json:"is_folder"`
	Title       string          `json:"title"`
	DocType     string          `json:"doc_type"`
	ContentMd   string          `json:"content_md"`
	Frontmatter json.RawMessage `json:"frontmatter"`
}

// UpdateInput 是保存草稿或移动节点请求。
type UpdateInput struct {
	Title       *string         `json:"title"`
	ContentMd   *string         `json:"content_md"`
	Frontmatter json.RawMessage `json:"frontmatter"`
	Tags             []string        `json:"tags"`
	Status           *string         `json:"status"`
	Visibility       *string         `json:"visibility"`
	ExcludeFromAI    *bool           `json:"exclude_from_ai"`
	ReviewCycleDays  *int32          `json:"review_cycle_days"`
	BypassSecretScan bool            `json:"bypass_secret_scan"`
	ParentID         *uuid.UUID      `json:"parent_id"`
	SortOrder        *int32          `json:"sort_order"`
	Move             bool            `json:"move"`
}

// Tree 返回空间目录树。
func (s *Service) Tree(ctx context.Context, actor space.Actor, spaceID uuid.UUID, docType string) ([]TreeNode, error) {
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, err
	}
	rows, err := s.rt.Queries().ListSpaceDocuments(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	out := make([]TreeNode, 0, len(rows))
	for _, row := range rows {
		if docType != "" && docType != "roadmap" && !row.IsFolder && row.DocType != docType {
			continue
		}
		out = append(out, toTreeNode(row))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		if out[i].IsFolder != out[j].IsFolder {
			return out[i].IsFolder
		}
		if out[i].Title != out[j].Title {
			return out[i].Title < out[j].Title
		}
		return out[i].TreePath < out[j].TreePath
	})
	return out, nil
}

func isValidDocType(v string) bool {
	return v == "rfc" || v == "tech_doc" || v == "faq" || v == "blog"
}

func isValidVisibility(v string) bool {
	return v == space.VisPrivate || v == space.VisInternal || v == space.VisLink || v == space.VisPublic
}

// Create 新建文档或文件夹。
func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, input CreateInput) (Document, error) {
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return Document{}, err
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return Document{}, ErrForbidden
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return Document{}, ErrInvalid
	}
	docType := input.DocType
	if docType == "" {
		docType = "tech_doc"
	}
	if !isValidDocType(docType) {
		return Document{}, ErrInvalid
	}
	id := uuid.New()
	parentPath := ""
	var parentID pgtype.UUID
	if input.ParentID != nil {
		parent, err := s.rt.Queries().GetDocumentByID(ctx, *input.ParentID)
		if err != nil || parent.SpaceID != spaceID || !parent.IsFolder {
			return Document{}, ErrInvalid
		}
		parentPath = parent.TreePath
		parentID = pgtype.UUID{Bytes: *input.ParentID, Valid: true}
	}
	frontmatter := input.Frontmatter
	if len(frontmatter) == 0 {
		frontmatter = []byte(`{}`)
	}
	exists := func(candidate string) (bool, error) {
		return s.rt.Queries().DocumentSlugExists(ctx, dbgen.DocumentSlugExistsParams{SpaceID: spaceID, Slug: candidate})
	}
	created, err := createDocumentWithRetry(
		func(attempt int) (string, error) {
			if attempt == 2 {
				prefix, _ := slugBase(title)
				return randomSlug(prefix, exists)
			}
			return UniqueSlugE(title, exists)
		},
		func(slug string) (dbgen.Document, error) {
			return s.rt.Queries().CreateDocument(ctx, dbgen.CreateDocumentParams{
				ID:          id,
				SpaceID:     spaceID,
				ParentID:    parentID,
				TreePath:    JoinPath(parentPath, LabelFromID(id)),
				SortOrder:   0,
				IsFolder:    input.IsFolder,
				Slug:        slug,
				Title:       title,
				DocType:     docType,
				ContentMd:   input.ContentMd,
				Frontmatter: frontmatter,
				Tags:        []string{},
				Status:      "draft",
				OwnerID:     actor.ID,
				CreatedBy:   actor.ID,
				UpdatedBy:   actor.ID,
			})
		},
	)
	if err != nil {
		return Document{}, err
	}
	return toDocument(created), nil
}

func isSlugUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" &&
		(pgErr.ConstraintName == "" || strings.Contains(pgErr.ConstraintName, "slug"))
}

func createDocumentWithRetry(
	nextSlug func(attempt int) (string, error),
	insert func(slug string) (dbgen.Document, error),
) (dbgen.Document, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		slug, err := nextSlug(attempt)
		if err != nil {
			return dbgen.Document{}, err
		}
		created, err := insert(slug)
		if err == nil {
			return created, nil
		}
		if !isSlugUniqueViolation(err) {
			return dbgen.Document{}, err
		}
		lastErr = err
	}
	return dbgen.Document{}, fmt.Errorf("%w: %w", ErrConflict, lastErr)
}

// Get 返回文档详情。
func (s *Service) Get(ctx context.Context, actor space.Actor, id uuid.UUID) (Document, error) {
	doc, err := s.loadReadable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	return toDocument(doc), nil
}

// Update 保存草稿或移动节点。
func (s *Service) Update(ctx context.Context, actor space.Actor, id uuid.UUID, input UpdateInput) (Document, error) {
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	if input.Move || input.ParentID != nil || input.SortOrder != nil {
		if err := s.move(ctx, actor, current, input); err != nil {
			return Document{}, err
		}
		current, err = s.rt.Queries().GetDocumentByID(ctx, id)
		if err != nil {
			return Document{}, err
		}
	}
	title := current.Title
	if input.Title != nil && strings.TrimSpace(*input.Title) != "" {
		title = strings.TrimSpace(*input.Title)
	}
	content := current.ContentMd
	if input.ContentMd != nil {
		content = *input.ContentMd
	}
	frontmatter := current.Frontmatter
	if len(input.Frontmatter) > 0 {
		frontmatter = input.Frontmatter
	}
	tags := current.Tags
	if input.Tags != nil {
		tags = input.Tags
	}
	visibility := current.Visibility
	scanState := ""
	if input.Visibility != nil {
		if *input.Visibility != "" && !isValidVisibility(*input.Visibility) {
			return Document{}, ErrInvalid
		}
		if *input.Visibility == "public" {
			state, err := s.enforceSecretScan(ctx, actor, current.SpaceID, current.ID, title+"\n"+content, input.BypassSecretScan)
			if err != nil {
				return Document{}, err
			}
			scanState = state
		}
		visibility = pgtype.Text{String: *input.Visibility, Valid: *input.Visibility != ""}
	}
	if input.Status != nil {
		nextStatus := strings.TrimSpace(*input.Status)
		if !isValidDocStatus(nextStatus) {
			return Document{}, ErrInvalid
		}
		if nextStatus == "published" && current.Status != "published" {
			state, err := s.enforceSecretScan(ctx, actor, current.SpaceID, current.ID, title+"\n"+content, input.BypassSecretScan)
			if err != nil {
				return Document{}, err
			}
			scanState = state
		}
	}
	updated, err := s.rt.Queries().UpdateDocumentContent(ctx, dbgen.UpdateDocumentContentParams{
		ID:          current.ID,
		Title:       title,
		ContentMd:   content,
		Frontmatter: frontmatter,
		Tags:        tags,
		Visibility:  visibility,
		UpdatedBy:   actor.ID,
	})
	if err != nil {
		return Document{}, err
	}
	if input.Status != nil {
		nextStatus := strings.TrimSpace(*input.Status)
		if nextStatus != current.Status {
			if _, err := s.rt.Pool().Exec(ctx, `UPDATE documents SET status = $2 WHERE id = $1`, updated.ID, nextStatus); err != nil {
				return Document{}, err
			}
			_, _ = s.rt.Pool().Exec(ctx, `UPDATE document_chunks SET doc_status = $2 WHERE document_id = $1`, updated.ID, nextStatus)
			updated.Status = nextStatus
		}
	}
	if scanState != "" {
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET secret_scan_state = $2 WHERE id = $1`, updated.ID, scanState)
		updated.SecretScanState = scanState
	}
	if input.ReviewCycleDays != nil {
		updated, err = s.setReviewCycle(ctx, updated, *input.ReviewCycleDays)
		if err != nil {
			return Document{}, err
		}
	}
	if input.ExcludeFromAI != nil && *input.ExcludeFromAI != current.ExcludeFromAi {
		updated, err = s.setExcludeFromAI(ctx, actor, updated, *input.ExcludeFromAI)
		if err != nil {
			return Document{}, err
		}
	}
	return toDocument(updated), nil
}

func (s *Service) enforceSecretScan(ctx context.Context, actor space.Actor, spaceID, docID uuid.UUID, text string, bypass bool) (string, error) {
	if s.rt.Pool() == nil {
		return "clean", nil
	}
	var rawSettings []byte
	if err := s.rt.Pool().QueryRow(ctx, `SELECT settings FROM spaces WHERE id = $1`, spaceID).Scan(&rawSettings); err != nil {
		return "", err
	}
	if !security.ParseSpacePolicy(rawSettings).SecretScanEnabled {
		return "unchecked", nil
	}
	res := security.Scan(text)
	if !res.HasBlockingFindings() {
		return "clean", nil
	}
	if bypass {
		slog.Warn("secret scan bypassed with audit", "user_id", actor.ID, "doc_id", docID, "finding_count", len(res.Findings))
		aid := actor.ID
		s.audit.Record(ctx, audit.Entry{
			ActorID:      &aid,
			ActorRole:    actor.GlobalRole,
			Category:     "security",
			Action:       "security.secret_scan_bypass",
			ResourceType: "document",
			ResourceID:   docID.String(),
			Outcome:      audit.OutcomeSuccess,
			Summary:      fmt.Sprintf("文档敏感信息扫描被审计放行（命中 %d 项）", len(res.Findings)),
			Details:      map[string]any{"finding_count": len(res.Findings), "source": "document"},
		})
		return "bypassed", nil
	}
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET secret_scan_state = 'warning' WHERE id = $1`, docID)
	return "warning", &SecretScanError{Result: res}
}

func (s *Service) setReviewCycle(ctx context.Context, doc dbgen.Document, days int32) (dbgen.Document, error) {
	if days < 0 || days > 3650 {
		return dbgen.Document{}, ErrInvalid
	}
	var (
		cyclePtr *int32
		nextPtr  *time.Time
	)
	if days > 0 {
		cyclePtr = &days
		base := time.Now()
		if doc.LastVerifiedAt.Valid {
			base = doc.LastVerifiedAt.Time
		}
		t := base.Add(time.Duration(days) * 24 * time.Hour)
		nextPtr = &t
	}
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return dbgen.Document{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE documents SET review_cycle_days = $2, next_review_at = $3 WHERE id = $1`, doc.ID, cyclePtr, nextPtr); err != nil {
		return dbgen.Document{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE document_chunks SET doc_next_review_at = $2 WHERE document_id = $1`, doc.ID, nextPtr); err != nil {
		return dbgen.Document{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return dbgen.Document{}, err
	}
	return s.rt.Queries().GetDocumentByID(ctx, doc.ID)
}

// Scan 对文档执行按需 Secret Scanning（不修改正文，不回传明文）。
func (s *Service) Scan(ctx context.Context, actor space.Actor, id uuid.UUID) (security.ScanResult, error) {
	current, err := s.loadReadable(ctx, actor, id)
	if err != nil {
		return security.ScanResult{}, err
	}
	res := security.Scan(current.Title + "\n" + current.ContentMd)
	if s.rt.Pool() != nil {
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET secret_scan_state = $2 WHERE id = $1`, current.ID, res.State)
	}
	return res, nil
}

// VerifyFreshness 一键「验证仍有效」：刷新 last_verified_at、重算 next_review_at 并同步分块保鲜时间。
func (s *Service) VerifyFreshness(ctx context.Context, actor space.Actor, id uuid.UUID, reviewCycleDays *int32) (Document, error) {
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	cycle := current.ReviewCycleDays
	if reviewCycleDays != nil {
		if *reviewCycleDays < 0 || *reviewCycleDays > 3650 {
			return Document{}, ErrInvalid
		}
		if *reviewCycleDays == 0 {
			cycle = pgtype.Int4{}
		} else {
			cycle = pgtype.Int4{Int32: *reviewCycleDays, Valid: true}
		}
	}
	now := time.Now()
	var nextPtr *time.Time
	var cyclePtr *int32
	if cycle.Valid && cycle.Int32 > 0 {
		v := cycle.Int32
		cyclePtr = &v
		t := now.Add(time.Duration(v) * 24 * time.Hour)
		nextPtr = &t
	}
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Document{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		UPDATE documents
		SET last_verified_at = $2, review_cycle_days = $3, next_review_at = $4, updated_by = $5, updated_at = now()
		WHERE id = $1
	`, current.ID, now, cyclePtr, nextPtr, actor.ID); err != nil {
		return Document{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE document_chunks SET doc_next_review_at = $2 WHERE document_id = $1`, current.ID, nextPtr); err != nil {
		return Document{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Document{}, err
	}
	updated, err := s.rt.Queries().GetDocumentByID(ctx, current.ID)
	if err != nil {
		return Document{}, err
	}
	return toDocument(updated), nil
}

// Deprecate 标记文档为 deprecated 并同步更新分块状态，令 RAG 立即告警。
func (s *Service) Deprecate(ctx context.Context, actor space.Actor, id uuid.UUID) (Document, error) {
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Document{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE documents SET status = 'deprecated', updated_by = $2, updated_at = now() WHERE id = $1`, current.ID, actor.ID); err != nil {
		return Document{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE document_chunks SET doc_status = 'deprecated' WHERE document_id = $1`, current.ID); err != nil {
		return Document{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Document{}, err
	}
	updated, err := s.rt.Queries().GetDocumentByID(ctx, current.ID)
	if err != nil {
		return Document{}, err
	}
	return toDocument(updated), nil
}

// ListStale 返回当前用户有权限访问的已过期或已废弃文档清单。
func (s *Service) ListStale(ctx context.Context, actor space.Actor) ([]StaleDocItem, error) {
	rows, err := s.rt.Pool().Query(ctx, `
		WITH accessible_spaces AS (
			SELECT sp.id, sp.name
			FROM spaces sp
			LEFT JOIN space_members sm ON sm.space_id = sp.id AND sm.user_id = $1
			WHERE (sp.space_type = 'personal' AND sp.owner_id = $1)
			   OR (sp.space_type = 'team' AND (sm.user_id IS NOT NULL OR sp.visibility IN ('internal', 'public')))
		)
		SELECT d.id, d.space_id, a.name, d.title, d.status, d.review_cycle_days,
		       d.last_verified_at, d.next_review_at, d.secret_scan_state
		FROM documents d
		JOIN accessible_spaces a ON a.id = d.space_id
		WHERE d.deleted_at IS NULL
		  AND d.is_folder = false
		  AND (d.visibility IS NULL OR d.visibility <> 'private' OR d.owner_id = $1)
		  AND (d.status = 'deprecated' OR (d.next_review_at IS NOT NULL AND d.next_review_at < now()))
		ORDER BY d.next_review_at ASC NULLS LAST, d.updated_at DESC
		LIMIT 100
	`, actor.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []StaleDocItem{}
	for rows.Next() {
		var item StaleDocItem
		if err := rows.Scan(
			&item.ID, &item.SpaceID, &item.SpaceName, &item.Title, &item.Status,
			&item.ReviewCycleDays, &item.LastVerifiedAt, &item.NextReviewAt, &item.SecretScanState,
		); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) setExcludeFromAI(ctx context.Context, actor space.Actor, current dbgen.Document, exclude bool) (dbgen.Document, error) {
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return dbgen.Document{}, err
	}
	defer tx.Rollback(ctx)

	status := "pending"
	if exclude {
		status = "excluded"
		if s.indexer != nil {
			if err := s.indexer.ClearChunksTx(ctx, tx, current.ID); err != nil {
				return dbgen.Document{}, err
			}
		} else {
			if _, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE document_id = $1`, current.ID); err != nil {
				return dbgen.Document{}, err
			}
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE documents
		SET exclude_from_ai = $2, index_status = $3, index_error = NULL, updated_by = $4, updated_at = now()
		WHERE id = $1
	`, current.ID, exclude, status, actor.ID); err != nil {
		return dbgen.Document{}, err
	}
	if !exclude && current.Status == "published" && s.indexer != nil {
		if err := s.indexer.EnqueueTx(ctx, tx, current.ID, true); err != nil {
			return dbgen.Document{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return dbgen.Document{}, err
	}
	return s.rt.Queries().GetDocumentByID(ctx, current.ID)
}

// Delete 软删除节点及其子树。
func (s *Service) Delete(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return err
	}
	return s.rt.Queries().SoftDeleteDocumentTree(ctx, dbgen.SoftDeleteDocumentTreeParams{
		UpdatedBy: actor.ID,
		SpaceID:   current.SpaceID,
		TreePath:  current.TreePath,
	})
}

// Publish 发布文档并在同一事务内写入 content_hash 与异步索引任务（默认执行密钥扫描）。
func (s *Service) Publish(ctx context.Context, actor space.Actor, id uuid.UUID) (Document, error) {
	return s.PublishWithOptions(ctx, actor, id, false)
}

// PublishWithOptions 发布文档；当公开或空间开启扫描且命中敏感信息时阻断（可显式审计放行）。
func (s *Service) PublishWithOptions(ctx context.Context, actor space.Actor, id uuid.UUID, bypassSecretScan bool) (Document, error) {
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	scanState := current.SecretScanState
	if !current.IsFolder {
		var spaceVis string
		_ = s.rt.Pool().QueryRow(ctx, `SELECT visibility FROM spaces WHERE id = $1`, current.SpaceID).Scan(&spaceVis)
		effVis := spaceVis
		if current.Visibility.Valid && current.Visibility.String != "" {
			effVis = current.Visibility.String
		}
		if effVis == "public" {
			st, err := s.enforceSecretScan(ctx, actor, current.SpaceID, current.ID, current.Title+"\n"+current.ContentMd, bypassSecretScan)
			if err != nil {
				return Document{}, err
			}
			scanState = st
		}
	}
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Document{}, err
	}
	defer tx.Rollback(ctx)
	q := s.rt.Queries().WithTx(tx)

	published, err := q.PublishDocument(ctx, dbgen.PublishDocumentParams{
		ID:          current.ID,
		ContentHash: pgtype.Text{String: crypto.SHA256Hex(current.ContentMd), Valid: true},
		UpdatedBy:   actor.ID,
	})
	if err != nil {
		return Document{}, err
	}
	indexStatus := "pending"
	if published.ExcludeFromAi || published.IsFolder {
		indexStatus = "excluded"
	}
	if _, err := tx.Exec(ctx, `UPDATE documents SET index_status = $2, index_error = NULL, secret_scan_state = $3 WHERE id = $1`, published.ID, indexStatus, scanState); err != nil {
		return Document{}, err
	}
	if indexStatus == "pending" && s.indexer != nil {
		if err := s.indexer.EnqueueTx(ctx, tx, published.ID, false); err != nil {
			return Document{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Document{}, err
	}
	published.IndexStatus = indexStatus
	published.IndexError = pgtype.Text{}
	published.SecretScanState = scanState
	return toDocument(published), nil
}

// Reindex 手动重试文档向量化（Force=true 忽略哈希判重）。
func (s *Service) Reindex(ctx context.Context, actor space.Actor, id uuid.UUID) (Document, error) {
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	if current.IsFolder || current.ExcludeFromAi {
		return Document{}, ErrInvalid
	}
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Document{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE documents SET index_status = 'pending', index_error = NULL, updated_by = $2, updated_at = now() WHERE id = $1`, current.ID, actor.ID); err != nil {
		return Document{}, err
	}
	if s.indexer != nil {
		if err := s.indexer.EnqueueTx(ctx, tx, current.ID, true); err != nil {
			return Document{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Document{}, err
	}
	current.IndexStatus = "pending"
	current.IndexError = pgtype.Text{}
	return toDocument(current), nil
}

func (s *Service) move(ctx context.Context, actor space.Actor, current dbgen.Document, input UpdateInput) error {
	parentPath := ""
	var parentID pgtype.UUID
	if input.ParentID != nil {
		if *input.ParentID == current.ID {
			return ErrInvalid
		}
		parent, err := s.rt.Queries().GetDocumentByID(ctx, *input.ParentID)
		if err != nil || parent.SpaceID != current.SpaceID || !parent.IsFolder {
			return ErrInvalid
		}
		if strings.HasPrefix(parent.TreePath, current.TreePath+".") || parent.TreePath == current.TreePath {
			return ErrInvalid
		}
		parentPath = parent.TreePath
		parentID = pgtype.UUID{Bytes: *input.ParentID, Valid: true}
	}
	sortOrder := current.SortOrder
	if input.SortOrder != nil {
		sortOrder = *input.SortOrder
	}
	newPath := JoinPath(parentPath, LabelFromID(current.ID))
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := s.rt.Queries().WithTx(tx)
	if err := q.MoveDocument(ctx, dbgen.MoveDocumentParams{
		ID:        current.ID,
		ParentID:  parentID,
		TreePath:  newPath,
		SortOrder: sortOrder,
		UpdatedBy: actor.ID,
	}); err != nil {
		return err
	}
	desc, err := q.ListDocumentDescendants(ctx, dbgen.ListDocumentDescendantsParams{
		SpaceID:  current.SpaceID,
		Column2:  current.TreePath,
		ID:       current.ID,
	})
	if err != nil {
		return err
	}
	for _, item := range desc {
		if err := q.UpdateDocumentPath(ctx, dbgen.UpdateDocumentPathParams{
			ID:       item.ID,
			TreePath: ReplacePrefix(item.TreePath, current.TreePath, newPath),
		}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Service) loadReadable(ctx context.Context, actor space.Actor, id uuid.UUID) (dbgen.Document, error) {
	doc, err := s.rt.Queries().GetDocumentByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dbgen.Document{}, ErrNotFound
		}
		return dbgen.Document{}, err
	}
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, doc.SpaceID); err != nil {
		return dbgen.Document{}, ErrNotFound
	}
	return doc, nil
}

func (s *Service) loadWritable(ctx context.Context, actor space.Actor, id uuid.UUID) (dbgen.Document, error) {
	doc, err := s.loadReadable(ctx, actor, id)
	if err != nil {
		return dbgen.Document{}, err
	}
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, doc.SpaceID)
	if err != nil {
		return dbgen.Document{}, err
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return dbgen.Document{}, ErrForbidden
	}
	return doc, nil
}

func toTreeNode(row dbgen.ListSpaceDocumentsRow) TreeNode {
	return TreeNode{
		ID:        row.ID,
		ParentID:  uuidPtr(row.ParentID),
		Title:     row.Title,
		Slug:      row.Slug,
		DocType:   row.DocType,
		IsFolder:  row.IsFolder,
		Status:    row.Status,
		SortOrder: row.SortOrder,
		TreePath:  row.TreePath,
	}
}

func toDocument(doc dbgen.Document) Document {
	var visibility *string
	if doc.Visibility.Valid {
		visibility = &doc.Visibility.String
	}
	frontmatter := json.RawMessage(doc.Frontmatter)
	if len(frontmatter) == 0 {
		frontmatter = json.RawMessage(`{}`)
	}
	var indexError *string
	if doc.IndexError.Valid {
		indexError = &doc.IndexError.String
	}
	var reviewCycle *int32
	if doc.ReviewCycleDays.Valid {
		v := doc.ReviewCycleDays.Int32
		reviewCycle = &v
	}
	var lastVerified *time.Time
	if doc.LastVerifiedAt.Valid {
		t := doc.LastVerifiedAt.Time
		lastVerified = &t
	}
	var nextReview *time.Time
	if doc.NextReviewAt.Valid {
		t := doc.NextReviewAt.Time
		nextReview = &t
	}
	stale := doc.Status == "deprecated" || (nextReview != nil && nextReview.Before(time.Now()))
	return Document{
		ID:              doc.ID,
		SpaceID:         doc.SpaceID,
		ParentID:        uuidPtr(doc.ParentID),
		Title:           doc.Title,
		Slug:            doc.Slug,
		DocType:         doc.DocType,
		IsFolder:        doc.IsFolder,
		ContentMd:       doc.ContentMd,
		Frontmatter:     frontmatter,
		Tags:            doc.Tags,
		Status:          doc.Status,
		Visibility:      visibility,
		OwnerID:         doc.OwnerID,
		ExcludeFromAI:   doc.ExcludeFromAi,
		IndexStatus:     doc.IndexStatus,
		IndexError:      indexError,
		ReviewCycleDays: reviewCycle,
		LastVerifiedAt:  lastVerified,
		NextReviewAt:    nextReview,
		SecretScanState: doc.SecretScanState,
		Stale:           stale,
	}
}

// StartFreshnessMonitor 启动轻量定时保鲜巡检协程，对齐过期元数据并记录待复核文档数量。
func (s *Service) StartFreshnessMonitor(ctx context.Context) {
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
		s.reconcileFreshness(ctx)
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.reconcileFreshness(ctx)
			}
		}
	}()
}

func (s *Service) reconcileFreshness(ctx context.Context) {
	if s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	if _, err := s.rt.Pool().Exec(ctx, `
		UPDATE document_chunks c
		SET doc_status = d.status, doc_next_review_at = d.next_review_at
		FROM documents d
		WHERE c.document_id = d.id
		  AND (c.doc_status IS DISTINCT FROM d.status OR c.doc_next_review_at IS DISTINCT FROM d.next_review_at)
	`); err != nil {
		slog.Warn("freshness chunk sync failed", "err", err)
	}
	var staleCount int64
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FROM documents
		WHERE deleted_at IS NULL AND is_folder = false
		  AND (status = 'deprecated' OR (next_review_at IS NOT NULL AND next_review_at < now()))
	`).Scan(&staleCount); err == nil && staleCount > 0 {
		slog.Info("freshness check completed", "stale_docs", staleCount)
	}
}

func isValidDocStatus(status string) bool {
	switch status {
	case "draft", "in_review", "approved", "published", "deprecated":
		return true
	}
	return false
}

func uuidPtr(value pgtype.UUID) *uuid.UUID {
	if !value.Valid {
		return nil
	}
	id := uuid.UUID(value.Bytes)
	return &id
}
