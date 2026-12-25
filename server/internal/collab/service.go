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
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid request")
	reWikiLink   = regexp.MustCompile(`\[\[([^\]|]+)(?:\|([^\]]+))?\]\]`)
	reMention    = regexp.MustCompile(`@([a-zA-Z0-9_.-]{2,32})`)
)

// WikiLinkRef 描述提取出的双链引用。
type WikiLinkRef struct {
	Target string
	Anchor string
}

// DiffLine 描述逐行 Diff 输出。
type DiffLine struct {
	Type string `json:"type"` // same | add | del
	Text string `json:"text"`
}

// ExtractWikiLinks 提取正文中的 [[WikiLink]]（自动跳过代码块）。
func ExtractWikiLinks(md string) []WikiLinkRef {
	seen := map[string]bool{}
	out := []WikiLinkRef{}
	inCode := false
	for _, line := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}
		for _, m := range reWikiLink.FindAllStringSubmatch(line, -1) {
			target := strings.TrimSpace(m[1])
			if target == "" {
				continue
			}
			key := strings.ToLower(target)
			if seen[key] {
				continue
			}
			seen[key] = true
			anchor := strings.TrimSpace(m[2])
			if anchor == "" {
				anchor = target
			}
			out = append(out, WikiLinkRef{Target: target, Anchor: anchor})
		}
	}
	return out
}

// ExtractMentions 提取评论中的 @username 提及。
func ExtractMentions(body string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, m := range reMention.FindAllStringSubmatch(body, -1) {
		u := strings.ToLower(m[1])
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}

// ComputeLineDiff 使用 LCS 计算紧凑逐行 Diff。
func ComputeLineDiff(oldText, newText string) []DiffLine {
	a := strings.Split(strings.ReplaceAll(oldText, "\r\n", "\n"), "\n")
	b := strings.Split(strings.ReplaceAll(newText, "\r\n", "\n"), "\n")
	m, n := len(a), len(b)
	// 超大文档退化为线性差异保护内存
	if m*n > 250000 {
		out := make([]DiffLine, 0, m+n)
		for _, l := range a {
			out = append(out, DiffLine{Type: "del", Text: l})
		}
		for _, l := range b {
			out = append(out, DiffLine{Type: "add", Text: l})
		}
		return out
	}
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	out := []DiffLine{}
	i, j := 0, 0
	for i < m && j < n {
		if a[i] == b[j] {
			out = append(out, DiffLine{Type: "same", Text: a[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			out = append(out, DiffLine{Type: "del", Text: a[i]})
			i++
		} else {
			out = append(out, DiffLine{Type: "add", Text: b[j]})
			j++
		}
	}
	for i < m {
		out = append(out, DiffLine{Type: "del", Text: a[i]})
		i++
	}
	for j < n {
		out = append(out, DiffLine{Type: "add", Text: b[j]})
		j++
	}
	return out
}

// Service 聚合双链、版本快照/Diff、PR 评论与 Frontmatter Database 查询。
type Service struct {
	rt     *runtime.Runtime
	spaces *space.Service
	docs   *doc.Service
}

func NewService(rt *runtime.Runtime, spaces *space.Service, docs *doc.Service) *Service {
	return &Service{rt: rt, spaces: spaces, docs: docs}
}

// RevisionView 版本快照元信息。
type RevisionView struct {
	ID         uuid.UUID `json:"id"`
	DocumentID uuid.UUID `json:"document_id"`
	VersionNo  int32     `json:"version_no"`
	Title      string    `json:"title"`
	ChangeNote *string   `json:"change_note"`
	CreatedBy  uuid.UUID `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
}

// BacklinkView 反向链接项。
type BacklinkView struct {
	SourceDocID uuid.UUID `json:"source_doc_id"`
	Title       string    `json:"title"`
	Slug        string    `json:"slug"`
	AnchorText  string    `json:"anchor_text"`
}

// CommentView PR 风格划词评审评论。
type CommentView struct {
	ID              uuid.UUID  `json:"id"`
	DocumentID      uuid.UUID  `json:"document_id"`
	ParentCommentID *uuid.UUID `json:"parent_comment_id"`
	AuthorID        uuid.UUID  `json:"author_id"`
	QuoteText       *string    `json:"quote_text"`
	BodyMd          string     `json:"body_md"`
	ResolvedAt      *time.Time `json:"resolved_at"`
	CreatedAt       time.Time  `json:"created_at"`
}

// DatabaseRow Frontmatter 表格/看板视图行。
type DatabaseRow struct {
	ID          uuid.UUID       `json:"id"`
	Title       string          `json:"title"`
	Slug        string          `json:"slug"`
	DocType     string          `json:"doc_type"`
	Status      string          `json:"status"`
	Tags        []string        `json:"tags"`
	Frontmatter json.RawMessage `json:"frontmatter"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// SyncDocLinks 增量同步文档双链（按同空间 slug 或 title 精确匹配）。
func (s *Service) SyncDocLinks(ctx context.Context, actor space.Actor, docID uuid.UUID) (int, error) {
	d, err := s.docs.Get(ctx, actor, docID)
	if err != nil {
		return 0, err
	}
	refs := ExtractWikiLinks(d.ContentMd)
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM document_links WHERE source_doc_id = $1`, docID); err != nil {
		return 0, err
	}
	linked := 0
	for _, ref := range refs {
		var targetID uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT id FROM documents
			WHERE space_id = $1 AND deleted_at IS NULL AND id <> $2
			  AND (lower(slug) = lower($3) OR lower(title) = lower($3))
			LIMIT 1
		`, d.SpaceID, docID, ref.Target).Scan(&targetID)
		if err != nil {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO document_links (source_doc_id, target_doc_id, anchor_text)
			VALUES ($1, $2, $3)
			ON CONFLICT (source_doc_id, target_doc_id) DO UPDATE SET anchor_text = EXCLUDED.anchor_text
		`, docID, targetID, ref.Anchor); err == nil {
			linked++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return linked, nil
}

func (s *Service) ListBacklinks(ctx context.Context, actor space.Actor, docID uuid.UUID) ([]BacklinkView, error) {
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return nil, err
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT l.source_doc_id, d.title, d.slug, COALESCE(l.anchor_text, '')
		FROM document_links l
		JOIN documents d ON d.id = l.source_doc_id
		WHERE l.target_doc_id = $1 AND d.deleted_at IS NULL
		ORDER BY d.updated_at DESC
	`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BacklinkView{}
	for rows.Next() {
		var v BacklinkView
		if err := rows.Scan(&v.SourceDocID, &v.Title, &v.Slug, &v.AnchorText); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Service) SaveRevision(ctx context.Context, actor space.Actor, docID uuid.UUID, note string) (RevisionView, error) {
	d, err := s.docs.Get(ctx, actor, docID)
	if err != nil {
		return RevisionView{}, err
	}
	var nextVer int32
	_ = s.rt.Pool().QueryRow(ctx, `SELECT COALESCE(MAX(version_no), 0) + 1 FROM document_revisions WHERE document_id = $1`, docID).Scan(&nextVer)
	var notePtr *string
	if t := strings.TrimSpace(note); t != "" {
		notePtr = &t
	}
	var rv RevisionView
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO document_revisions (document_id, version_no, title, content_md, frontmatter, change_note, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, document_id, version_no, title, change_note, created_by, created_at
	`, docID, nextVer, d.Title, d.ContentMd, d.Frontmatter, notePtr, actor.ID).Scan(
		&rv.ID, &rv.DocumentID, &rv.VersionNo, &rv.Title, &rv.ChangeNote, &rv.CreatedBy, &rv.CreatedAt,
	)
	return rv, err
}

func (s *Service) ListRevisions(ctx context.Context, actor space.Actor, docID uuid.UUID) ([]RevisionView, error) {
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return nil, err
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, document_id, version_no, title, change_note, created_by, created_at
		FROM document_revisions WHERE document_id = $1 ORDER BY version_no DESC LIMIT 50
	`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RevisionView{}
	for rows.Next() {
		var r RevisionView
		if err := rows.Scan(&r.ID, &r.DocumentID, &r.VersionNo, &r.Title, &r.ChangeNote, &r.CreatedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) DiffRevision(ctx context.Context, actor space.Actor, docID, revID uuid.UUID) ([]DiffLine, error) {
	d, err := s.docs.Get(ctx, actor, docID)
	if err != nil {
		return nil, err
	}
	var oldMD string
	if err := s.rt.Pool().QueryRow(ctx, `SELECT content_md FROM document_revisions WHERE id = $1 AND document_id = $2`, revID, docID).Scan(&oldMD); err != nil {
		return nil, ErrNotFound
	}
	return ComputeLineDiff(oldMD, d.ContentMd), nil
}

func (s *Service) RollbackRevision(ctx context.Context, actor space.Actor, docID, revID uuid.UUID) (doc.Document, error) {
	var title, content string
	var fm json.RawMessage
	if err := s.rt.Pool().QueryRow(ctx, `SELECT title, content_md, frontmatter FROM document_revisions WHERE id = $1 AND document_id = $2`, revID, docID).Scan(&title, &content, &fm); err != nil {
		return doc.Document{}, ErrNotFound
	}
	return s.docs.Update(ctx, actor, docID, doc.UpdateInput{
		Title:       &title,
		ContentMd:   &content,
		Frontmatter: fm,
	})
}

func (s *Service) ListComments(ctx context.Context, actor space.Actor, docID uuid.UUID) ([]CommentView, error) {
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return nil, err
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, document_id, parent_comment_id, author_id, quote_text, body_md, resolved_at, created_at
		FROM document_comments WHERE document_id = $1 ORDER BY created_at ASC
	`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CommentView{}
	for rows.Next() {
		var c CommentView
		if err := rows.Scan(&c.ID, &c.DocumentID, &c.ParentCommentID, &c.AuthorID, &c.QuoteText, &c.BodyMd, &c.ResolvedAt, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) CreateComment(ctx context.Context, actor space.Actor, docID uuid.UUID, parentID *uuid.UUID, quote, body string) (CommentView, error) {
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return CommentView{}, err
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return CommentView{}, ErrInvalid
	}
	mentionedIDs := []uuid.UUID{}
	for _, uname := range ExtractMentions(trimmed) {
		var uid uuid.UUID
		if err := s.rt.Pool().QueryRow(ctx, `SELECT id FROM users WHERE lower(username) = $1`, uname).Scan(&uid); err == nil {
			mentionedIDs = append(mentionedIDs, uid)
		}
	}
	var qPtr *string
	if q := strings.TrimSpace(quote); q != "" {
		qPtr = &q
	}
	var c CommentView
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO document_comments (document_id, parent_comment_id, author_id, quote_text, body_md, mentioned_users)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, document_id, parent_comment_id, author_id, quote_text, body_md, resolved_at, created_at
	`, docID, parentID, actor.ID, qPtr, trimmed, mentionedIDs).Scan(
		&c.ID, &c.DocumentID, &c.ParentCommentID, &c.AuthorID, &c.QuoteText, &c.BodyMd, &c.ResolvedAt, &c.CreatedAt,
	)
	return c, err
}

func (s *Service) ResolveComment(ctx context.Context, actor space.Actor, commentID uuid.UUID) error {
	var docID uuid.UUID
	if err := s.rt.Pool().QueryRow(ctx, `SELECT document_id FROM document_comments WHERE id = $1`, commentID).Scan(&docID); err != nil {
		return ErrNotFound
	}
	if _, err := s.docs.Get(ctx, actor, docID); err != nil {
		return ErrNotFound
	}
	_, err := s.rt.Pool().Exec(ctx, `UPDATE document_comments SET resolved_by = $2, resolved_at = now() WHERE id = $1`, commentID, actor.ID)
	return err
}

func (s *Service) DatabaseQuery(ctx context.Context, actor space.Actor, spaceID uuid.UUID, docType, status, tag, fmFilterJSON string) ([]DatabaseRow, error) {
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, ErrNotFound
	}
	args := []any{spaceID}
	where := []string{"space_id = $1", "deleted_at IS NULL", "is_folder = false"}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if docType != "" {
		where = append(where, "doc_type = "+addArg(docType))
	}
	if status != "" {
		where = append(where, "status = "+addArg(status))
	}
	if tag != "" {
		where = append(where, addArg(tag)+" = ANY(tags)")
	}
	if strings.TrimSpace(fmFilterJSON) != "" && json.Valid([]byte(fmFilterJSON)) {
		where = append(where, "frontmatter @> "+addArg(fmFilterJSON)+"::jsonb")
	}
	sql := `SELECT id, title, slug, doc_type, status, tags, frontmatter, updated_at FROM documents WHERE ` +
		strings.Join(where, " AND ") + ` ORDER BY updated_at DESC LIMIT 200`
	rows, err := s.rt.Pool().Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DatabaseRow{}
	for rows.Next() {
		var r DatabaseRow
		if err := rows.Scan(&r.ID, &r.Title, &r.Slug, &r.DocType, &r.Status, &r.Tags, &r.Frontmatter, &r.UpdatedAt); err != nil {
			return nil, err
		}
		if r.Tags == nil {
			r.Tags = []string{}
		}
		if len(r.Frontmatter) == 0 {
			r.Frontmatter = json.RawMessage(`{}`)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Handler 暴露双链、版本、评审与 Database View 接口。
type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

func (h *Handler) SyncLinks(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	n, err := h.svc.SyncDocLinks(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"linked_count": n})
}

func (h *Handler) Backlinks(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	items, err := h.svc.ListBacklinks(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) CreateRevision(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	var in struct{ Note string `json:"note"` }
	_ = json.NewDecoder(r.Body).Decode(&in)
	rv, err := h.svc.SaveRevision(r.Context(), actorFrom(r), id, in.Note)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, rv)
}

func (h *Handler) ListRevisions(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	items, err := h.svc.ListRevisions(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) DiffRevision(w http.ResponseWriter, r *http.Request) {
	docID, err := uuid.Parse(chi.URLParam(r, "id"))
	revID, err2 := uuid.Parse(chi.URLParam(r, "revId"))
	if err != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	diff, err := h.svc.DiffRevision(r.Context(), actorFrom(r), docID, revID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, diff)
}

func (h *Handler) RollbackRevision(w http.ResponseWriter, r *http.Request) {
	docID, err := uuid.Parse(chi.URLParam(r, "id"))
	revID, err2 := uuid.Parse(chi.URLParam(r, "revId"))
	if err != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	d, err := h.svc.RollbackRevision(r.Context(), actorFrom(r), docID, revID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, d)
}

func (h *Handler) ListComments(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	items, err := h.svc.ListComments(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) CreateComment(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	var in struct {
		ParentCommentID *uuid.UUID `json:"parent_comment_id"`
		QuoteText       string     `json:"quote_text"`
		BodyMd          string     `json:"body_md"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	c, err := h.svc.CreateComment(r.Context(), actorFrom(r), id, in.ParentCommentID, in.QuoteText, in.BodyMd)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, c)
}

func (h *Handler) ResolveComment(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "评论标识无效")
		return
	}
	if err := h.svc.ResolveComment(r.Context(), actorFrom(r), id); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) DatabaseQuery(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	q := r.URL.Query()
	items, err := h.svc.DatabaseQuery(r.Context(), actorFrom(r), spaceID, q.Get("doc_type"), q.Get("status"), q.Get("tag"), q.Get("frontmatter"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, doc.ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "资源不存在或无权访问")
	case errors.Is(err, ErrForbidden), errors.Is(err, doc.ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权执行该操作")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请求参数无效")
	default:
		slog.Error("collab error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
