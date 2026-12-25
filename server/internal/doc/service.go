package doc

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	ErrNotFound  = errors.New("document not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid document")
)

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
}

// NewService 创建文档服务。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	return &Service{rt: rt, spaces: spaces}
}

// SetIndexer 注入向量化入队适配器。
func (s *Service) SetIndexer(indexer Indexer) {
	s.indexer = indexer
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
	ExcludeFromAI bool            `json:"exclude_from_ai"`
	IndexStatus   string          `json:"index_status"`
	IndexError    *string         `json:"index_error"`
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
	Tags        []string        `json:"tags"`
	Visibility    *string         `json:"visibility"`
	ExcludeFromAI *bool           `json:"exclude_from_ai"`
	ParentID      *uuid.UUID      `json:"parent_id"`
	SortOrder   *int32          `json:"sort_order"`
	Move        bool            `json:"move"`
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
	slug := UniqueSlug(title, func(candidate string) bool {
		exists, _ := s.rt.Queries().DocumentSlugExists(ctx, dbgen.DocumentSlugExistsParams{SpaceID: spaceID, Slug: candidate})
		return exists
	})
	frontmatter := input.Frontmatter
	if len(frontmatter) == 0 {
		frontmatter = []byte(`{}`)
	}
	created, err := s.rt.Queries().CreateDocument(ctx, dbgen.CreateDocumentParams{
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
	if err != nil {
		return Document{}, err
	}
	return toDocument(created), nil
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
	if input.Visibility != nil {
		if *input.Visibility != "" && !isValidVisibility(*input.Visibility) {
			return Document{}, ErrInvalid
		}
		visibility = pgtype.Text{String: *input.Visibility, Valid: *input.Visibility != ""}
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
	if input.ExcludeFromAI != nil && *input.ExcludeFromAI != current.ExcludeFromAi {
		updated, err = s.setExcludeFromAI(ctx, actor, updated, *input.ExcludeFromAI)
		if err != nil {
			return Document{}, err
		}
	}
	return toDocument(updated), nil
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

// Publish 发布文档并在同一事务内写入 content_hash 与异步索引任务。
func (s *Service) Publish(ctx context.Context, actor space.Actor, id uuid.UUID) (Document, error) {
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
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
	if _, err := tx.Exec(ctx, `UPDATE documents SET index_status = $2, index_error = NULL WHERE id = $1`, published.ID, indexStatus); err != nil {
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
	return Document{
		ID:            doc.ID,
		SpaceID:       doc.SpaceID,
		ParentID:      uuidPtr(doc.ParentID),
		Title:         doc.Title,
		Slug:          doc.Slug,
		DocType:       doc.DocType,
		IsFolder:      doc.IsFolder,
		ContentMd:     doc.ContentMd,
		Frontmatter:   frontmatter,
		Tags:          doc.Tags,
		Status:        doc.Status,
		Visibility:    visibility,
		OwnerID:       doc.OwnerID,
		ExcludeFromAI: doc.ExcludeFromAi,
		IndexStatus:   doc.IndexStatus,
		IndexError:    indexError,
	}
}

func uuidPtr(value pgtype.UUID) *uuid.UUID {
	if !value.Valid {
		return nil
	}
	id := uuid.UUID(value.Bytes)
	return &id
}
