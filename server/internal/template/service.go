// Package template 提供内置与自定义文档模板的定义、占位符渲染、持久化服务及 HTTP 接口。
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
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 模板领域哨兵错误定义。
var (
	// ErrNotFound 表示目标模板或指定空间不存在（或不可访问）。
	ErrNotFound = errors.New("template not found")
	// ErrForbidden 表示当前用户无权在目标空间创建或修改该模板。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 表示模板名称或正文等必填参数不合法。
	ErrInvalid = errors.New("invalid template")
)

// Template 表示内置或用户自定义文档模板。
type Template struct {
	// ID 为模板唯一标识（内置模板为 builtin-* 字符串，自定义模板为 UUID 字符串）。
	ID string `json:"id"`
	// SpaceID 为模板所属空间 ID；为 nil 表示个人私有模板，仅创建者本人可见。
	SpaceID *uuid.UUID `json:"space_id"`
	// OwnerID 为模板创建者用户 ID；内置模板为空并在 JSON 中省略。
	OwnerID *uuid.UUID `json:"owner_id,omitempty"`
	// Name 为模板显示名称。
	Name string `json:"name"`
	// DocType 为使用该模板新建文档时的默认文档类型（如 tech_doc、rfc、faq）。
	DocType string `json:"doc_type"`
	// ContentMd 为模板 Markdown 正文内容，可包含动态占位符。
	ContentMd string `json:"content_md"`
	// Frontmatter 为模板预设的前置元数据 JSON 对象。
	Frontmatter json.RawMessage `json:"frontmatter"`
	// BuiltIn 标识是否为系统内置模板（true 为内置，false 为用户自定义）。
	BuiltIn bool `json:"built_in"`
}

// IsTemplateVisible 校验自定义模板可见性：space_id 为空的模板仅创建者本人可见，需同步到团队空间后团队才可见。
func IsTemplateVisible(actorID uuid.UUID, ownerID uuid.UUID, spaceID *uuid.UUID, accessibleSpace bool) bool {
	// 未绑定空间的模板仅允许创建者本人查看。
	if spaceID == nil {
		return ownerID == actorID
	}
	// 已绑定空间的模板依赖调用方传入的空间可访问判定结果。
	return accessibleSpace
}

// Vars 定义动态占位变量上下文。
type Vars struct {
	// Date 为 {{date}} 占位符替换值（为空时默认取当前日期 YYYY-MM-DD）。
	Date string
	// Author 为 {{author}} 占位符替换值。
	Author string
	// Space 为 {{space}} 占位符替换值。
	Space string
	// Branch 为 {{branch}} 占位符替换值（为空时默认使用 "main"）。
	Branch string
}

// Render 替换模板中的 {{date}} / {{author}} / {{space}} / {{branch}} 占位符。
func Render(content string, v Vars) string {
	// 读取传入日期。
	date := v.Date
	// 未指定日期时默认使用当前本地日期（YYYY-MM-DD）。
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	// 读取传入分支名。
	branch := v.Branch
	// 未指定分支时默认回退为 main。
	if branch == "" {
		branch = "main"
	}
	// 构建占位符批量替换器。
	r := strings.NewReplacer(
		"{{date}}", date,
		"{{author}}", v.Author,
		"{{space}}", v.Space,
		"{{branch}}", branch,
	)
	// 执行替换并返回渲染后的 Markdown 文本。
	return r.Replace(content)
}

// BuiltIns 返回 6 个内置工程模板（默认简体中文）。
func BuiltIns() []Template {
	return BuiltInsForLocale(httpx.LocaleZH)
}

// BuiltInsForLocale 按请求语言返回 6 个内置工程模板。
func BuiltInsForLocale(locale string) []Template {
	if httpx.NormalizeLocale(locale) == httpx.LocaleEN {
		return []Template{
			{
				ID: "builtin-rfc", Name: "Technical RFC / ADR", DocType: "rfc", BuiltIn: true,
				Frontmatter: json.RawMessage(`{"status":"draft","tech_stack":[]}`),
				ContentMd:   "---\ntags: [rfc, adr]\nstatus: draft\n---\n# RFC: Proposal Title\n\n- **Date**: {{date}}\n- **Author**: {{author}}\n- **Space**: {{space}}\n\n## Context & Problem\n\n## Proposed Design\n\n## Alternatives Considered\n\n## Risks & Rollback Plan\n",
			},
			{
				ID: "builtin-prd", Name: "Product Spec (PRD)", DocType: "tech_doc", BuiltIn: true,
				Frontmatter: json.RawMessage(`{"status":"draft"}`),
				ContentMd:   "---\ntags: [prd]\nstatus: draft\n---\n# PRD: Feature Name\n\n- **Updated**: {{date}}\n- **Owner**: {{author}}\n\n## Goals & Context\n\n## User Scenarios\n\n## Acceptance Criteria\n",
			},
			{
				ID: "builtin-postmortem", Name: "Incident Postmortem", DocType: "faq", BuiltIn: true,
				Frontmatter: json.RawMessage(`{"tags":["postmortem","incident"]}`),
				ContentMd:   "---\ntags: [postmortem, incident]\n---\n# Postmortem: Incident Summary\n\n- **Date**: {{date}}\n- **Author**: {{author}}\n\n## Impact\n\n## Timeline\n\n## Root Cause Analysis\n\n## Action Items\n",
			},
			{
				ID: "builtin-release", Name: "Release Checklist", DocType: "tech_doc", BuiltIn: true,
				Frontmatter: json.RawMessage(`{"tags":["release"]}`),
				ContentMd:   "---\ntags: [release]\n---\n# Release Checklist ({{branch}})\n\n- **Date**: {{date}}\n- [ ] Database migrations rehearsed on staging\n- [ ] Secret scan passed with no blocking findings\n- [ ] Rollback image tag recorded\n",
			},
			{
				ID: "builtin-source", Name: "Source Code Reading Note", DocType: "tech_doc", BuiltIn: true,
				Frontmatter: json.RawMessage(`{"tags":["source-code"]}`),
				ContentMd:   "---\ntags: [source-code]\n---\n# Source Reading: Module Name\n\n- **Branch**: {{branch}}\n- **Date**: {{date}}\n\n## Entry Points & Call Graph\n\n## Key Data Structures\n\n## Design Highlights & Questions\n",
			},
			{
				ID: "builtin-weekly", Name: "Engineering Weekly Update", DocType: "tech_doc", BuiltIn: true,
				Frontmatter: json.RawMessage(`{"tags":["weekly"]}`),
				ContentMd:   "---\ntags: [weekly]\n---\n# Engineering Weekly ({{date}})\n\n- **Author**: {{author}}\n\n## Completed This Week\n\n## Risks & Blockers\n\n## Next Week Plan\n",
			},
		}
	}
	// 构造并返回系统内置工程模板切片。
	return []Template{
		// 技术方案 RFC / ADR 模板。
		{
			ID: "builtin-rfc", Name: "技术方案 RFC / ADR", DocType: "rfc", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"status":"draft","tech_stack":[]}`),
			ContentMd:   "---\ntags: [rfc, adr]\nstatus: draft\n---\n# RFC：方案标题\n\n- **日期**：{{date}}\n- **作者**：{{author}}\n- **空间**：{{space}}\n\n## 背景与问题\n\n## 方案设计\n\n## 备选方案对比\n\n## 风险与回滚预案\n",
		},
		// 需求文档 PRD 模板。
		{
			ID: "builtin-prd", Name: "需求文档 PRD", DocType: "tech_doc", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"status":"draft"}`),
			ContentMd:   "---\ntags: [prd]\nstatus: draft\n---\n# PRD：功能名称\n\n- **更新日期**：{{date}}\n- **负责人**：{{author}}\n\n## 目标与背景\n\n## 用户场景\n\n## 验收标准\n",
		},
		// 故障复盘 Postmortem 模板。
		{
			ID: "builtin-postmortem", Name: "故障复盘 Postmortem", DocType: "faq", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"tags":["postmortem","incident"]}`),
			ContentMd:   "---\ntags: [postmortem, incident]\n---\n# 故障复盘：事件简述\n\n- **日期**：{{date}}\n- **记录人**：{{author}}\n\n## 影响范围\n\n## 时间线\n\n## 根因分析\n\n## 改进措施（Action Items）\n",
		},
		// 发版检查清单模板。
		{
			ID: "builtin-release", Name: "发版 Checklist", DocType: "tech_doc", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"tags":["release"]}`),
			ContentMd:   "---\ntags: [release]\n---\n# 发版检查清单（{{branch}}）\n\n- **日期**：{{date}}\n- [ ] 数据库迁移已在预发演练\n- [ ] 密钥扫描无阻断告警\n- [ ] 回滚镜像标签已记录\n",
		},
		// 源码精读笔记模板。
		{
			ID: "builtin-source", Name: "源码精读笔记", DocType: "tech_doc", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"tags":["source-code"]}`),
			ContentMd:   "---\ntags: [source-code]\n---\n# 源码精读：模块名\n\n- **分支**：{{branch}}\n- **日期**：{{date}}\n\n## 核心入口与调用链\n\n## 关键数据结构\n\n## 设计亮点与疑问\n",
		},
		// 研发周报模板。
		{
			ID: "builtin-weekly", Name: "研发周报", DocType: "tech_doc", BuiltIn: true,
			Frontmatter: json.RawMessage(`{"tags":["weekly"]}`),
			ContentMd:   "---\ntags: [weekly]\n---\n# 研发周报（{{date}}）\n\n- **作者**：{{author}}\n\n## 本周完成\n\n## 风险与阻塞\n\n## 下周计划\n",
		},
	}
}

// Service 管理 document_templates 表。
type Service struct {
	// rt 提供数据库连接池访问能力。
	rt *runtime.Runtime
	// spaces 用于校验目标空间的访问与写入权限。
	spaces *space.Service
}

// NewService 创建文档模板服务实例。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	// 注入运行时与空间服务依赖。
	return &Service{rt: rt, spaces: spaces}
}

// List 查询内置模板以及当前操作者可见的自定义模板，可选按 spaceID 过滤空间模板。
func (s *Service) List(ctx context.Context, actor space.Actor, spaceID *uuid.UUID) ([]Template, error) {
	return s.ListForLocale(ctx, actor, spaceID, httpx.LocaleZH)
}

// ListForLocale 按请求语言查询内置模板及当前操作者可见的自定义模板。
func (s *Service) ListForLocale(ctx context.Context, actor space.Actor, spaceID *uuid.UUID, locale string) ([]Template, error) {
	// 始终将系统内置模板置于返回列表最前面。
	out := BuiltInsForLocale(locale)
	// 运行时或数据库连接池未就绪时仅返回内置模板。
	if s.rt == nil || s.rt.Pool() == nil {
		return out, nil
	}
	// 若指定了空间过滤参数，先校验当前用户对该空间的访问权。
	if spaceID != nil {
		if _, _, err := s.spaces.ResolveAccess(ctx, actor, *spaceID); err != nil {
			// 无权访问或空间不存在统一返回 ErrNotFound。
			return nil, ErrNotFound
		}
	}
	// 查询当前用户可见的自定义模板：个人模板仅自己可见，空间模板需所在空间可访问（私有空间仅本人、团队空间需成员或 internal/public 可见性）。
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
	// 查询执行失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 函数退出前关闭结果集释放数据库连接。
	defer rows.Close()
	// 逐行扫描自定义模板记录并追加到输出列表。
	for rows.Next() {
		// 声明模板 UUID 与创建者 UUID 临时变量。
		var id uuid.UUID
		var ownerID uuid.UUID
		// 声明当前行模板结构体。
		var t Template
		// 将列值扫描到目标变量，出错立即中止并返回。
		if err := rows.Scan(&id, &t.SpaceID, &ownerID, &t.Name, &t.DocType, &t.ContentMd, &t.Frontmatter); err != nil {
			return nil, err
		}
		// 将 UUID 转为字符串写入模板 ID。
		t.ID = id.String()
		// 绑定创建者 ID 指针。
		t.OwnerID = &ownerID
		// 空 frontmatter 兜底为空 JSON 对象，保证前端结构稳定。
		if len(t.Frontmatter) == 0 {
			t.Frontmatter = json.RawMessage(`{}`)
		}
		// 追加自定义模板到返回切片。
		out = append(out, t)
	}
	// 返回模板列表与行遍历过程中可能出现的错误。
	return out, rows.Err()
}

// Create 新增自定义文档模板；若指定 spaceID 则需具备该空间的写入权限。
func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID *uuid.UUID, name, docType, contentMd string) (Template, error) {
	// 去除模板名称首尾空白。
	n := strings.TrimSpace(name)
	// 校验名称与正文均为非空内容。
	if n == "" || strings.TrimSpace(contentMd) == "" {
		return Template{}, ErrInvalid
	}
	// 未指定文档类型时默认使用 tech_doc。
	if docType == "" {
		docType = "tech_doc"
	}
	// 若模板归属某个空间，校验空间存在性与写入权限。
	if spaceID != nil {
		// 解析操作者对目标空间的访问权限及成员身份。
		sp, member, err := s.spaces.ResolveAccess(ctx, actor, *spaceID)
		// 空间不存在或不可访问时返回 ErrNotFound。
		if err != nil {
			return Template{}, ErrNotFound
		}
		// 校验操作者是否拥有目标空间写权限。
		if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
			return Template{}, ErrForbidden
		}
	}
	// 声明新生成的模板 UUID 与返回结构体。
	var id uuid.UUID
	var t Template
	// 向 document_templates 插入新模板并返回关键字段。
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO document_templates (space_id, owner_id, name, doc_type, content_md)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, space_id, name, doc_type, content_md, frontmatter
	`, spaceID, actor.ID, n, docType, contentMd).Scan(&id, &t.SpaceID, &t.Name, &t.DocType, &t.ContentMd, &t.Frontmatter)
	// 将生成的 UUID 转为字符串写入 ID。
	t.ID = id.String()
	// 设置创建者为当前操作者。
	t.OwnerID = &actor.ID
	// 返回新建模板及可能发生的数据库错误。
	return t, err
}

// UpdateInput 更新自定义模板请求（nil 字段保持不变）。
type UpdateInput struct {
	// Name 为待更新的模板名称（nil 表示不修改，非 nil 时 trim 后不能为空）。
	Name *string `json:"name"`
	// DocType 为待更新的默认文档类型（nil 表示不修改，空串会回退为 tech_doc）。
	DocType *string `json:"doc_type"`
	// ContentMd 为待更新的模板 Markdown 正文（nil 表示不修改，非 nil 时 trim 后不能为空）。
	ContentMd *string `json:"content_md"`
}

// Update 修改当前用户拥有的自定义模板（仅更新请求中非 nil 字段）。
func (s *Service) Update(ctx context.Context, actor space.Actor, id uuid.UUID, in UpdateInput) (Template, error) {
	// 声明原模板数据、创建者 ID 与模板 UUID 变量。
	var (
		t       Template
		ownerID uuid.UUID
		tid     uuid.UUID
	)
	// 按 ID 查询待更新模板当前字段与归属者。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, space_id, owner_id, name, doc_type, content_md, frontmatter
		FROM document_templates WHERE id = $1
	`, id).Scan(&tid, &t.SpaceID, &ownerID, &t.Name, &t.DocType, &t.ContentMd, &t.Frontmatter)
	// 记录不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return Template{}, ErrNotFound
	}
	// 其他数据库查询错误直接向上返回。
	if err != nil {
		return Template{}, err
	}
	// 仅允许模板创建者本人修改。
	if ownerID != actor.ID {
		return Template{}, ErrForbidden
	}
	// 若请求包含名称字段，校验去空白后非空并覆盖。
	if in.Name != nil {
		// 去除新名称首尾空白。
		n := strings.TrimSpace(*in.Name)
		// 名称为空串时返回参数无效错误。
		if n == "" {
			return Template{}, ErrInvalid
		}
		// 更新待落库的模板名称。
		t.Name = n
	}
	// 若请求包含文档类型字段，去空白后为空则回退为 tech_doc。
	if in.DocType != nil {
		// 去除新文档类型首尾空白。
		dt := strings.TrimSpace(*in.DocType)
		// 空类型统一回退为默认 tech_doc。
		if dt == "" {
			dt = "tech_doc"
		}
		// 更新待落库的文档类型。
		t.DocType = dt
	}
	// 若请求包含正文内容字段，校验去空白后非空并覆盖。
	if in.ContentMd != nil {
		// 校验正文内容去空白后不能为空。
		if strings.TrimSpace(*in.ContentMd) == "" {
			return Template{}, ErrInvalid
		}
		// 更新待落库的模板正文内容。
		t.ContentMd = *in.ContentMd
	}
	// 带 owner_id 条件执行更新，防止并发越权修改。
	_, err = s.rt.Pool().Exec(ctx, `
		UPDATE document_templates SET name = $2, doc_type = $3, content_md = $4 WHERE id = $1 AND owner_id = $5
	`, id, t.Name, t.DocType, t.ContentMd, actor.ID)
	// 回填字符串形式模板 ID。
	t.ID = tid.String()
	// 回填模板创建者 ID 指针。
	t.OwnerID = &ownerID
	// 空 frontmatter 兜底为空 JSON 对象。
	if len(t.Frontmatter) == 0 {
		t.Frontmatter = json.RawMessage(`{}`)
	}
	// 返回更新后的模板及数据库执行错误。
	return t, err
}

// Delete 删除当前用户拥有的指定自定义模板。
func (s *Service) Delete(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	// 带 owner_id 归属条件执行删除操作。
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM document_templates WHERE id = $1 AND owner_id = $2`, id, actor.ID)
	// 数据库执行出错时直接返回。
	if err != nil {
		return err
	}
	// 模板不存在或不属于当前操作者（无行受影响）时统一返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) || tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// 删除成功返回 nil。
	return nil
}

// Handler 暴露模板管理 HTTP 接口。
type Handler struct {
	// svc 为模板管理业务服务实例。
	svc *Service
	// audit 为可选的审计日志服务实例。
	audit *audit.Service
}

// NewHandler 创建模板管理 HTTP 处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) { h.audit = svc }

// actorFrom 从请求上下文读取登录用户信息并构造空间操作者对象。
func actorFrom(r *http.Request) space.Actor {
	// 提取认证中间件写入的用户信息（缺失时使用零值）。
	user, _ := middleware.UserFrom(r.Context())
	// 构造并返回 space.Actor。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// List 处理模板列表查询请求，支持通过 space_id 查询参数筛选指定空间。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 声明可选的空间 UUID 过滤指针。
	var spaceID *uuid.UUID
	// 读取并裁剪 space_id 查询参数，非空时进行 UUID 解析。
	if raw := strings.TrimSpace(r.URL.Query().Get("space_id")); raw != "" {
		// 解析空间 UUID 字符串。
		parsed, err := uuid.Parse(raw)
		// 格式非法时返回 400 错误响应。
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
			return
		}
		// 记录解析后的空间 UUID 指针。
		spaceID = &parsed
	}
	// 调用服务层查询内置与可见自定义模板列表。
	items, err := h.svc.ListForLocale(r.Context(), actorFrom(r), spaceID, httpx.ResolveLocale(r))
	// 服务层返回任意错误时响应 404 空间不存在。
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "空间不存在")
		return
	}
	// 返回 200 状态码与模板列表数据。
	httpx.Data(w, http.StatusOK, items)
}

// Create 处理新建自定义文档模板请求并记录审计日志。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 声明创建模板 JSON 请求体结构。
	var in struct {
		// SpaceID 为可选的目标空间 ID（nil 表示创建个人私有模板）。
		SpaceID *uuid.UUID `json:"space_id"`
		// Name 为模板名称。
		Name string `json:"name"`
		// DocType 为模板默认文档类型。
		DocType string `json:"doc_type"`
		// ContentMd 为模板 Markdown 正文内容。
		ContentMd string `json:"content_md"`
	}
	// 反序列化 JSON 请求体，失败返回 400。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层创建模板记录。
	t, err := h.svc.Create(r.Context(), actorFrom(r), in.SpaceID, in.Name, in.DocType, in.ContentMd)
	// 按错误类型映射 HTTP 状态码响应。
	if err != nil {
		// 参数不合法返回 400。
		if errors.Is(err, ErrInvalid) {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "模板名称与内容不能为空")
			return
		}
		// 无空间写权限返回 403。
		if errors.Is(err, ErrForbidden) {
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权创建模板")
			return
		}
		// 其他错误（含未单独分支的 ErrNotFound）记录日志并返回 500。
		slog.Error("create template error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "创建模板失败")
		return
	}
	// 写入新建模板成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "template.create",
		ResourceType: "template",
		ResourceID:   t.ID,
		ResourceName: t.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "新建文档模板 " + t.Name,
	})
	// 返回 201 创建成功状态码与模板对象。
	httpx.Data(w, http.StatusCreated, t)
}

// Update 处理更新自定义文档模板请求并记录审计日志。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析模板 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 模板标识格式无效时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "模板标识无效")
		return
	}
	// 声明更新模板请求体结构体。
	var in UpdateInput
	// 反序列化 JSON 请求体，失败返回 400。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层更新模板记录。
	t, err := h.svc.Update(r.Context(), actorFrom(r), id, in)
	// 按错误类型映射 HTTP 状态码响应。
	if err != nil {
		// 名称或正文为空等参数错误返回 400。
		if errors.Is(err, ErrInvalid) {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "模板名称与内容不能为空")
			return
		}
		// 非模板创建者返回 403。
		if errors.Is(err, ErrForbidden) {
			httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权修改该模板")
			return
		}
		// 模板不存在返回 404。
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "模板不存在")
			return
		}
		// 其他未分类错误记录日志并返回 500。
		slog.Error("update template error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "更新模板失败")
		return
	}
	// 写入更新模板成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "template.update",
		ResourceType: "template",
		ResourceID:   t.ID,
		ResourceName: t.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新文档模板 " + t.Name,
	})
	// 返回 200 状态码与更新后的模板对象。
	httpx.Data(w, http.StatusOK, t)
}

// Delete 处理删除自定义文档模板请求并记录审计日志。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析模板 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 模板标识格式无效时返回 400。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "模板标识无效")
		return
	}
	// 调用服务层删除模板，不存在或无归属权统一返回 404。
	if err := h.svc.Delete(r.Context(), actorFrom(r), id); err != nil {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "模板不存在")
		return
	}
	// 写入删除模板成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "template.delete",
		ResourceType: "template",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除文档模板",
	})
	// 返回 200 状态码与 ok 成功标记。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// RenderPreview 处理模板占位符预览渲染请求，返回替换后的 Markdown 文本。
func (h *Handler) RenderPreview(w http.ResponseWriter, r *http.Request) {
	// 声明预览渲染 JSON 请求体结构。
	var in struct {
		// ContentMd 为待预览的原始模板 Markdown 文本。
		ContentMd string `json:"content_md"`
		// Author 为 {{author}} 占位符预览值。
		Author string `json:"author"`
		// Space 为 {{space}} 占位符预览值。
		Space string `json:"space"`
		// Branch 为 {{branch}} 占位符预览值。
		Branch string `json:"branch"`
	}
	// 反序列化 JSON 请求体，失败返回 400。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用 Render 替换动态占位符并返回预览结果。
	httpx.Data(w, http.StatusOK, map[string]any{"content_md": Render(in.ContentMd, Vars{Author: in.Author, Space: in.Space, Branch: in.Branch})})
}
