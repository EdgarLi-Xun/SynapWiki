package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	ErrNotFound = errors.New("inbox item not found")
	ErrInvalid  = errors.New("invalid inbox item")
)

// Item 表示一条闪念记录。
type Item struct {
	ID            uuid.UUID       `json:"id"`
	ContentMd     string          `json:"content_md"`
	Tags          []string        `json:"tags"`
	Attachments   json.RawMessage `json:"attachments"`
	OCRText       *string         `json:"ocr_text"`
	ArchivedDocID *uuid.UUID      `json:"archived_doc_id"`
	ArchivedAt    *time.Time      `json:"archived_at"`
	CreatedAt     time.Time       `json:"created_at"`
}

// Service 管理个人闪念收集箱（严格按 user_id 隔离）。
type Service struct {
	rt     *runtime.Runtime
	docs   *doc.Service
	models *modelcfg.Service
	llmCli *llm.Client
}

// NewService 创建闪念服务。
func NewService(rt *runtime.Runtime, docs *doc.Service, models *modelcfg.Service) *Service {
	return &Service{rt: rt, docs: docs, models: models, llmCli: llm.NewClient(45 * time.Second)}
}

// List 查询当前用户闪念。
func (s *Service) List(ctx context.Context, userID uuid.UUID, tag string, includeArchived bool) ([]Item, error) {
	query := `
		SELECT id, content_md, tags, attachments, ocr_text, archived_doc_id, archived_at, created_at
		FROM inbox_items
		WHERE user_id = $1
	`
	args := []any{userID}
	if !includeArchived {
		query += ` AND archived_at IS NULL`
	}
	if trimmed := strings.TrimSpace(tag); trimmed != "" {
		args = append(args, trimmed)
		query += ` AND $2 = ANY(tags)`
	}
	query += ` ORDER BY created_at DESC LIMIT 200`

	rows, err := s.rt.Pool().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Create 新增一条闪念。
func (s *Service) Create(ctx context.Context, userID uuid.UUID, contentMd string, tags []string, ocrText string) (Item, error) {
	content := strings.TrimSpace(contentMd)
	if content == "" {
		return Item{}, ErrInvalid
	}
	cleanTags := normalizeTags(tags)
	var ocrPtr *string
	if t := strings.TrimSpace(ocrText); t != "" {
		ocrPtr = &t
	}
	row := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO inbox_items (user_id, content_md, tags, ocr_text)
		VALUES ($1, $2, $3, $4)
		RETURNING id, content_md, tags, attachments, ocr_text, archived_doc_id, archived_at, created_at
	`, userID, content, cleanTags, ocrPtr)
	return scanItem(row)
}

// Update 更新本人闪念正文或标签。
func (s *Service) Update(ctx context.Context, userID, id uuid.UUID, contentMd *string, tags []string) (Item, error) {
	var cur Item
	row := s.rt.Pool().QueryRow(ctx, `
		SELECT id, content_md, tags, attachments, ocr_text, archived_doc_id, archived_at, created_at
		FROM inbox_items WHERE id = $1 AND user_id = $2
	`, id, userID)
	cur, err := scanItem(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	if err != nil {
		return Item{}, err
	}
	content := cur.ContentMd
	if contentMd != nil {
		trimmed := strings.TrimSpace(*contentMd)
		if trimmed == "" {
			return Item{}, ErrInvalid
		}
		content = trimmed
	}
	nextTags := cur.Tags
	if tags != nil {
		nextTags = normalizeTags(tags)
	}
	row2 := s.rt.Pool().QueryRow(ctx, `
		UPDATE inbox_items SET content_md = $3, tags = $4
		WHERE id = $1 AND user_id = $2
		RETURNING id, content_md, tags, attachments, ocr_text, archived_doc_id, archived_at, created_at
	`, id, userID, content, nextTags)
	return scanItem(row2)
}

// Delete 删除本人闪念。
func (s *Service) Delete(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM inbox_items WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ClusterToDoc 将多条本人闪念合并（若配置了默认 Chat 模型则自动聚类整理）并归档为目标空间文档草稿。
func (s *Service) ClusterToDoc(ctx context.Context, actor space.Actor, spaceID uuid.UUID, itemIDs []uuid.UUID, title, docType string, useAI bool) (doc.Document, error) {
	if len(itemIDs) == 0 {
		return doc.Document{}, ErrInvalid
	}
	if docType == "" {
		docType = "faq"
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, content_md, tags, attachments, ocr_text, archived_doc_id, archived_at, created_at
		FROM inbox_items
		WHERE user_id = $1 AND id = ANY($2::uuid[])
		ORDER BY created_at ASC
	`, actor.ID, itemIDs)
	if err != nil {
		return doc.Document{}, err
	}
	defer rows.Close()

	selected := []Item{}
	tagSet := map[string]bool{}
	var merged strings.Builder
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return doc.Document{}, err
		}
		selected = append(selected, it)
		for _, t := range it.Tags {
			tagSet[t] = true
		}
		merged.WriteString("- " + it.ContentMd + "\n")
		if it.OCRText != nil && *it.OCRText != "" {
			merged.WriteString("  - OCR: " + *it.OCRText + "\n")
		}
	}
	if len(selected) == 0 {
		return doc.Document{}, ErrNotFound
	}
	docTitle := strings.TrimSpace(title)
	if docTitle == "" {
		docTitle = "闪念归档 " + time.Now().Format("2006-01-02")
	}

	body := "# " + docTitle + "\n\n## 原始记录汇总\n\n" + merged.String()
	if useAI && s.models != nil {
		if chatModel, ok, mErr := s.models.DefaultChat(ctx); mErr == nil && ok {
			msgs := []llm.Message{
				{Role: "system", Content: "你是技术文档整理助手。请将用户的零散排错闪念整理成结构化 Markdown 文档（背景/现象/排查步骤/结论与待办），保留命令、错误码与链接。"},
				{Role: "user", Content: merged.String()},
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

	created, err := s.docs.Create(ctx, actor, spaceID, doc.CreateInput{
		IsFolder:  false,
		Title:     docTitle,
		DocType:   docType,
		ContentMd: body,
	})
	if err != nil {
		return doc.Document{}, err
	}
	ids := make([]uuid.UUID, len(selected))
	for i, it := range selected {
		ids[i] = it.ID
	}
	_, _ = s.rt.Pool().Exec(ctx, `
		UPDATE inbox_items SET archived_doc_id = $3, archived_at = now()
		WHERE user_id = $1 AND id = ANY($2::uuid[])
	`, actor.ID, ids, created.ID)
	return created, nil
}

func normalizeTags(raw []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range raw {
		s := strings.TrimSpace(strings.TrimPrefix(t, "#"))
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

type scanner interface {
	Scan(dest ...any) error
}

func scanItem(row scanner) (Item, error) {
	var it Item
	err := row.Scan(&it.ID, &it.ContentMd, &it.Tags, &it.Attachments, &it.OCRText, &it.ArchivedDocID, &it.ArchivedAt, &it.CreatedAt)
	if err != nil {
		return Item{}, err
	}
	if it.Tags == nil {
		it.Tags = []string{}
	}
	if len(it.Attachments) == 0 {
		it.Attachments = json.RawMessage(`[]`)
	}
	return it, nil
}

// Handler 暴露闪念收集箱 HTTP 接口。
type Handler struct {
	svc      *Service
	autoSync func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID)
}

// NewHandler 创建处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// SetAutoSync 注入闪念更新后自动推送到已绑定团队目标的回调。
func (h *Handler) SetAutoSync(fn func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID)) {
	h.autoSync = fn
}

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	includeArchived := r.URL.Query().Get("archived") == "true"
	items, err := h.svc.List(r.Context(), user.ID, r.URL.Query().Get("tag"), includeArchived)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ContentMd string   `json:"content_md"`
		Tags      []string `json:"tags"`
		OCRText   string   `json:"ocr_text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	item, err := h.svc.Create(r.Context(), user.ID, in.ContentMd, in.Tags, in.OCRText)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, item)
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "闪念标识无效")
		return
	}
	var in struct {
		ContentMd *string  `json:"content_md"`
		Tags      []string `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	item, err := h.svc.Update(r.Context(), user.ID, id, in.ContentMd, in.Tags)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if h.autoSync != nil {
		h.autoSync(r.Context(), space.Actor{ID: user.ID, GlobalRole: user.Role}, "inbox", item.ID)
	}
	httpx.Data(w, http.StatusOK, item)
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "闪念标识无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	if err := h.svc.Delete(r.Context(), user.ID, id); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) Cluster(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SpaceID uuid.UUID   `json:"space_id"`
		ItemIDs []uuid.UUID `json:"item_ids"`
		Title   string      `json:"title"`
		DocType string      `json:"doc_type"`
		UseAI   bool        `json:"use_ai"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	d, err := h.svc.ClusterToDoc(r.Context(), actorFrom(r), in.SpaceID, in.ItemIDs, in.Title, in.DocType, in.UseAI)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, d)
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, doc.ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "闪念或空间不存在")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "内容不能为空或参数无效")
	case errors.Is(err, doc.ErrForbidden), errors.Is(err, space.ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权写入目标空间")
	default:
		slog.Error("inbox error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
