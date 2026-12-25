package template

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
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	ErrNotFound  = errors.New("template not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid template")
)

// Template 表示内置或用户自定义文档模板。
type Template struct {
	ID          string          `json:"id"`
	SpaceID     *uuid.UUID      `json:"space_id"`
	OwnerID     *uuid.UUID      `json:"owner_id,omitempty"`
	Name        string          `json:"name"`
	DocType     string          `json:"doc_type"`
	ContentMd   string          `json:"content_md"`
	Frontmatter json.RawMessage `json:"frontmatter"`
	BuiltIn     bool            `json:"built_in"`
}

// IsTemplateVisible 校验自定义模板可见性：space_id 为空的模板仅创建者本人可见，需同步到团队空间后团队才可见。
func IsTemplateVisible(actorID uuid.UUID, ownerID uuid.UUID, spaceID *uuid.UUID, accessibleSpace bool) bool {
	if spaceID == nil {
		return ownerID == actorID
	}
	return accessibleSpace
}

// Vars 定义动态占位变量上下文。
type Vars struct {
	Date   string
	Author string
	Space  string
	Branch string
}

// Render 替换模板中的 {{date}} / {{author}} / {{space}} / {{branch}} 占位符。
func Render(content string, v Vars) string {
	date := v.Date
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	branch := v.Branch
	if branch == "" {
		branch = "main"
	}
	r := strings.NewReplacer(
		"{{date}}", date,
		"{{author}}", v.Author,
		"{{space}}", v.Space,
		"{{branch}}", branch,
	)
	return r.Replace(content)
}

// BuiltIns 返回 7 个内置工程模板。
func BuiltIns() []Template {
	return []Template{
		{
			ID: "builtin-rfc", Name: "技术方案 RFC / ADR", DocType: "rfc", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"status":"draft","tech_stack":[]}`),
			ContentMd:   "---\ntags: [rfc, adr]\nstatus: draft\n---\n# RFC：方案标题\n\n- **日期**：{{date}}\n- **作者**：{{author}}\n- **空间**：{{space}}\n\n## 背景与问题\n\n## 方案设计\n\n## 备选方案对比\n\n## 风险与回滚预案\n",
		},
		{
			ID: "builtin-prd", Name: "需求文档 PRD", DocType: "tech_doc", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"status":"draft"}`),
			ContentMd:   "---\ntags: [prd]\nstatus: draft\n---\n# PRD：功能名称\n\n- **更新日期**：{{date}}\n- **负责人**：{{author}}\n\n## 目标与背景\n\n## 用户场景\n\n## 验收标准\n",
		},
		{
			ID: "builtin-postmortem", Name: "故障复盘 Postmortem", DocType: "faq", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"tags":["postmortem","incident"]}`),
			ContentMd:   "---\ntags: [postmortem, incident]\n---\n# 故障复盘：事件简述\n\n- **日期**：{{date}}\n- **记录人**：{{author}}\n\n## 影响范围\n\n## 时间线\n\n## 根因分析\n\n## 改进措施（Action Items）\n",
		},
		{
			ID: "builtin-release", Name: "发版 Checklist", DocType: "tech_doc", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"tags":["release"]}`),
			ContentMd:   "---\ntags: [release]\n---\n# 发版检查清单（{{branch}}）\n\n- **日期**：{{date}}\n- [ ] 数据库迁移已在预发演练\n- [ ] 密钥扫描无阻断告警\n- [ ] 回滚镜像标签已记录\n",
		},
		{
			ID: "builtin-source", Name: "源码精读笔记", DocType: "tech_doc", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"tags":["source-code"]}`),
			ContentMd:   "---\ntags: [source-code]\n---\n# 源码精读：模块名\n\n- **分支**：{{branch}}\n- **日期**：{{date}}\n\n## 核心入口与调用链\n\n## 关键数据结构\n\n## 设计亮点与疑问\n",
		},
		{
			ID: "builtin-weekly", Name: "研发周报", DocType: "tech_doc", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"tags":["weekly"]}`),
			ContentMd:   "---\ntags: [weekly]\n---\n# 研发周报（{{date}}）\n\n- **作者**：{{author}}\n\n## 本周完成\n\n## 风险与阻塞\n\n## 下周计划\n",
		},
	}
}

// Service 管理 document_templates 表。
type Service struct {
	rt     *runtime.Runtime
	spaces *space.Service
}

func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	return &Service{rt: rt, spaces: spaces}
}

func (s *Service) List(ctx context.Context, actor space.Actor, spaceID *uuid.UUID) ([]Template, error) {
	out := BuiltIns()
	if s.rt == nil || s.rt.Pool() == nil {
		return out, nil
	}
	if spaceID != nil {
		if _, _, err := s.spaces.ResolveAccess(ctx, actor, *spaceID); err != nil {
			return nil, ErrNotFound
		}
	}
	rows, err := s.rt.Pool().Query(ctx, `
		WITH accessible_spaces AS (
			SELECT sp.id
			FROM spaces sp
			LEFT JOIN space_members sm ON sm.space_id = sp.id AND sm.user_id = $1
			WHERE (sp.space_type = 'personal' AND sp.owner_id = $1)
			   OR (sp.space_type = 'team' AND (sm.user_id IS NOT NULL OR sp.visibility IN ('internal', 'public')))
		)
		SELECT id, space_id, owner_id, name, doc_type, content_md, frontmatter
		FROM document_templates
		WHERE ((space_id IS NULL AND owner_id = $1) OR space_id IN (SELECT id FROM accessible_spaces))
		  AND ($2::uuid IS NULL OR space_id IS NULL OR space_id = $2::uuid)
		ORDER BY created_at DESC
	`, actor.ID, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var ownerID uuid.UUID
		var t Template
		if err := rows.Scan(&id, &t.SpaceID, &ownerID, &t.Name, &t.DocType, &t.ContentMd, &t.Frontmatter); err != nil {
			return nil, err
		}
		t.ID = id.String()
		t.OwnerID = &ownerID
		if len(t.Frontmatter) == 0 {
			t.Frontmatter = json.RawMessage(`{}`)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID *uuid.UUID, name, docType, contentMd string) (Template, error) {
	n := strings.TrimSpace(name)
	if n == "" || strings.TrimSpace(contentMd) == "" {
		return Template{}, ErrInvalid
	}
	if docType == "" {
		docType = "tech_doc"
	}
	if spaceID != nil {
		sp, member, err := s.spaces.ResolveAccess(ctx, actor, *spaceID)
		if err != nil {
			return Template{}, ErrNotFound
		}
		if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
			return Template{}, ErrForbidden
		}
	}
	var id uuid.UUID
	var t Template
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO document_templates (space_id, owner_id, name, doc_type, content_md)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, space_id, name, doc_type, content_md, frontmatter
	`, spaceID, actor.ID, n, docType, contentMd).Scan(&id, &t.SpaceID, &t.Name, &t.DocType, &t.ContentMd, &t.Frontmatter)
	t.ID = id.String()
	t.OwnerID = &actor.ID
	return t, err
}

func (s *Service) Delete(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM document_templates WHERE id = $1 AND owner_id = $2`, id, actor.ID)
	if err != nil {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) || tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Handler 暴露模板管理 HTTP 接口。
type Handler struct{ svc *Service }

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
	items, err := h.svc.List(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "空间不存在")
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SpaceID   *uuid.UUID `json:"space_id"`
		Name      string     `json:"name"`
		DocType   string     `json:"doc_type"`
		ContentMd string     `json:"content_md"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	t, err := h.svc.Create(r.Context(), actorFrom(r), in.SpaceID, in.Name, in.DocType, in.ContentMd)
	if err != nil {
		if errors.Is(err, ErrInvalid) {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "模板名称与内容不能为空")
			return
		}
		if errors.Is(err, ErrForbidden) {
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权创建模板")
			return
		}
		slog.Error("create template error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "创建模板失败")
		return
	}
	httpx.Data(w, http.StatusCreated, t)
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "模板标识无效")
		return
	}
	if err := h.svc.Delete(r.Context(), actorFrom(r), id); err != nil {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "模板不存在")
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) RenderPreview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ContentMd string `json:"content_md"`
		Author    string `json:"author"`
		Space     string `json:"space"`
		Branch    string `json:"branch"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"content_md": Render(in.ContentMd, Vars{Author: in.Author, Space: in.Space, Branch: in.Branch})})
}
