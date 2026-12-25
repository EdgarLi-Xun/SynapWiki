package snippet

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
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	ErrNotFound  = errors.New("snippet not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid snippet")
	reVarToken   = regexp.MustCompile(`\{\{([a-zA-Z0-9_]+)(?::([^}]*))?\}\}`)
)

// Variable 描述命令模板中解析出的占位符变量。
type Variable struct {
	Name    string `json:"name"`
	Default string `json:"default"`
}

// Snippet 表示一条带参命令/代码片段。
type Snippet struct {
	ID              uuid.UUID  `json:"id"`
	SpaceID         uuid.UUID  `json:"space_id"`
	OwnerID         uuid.UUID  `json:"owner_id"`
	Title           string     `json:"title"`
	Description     *string    `json:"description"`
	Language        string     `json:"language"`
	Category        *string    `json:"category"`
	CommandTemplate string     `json:"command_template"`
	Variables       []Variable `json:"variables_schema"`
	Tags            []string   `json:"tags"`
	UseCount        int32      `json:"use_count"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// ExtractVariables 解析 {{name:default}} 占位符（保持首次出现顺序）。
func ExtractVariables(tmpl string) []Variable {
	matches := reVarToken.FindAllStringSubmatch(tmpl, -1)
	seen := map[string]bool{}
	out := []Variable{}
	for _, m := range matches {
		name := m[1]
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, Variable{Name: name, Default: m[2]})
	}
	return out
}

// Service 管理 code_snippets 并严格遵守空间可见性隔离。
type Service struct {
	rt     *runtime.Runtime
	spaces *space.Service
}

// NewService 创建代码片段服务。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	return &Service{rt: rt, spaces: spaces}
}

// List 查询当前用户有权限访问的代码片段。
func (s *Service) List(ctx context.Context, actor space.Actor, spaceID *uuid.UUID, queryText, category, language string) ([]Snippet, error) {
	args := []any{actor.ID}
	where := []string{"1=1"}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if spaceID != nil {
		where = append(where, "cs.space_id = "+addArg(*spaceID))
	}
	if q := strings.TrimSpace(queryText); q != "" {
		p := addArg("%" + q + "%")
		where = append(where, fmt.Sprintf("(cs.title ILIKE %s OR COALESCE(cs.description,'') ILIKE %s OR cs.command_template ILIKE %s)", p, p, p))
	}
	if c := strings.TrimSpace(category); c != "" {
		where = append(where, "cs.category = "+addArg(c))
	}
	if l := strings.TrimSpace(language); l != "" {
		where = append(where, "cs.language = "+addArg(l))
	}

	sql := fmt.Sprintf(`
		WITH accessible_spaces AS (
			SELECT sp.id
			FROM spaces sp
			LEFT JOIN space_members sm ON sm.space_id = sp.id AND sm.user_id = $1
			WHERE (sp.space_type = 'personal' AND sp.owner_id = $1)
			   OR (sp.space_type = 'team' AND (sm.user_id IS NOT NULL OR sp.visibility IN ('internal', 'public')))
		)
		SELECT cs.id, cs.space_id, cs.owner_id, cs.title, cs.description, cs.language,
		       cs.category, cs.command_template, cs.variables_schema, cs.tags, cs.use_count,
		       cs.created_at, cs.updated_at
		FROM code_snippets cs
		JOIN accessible_spaces a ON a.id = cs.space_id
		WHERE %s
		ORDER BY cs.use_count DESC, cs.updated_at DESC
		LIMIT 200
	`, strings.Join(where, " AND "))

	rows, err := s.rt.Pool().Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Snippet{}
	for rows.Next() {
		item, err := scanSnippet(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Create 新增命令/代码片段。
func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, title, description, language, category, commandTemplate string, tags []string) (Snippet, error) {
	t := strings.TrimSpace(title)
	cmd := strings.TrimSpace(commandTemplate)
	if t == "" || cmd == "" {
		return Snippet{}, ErrInvalid
	}
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return Snippet{}, ErrNotFound
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return Snippet{}, ErrForbidden
	}
	if strings.TrimSpace(language) == "" {
		language = "bash"
	}
	vars := ExtractVariables(cmd)
	rawVars, _ := json.Marshal(vars)
	row := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO code_snippets (space_id, owner_id, title, description, language, category, command_template, variables_schema, tags)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, space_id, owner_id, title, description, language, category, command_template, variables_schema, tags, use_count, created_at, updated_at
	`, spaceID, actor.ID, t, nullable(description), strings.TrimSpace(language), nullable(category), cmd, rawVars, nonNil(tags))
	return scanSnippet(row)
}

// Delete 删除有写权限空间内的片段。
func (s *Service) Delete(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	var spaceID uuid.UUID
	err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM code_snippets WHERE id = $1`, id).Scan(&spaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return ErrNotFound
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return ErrForbidden
	}
	_, err = s.rt.Pool().Exec(ctx, `DELETE FROM code_snippets WHERE id = $1`, id)
	return err
}

// IncrementUse 增加复制使用次数（校验可读权限）。
func (s *Service) IncrementUse(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	var spaceID uuid.UUID
	if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM code_snippets WHERE id = $1`, id).Scan(&spaceID); err != nil {
		return ErrNotFound
	}
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return ErrNotFound
	}
	_, err := s.rt.Pool().Exec(ctx, `UPDATE code_snippets SET use_count = use_count + 1, updated_at = now() WHERE id = $1`, id)
	return err
}

func nullable(s string) *string {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return &t
}

func nonNil(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

type scanner interface{ Scan(dest ...any) error }

func scanSnippet(row scanner) (Snippet, error) {
	var sn Snippet
	var rawVars []byte
	err := row.Scan(
		&sn.ID, &sn.SpaceID, &sn.OwnerID, &sn.Title, &sn.Description, &sn.Language,
		&sn.Category, &sn.CommandTemplate, &rawVars, &sn.Tags, &sn.UseCount, &sn.CreatedAt, &sn.UpdatedAt,
	)
	if err != nil {
		return Snippet{}, err
	}
	sn.Variables = []Variable{}
	if len(rawVars) > 0 {
		_ = json.Unmarshal(rawVars, &sn.Variables)
	}
	if sn.Tags == nil {
		sn.Tags = []string{}
	}
	return sn, nil
}

// Handler 暴露代码片段库 HTTP 接口。
type Handler struct{ svc *Service }

// NewHandler 创建处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	var spaceID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("space_id")); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
			return
		}
		spaceID = &parsed
	}
	q := r.URL.Query()
	items, err := h.svc.List(r.Context(), actorFrom(r), spaceID, q.Get("q"), q.Get("category"), q.Get("language"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SpaceID         uuid.UUID `json:"space_id"`
		Title           string    `json:"title"`
		Description     string    `json:"description"`
		Language        string    `json:"language"`
		Category        string    `json:"category"`
		CommandTemplate string    `json:"command_template"`
		Tags            []string  `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	sn, err := h.svc.Create(r.Context(), actorFrom(r), in.SpaceID, in.Title, in.Description, in.Language, in.Category, in.CommandTemplate, in.Tags)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, sn)
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "片段标识无效")
		return
	}
	if err := h.svc.Delete(r.Context(), actorFrom(r), id); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) Use(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "片段标识无效")
		return
	}
	if err := h.svc.IncrementUse(r.Context(), actorFrom(r), id); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "片段或空间不存在")
	case errors.Is(err, ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权操作该空间片段")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "标题与命令模板不能为空")
	default:
		slog.Error("snippet error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
