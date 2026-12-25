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
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	ErrNotFound  = errors.New("doc request not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid request")
)

// RequestView 表示单条「求补档」协同条目。
type RequestView struct {
	ID            uuid.UUID   `json:"id"`
	SpaceID       uuid.UUID   `json:"space_id"`
	Title         string      `json:"title"`
	Description   *string     `json:"description"`
	RequesterID   uuid.UUID   `json:"requester_id"`
	AssigneeID    *uuid.UUID  `json:"assignee_id"`
	Status        string      `json:"status"`
	UpvoteUserIDs []uuid.UUID `json:"upvote_user_ids"`
	UpvoteCount   int         `json:"upvote_count"`
	ResolvedDocID *uuid.UUID  `json:"resolved_doc_id"`
	CreatedAt     time.Time   `json:"created_at"`
	UpdatedAt     time.Time   `json:"updated_at"`
}

// TagCount 标签热度项。
type TagCount struct {
	Tag   string `json:"tag"`
	Count int64  `json:"count"`
}

// SpaceInsights 团队知识洞察聚合。
type SpaceInsights struct {
	DocCount         int64      `json:"doc_count"`
	StaleDocCount    int64      `json:"stale_doc_count"`
	OpenRequestCount int64      `json:"open_request_count"`
	NoAnswerCount    int64      `json:"no_answer_count"`
	DownvoteCount    int64      `json:"downvote_count"`
	TopTags          []TagCount `json:"top_tags"`
	TopTerms         []TagCount `json:"top_terms"`
}

var (
	reHotTerm  = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_.-]{2,31}|[\p{Han}]{2,8}`)
	hotStopset = map[string]bool{
		"the": true, "and": true, "for": true, "with": true, "from": true,
		"this": true, "that": true, "what": true, "how": true, "error": true,
		"怎么": true, "如何": true, "为什么": true, "什么": true, "请问": true, "一下": true, "报错": true,
	}
)

// extractHotTerms 从未命中或点踩的问题文本中提取高频报错/技术热词。
func extractHotTerms(texts []string, limit int) []TagCount {
	counts := map[string]int64{}
	for _, raw := range texts {
		for _, tok := range reHotTerm.FindAllString(raw, -1) {
			norm := strings.Trim(tok, ".-_")
			key := strings.ToLower(norm)
			if len([]rune(norm)) < 2 || hotStopset[key] {
				continue
			}
			counts[norm]++
		}
	}
	out := make([]TagCount, 0, len(counts))
	for k, v := range counts {
		out = append(out, TagCount{Tag: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Tag < out[j].Tag
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ToggleUpvote 纯逻辑切换点赞用户列表。
func ToggleUpvote(list []uuid.UUID, userID uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(list)+1)
	found := false
	for _, id := range list {
		if id == userID {
			found = true
			continue
		}
		out = append(out, id)
	}
	if !found {
		out = append(out, userID)
	}
	return out
}

// Service 管理 doc_requests 与空间知识洞察。
type Service struct {
	rt     *runtime.Runtime
	spaces *space.Service
}

func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	return &Service{rt: rt, spaces: spaces}
}

func (s *Service) List(ctx context.Context, actor space.Actor, spaceID uuid.UUID) ([]RequestView, error) {
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, ErrNotFound
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, space_id, title, description, requester_id, assignee_id, status,
		       upvote_user_ids, resolved_doc_id, created_at, updated_at
		FROM doc_requests WHERE space_id = $1 ORDER BY array_length(upvote_user_ids, 1) DESC NULLS LAST, created_at DESC LIMIT 100
	`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RequestView{}
	for rows.Next() {
		v, err := scanReq(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, title, description string) (RequestView, error) {
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return RequestView{}, ErrNotFound
	}
	t := strings.TrimSpace(title)
	if t == "" {
		return RequestView{}, ErrInvalid
	}
	var desc *string
	if d := strings.TrimSpace(description); d != "" {
		desc = &d
	}
	row := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO doc_requests (space_id, title, description, requester_id, upvote_user_ids)
		VALUES ($1, $2, $3, $4, ARRAY[$4]::uuid[])
		RETURNING id, space_id, title, description, requester_id, assignee_id, status,
		          upvote_user_ids, resolved_doc_id, created_at, updated_at
	`, spaceID, t, desc, actor.ID)
	return scanReq(row)
}

func (s *Service) ToggleUpvote(ctx context.Context, actor space.Actor, reqID uuid.UUID) (RequestView, error) {
	spaceID, err := s.lookupReadableSpace(ctx, actor, reqID)
	if err != nil {
		return RequestView{}, err
	}
	_ = spaceID
	var cur []uuid.UUID
	if err := s.rt.Pool().QueryRow(ctx, `SELECT upvote_user_ids FROM doc_requests WHERE id = $1`, reqID).Scan(&cur); err != nil {
		return RequestView{}, ErrNotFound
	}
	next := ToggleUpvote(cur, actor.ID)
	row := s.rt.Pool().QueryRow(ctx, `
		UPDATE doc_requests SET upvote_user_ids = $2, updated_at = now() WHERE id = $1
		RETURNING id, space_id, title, description, requester_id, assignee_id, status,
		          upvote_user_ids, resolved_doc_id, created_at, updated_at
	`, reqID, next)
	return scanReq(row)
}

func (s *Service) Claim(ctx context.Context, actor space.Actor, reqID uuid.UUID) (RequestView, error) {
	if _, err := s.lookupWritableSpace(ctx, actor, reqID); err != nil {
		return RequestView{}, err
	}
	row := s.rt.Pool().QueryRow(ctx, `
		UPDATE doc_requests SET assignee_id = $2, status = 'claimed', updated_at = now() WHERE id = $1
		RETURNING id, space_id, title, description, requester_id, assignee_id, status,
		          upvote_user_ids, resolved_doc_id, created_at, updated_at
	`, reqID, actor.ID)
	return scanReq(row)
}

func (s *Service) Resolve(ctx context.Context, actor space.Actor, reqID uuid.UUID, resolvedDocID *uuid.UUID) (RequestView, error) {
	if _, err := s.lookupWritableSpace(ctx, actor, reqID); err != nil {
		return RequestView{}, err
	}
	row := s.rt.Pool().QueryRow(ctx, `
		UPDATE doc_requests SET resolved_doc_id = $2, status = 'resolved', updated_at = now() WHERE id = $1
		RETURNING id, space_id, title, description, requester_id, assignee_id, status,
		          upvote_user_ids, resolved_doc_id, created_at, updated_at
	`, reqID, resolvedDocID)
	return scanReq(row)
}

func (s *Service) Insights(ctx context.Context, actor space.Actor, spaceID uuid.UUID) (SpaceInsights, error) {
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return SpaceInsights{}, ErrNotFound
	}
	ins := SpaceInsights{TopTags: []TagCount{}, TopTerms: []TagCount{}}
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE deleted_at IS NULL AND is_folder = false),
		       COUNT(*) FILTER (WHERE deleted_at IS NULL AND is_folder = false AND (status = 'deprecated' OR (next_review_at IS NOT NULL AND next_review_at < now())))
		FROM documents WHERE space_id = $1
	`, spaceID).Scan(&ins.DocCount, &ins.StaleDocCount)
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FROM doc_requests WHERE space_id = $1 AND status IN ('open', 'claimed')
	`, spaceID).Scan(&ins.OpenRequestCount)
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE m.is_no_answer = true),
		       COUNT(*) FILTER (WHERE m.feedback = 'down')
		FROM qa_messages m JOIN qa_conversations c ON c.id = m.conversation_id
		WHERE m.role = 'assistant' AND c.user_id = $1
	`, actor.ID).Scan(&ins.NoAnswerCount, &ins.DownvoteCount)

	rows, err := s.rt.Pool().Query(ctx, `
		SELECT t.tag, COUNT(*) AS cnt
		FROM documents d, unnest(d.tags) AS t(tag)
		WHERE d.space_id = $1 AND d.deleted_at IS NULL
		GROUP BY t.tag
		ORDER BY cnt DESC
		LIMIT 10
	`, spaceID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var tc TagCount
			if err := rows.Scan(&tc.Tag, &tc.Count); err == nil {
				ins.TopTags = append(ins.TopTags, tc)
			}
		}
	}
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
		defer qRows.Close()
		texts := []string{}
		for qRows.Next() {
			var content string
			if err := qRows.Scan(&content); err == nil {
				texts = append(texts, content)
			}
		}
		ins.TopTerms = extractHotTerms(texts, 12)
	}
	return ins, nil
}

func (s *Service) lookupReadableSpace(ctx context.Context, actor space.Actor, reqID uuid.UUID) (uuid.UUID, error) {
	var spaceID uuid.UUID
	if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM doc_requests WHERE id = $1`, reqID).Scan(&spaceID); err != nil {
		return uuid.Nil, ErrNotFound
	}
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return uuid.Nil, ErrNotFound
	}
	return spaceID, nil
}

func (s *Service) lookupWritableSpace(ctx context.Context, actor space.Actor, reqID uuid.UUID) (uuid.UUID, error) {
	spaceID, err := s.lookupReadableSpace(ctx, actor, reqID)
	if err != nil {
		return uuid.Nil, err
	}
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return uuid.Nil, ErrNotFound
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return uuid.Nil, ErrForbidden
	}
	return spaceID, nil
}

type scanner interface{ Scan(dest ...any) error }

func scanReq(row scanner) (RequestView, error) {
	var v RequestView
	err := row.Scan(
		&v.ID, &v.SpaceID, &v.Title, &v.Description, &v.RequesterID, &v.AssigneeID, &v.Status,
		&v.UpvoteUserIDs, &v.ResolvedDocID, &v.CreatedAt, &v.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return RequestView{}, ErrNotFound
	}
	if v.UpvoteUserIDs == nil {
		v.UpvoteUserIDs = []uuid.UUID{}
	}
	v.UpvoteCount = len(v.UpvoteUserIDs)
	return v, err
}

// Handler 暴露求补档与知识洞察 HTTP 接口。
type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	items, err := h.svc.List(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	var in struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	v, err := h.svc.Create(r.Context(), actorFrom(r), spaceID, in.Title, in.Description)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, v)
}

func (h *Handler) Upvote(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "请求标识无效")
		return
	}
	v, err := h.svc.ToggleUpvote(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, v)
}

func (h *Handler) Claim(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "请求标识无效")
		return
	}
	v, err := h.svc.Claim(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, v)
}

func (h *Handler) Resolve(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "请求标识无效")
		return
	}
	var in struct {
		ResolvedDocID *uuid.UUID `json:"resolved_doc_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	v, err := h.svc.Resolve(r.Context(), actorFrom(r), id, in.ResolvedDocID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, v)
}

func (h *Handler) Insights(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	ins, err := h.svc.Insights(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, ins)
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "求补档条目或空间不存在")
	case errors.Is(err, ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权执行该操作")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "标题不能为空")
	default:
		slog.Error("docrequest error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
