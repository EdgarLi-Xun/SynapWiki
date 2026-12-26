// Package snippet 提供带参数占位符的命令与代码片段管理、变量解析及按空间隔离的 HTTP 接口。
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
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 代码片段模块通用哨兵错误与模板变量匹配正则。
var (
	// ErrNotFound 表示代码片段或所属空间不存在、或当前用户无权访问。
	ErrNotFound = errors.New("snippet not found")
	// ErrForbidden 表示当前用户对目标空间没有写入权限。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 表示标题或命令模板等必填字段为空。
	ErrInvalid = errors.New("invalid snippet")
	// reVarToken 匹配 {{name}} 或 {{name:default}} 形式的模板变量占位符。
	reVarToken = regexp.MustCompile(`\{\{([a-zA-Z0-9_]+)(?::([^}]*))?\}\}`)
)

// Variable 描述命令模板中解析出的占位符变量。
type Variable struct {
	// Name 为占位符变量名，仅含字母、数字与下划线。
	Name string `json:"name"`
	// Default 为占位符默认值，未指定冒号默认值时为空字符串。
	Default string `json:"default"`
}

// Snippet 表示一条带参命令/代码片段。
type Snippet struct {
	// ID 为片段主键 UUID。
	ID uuid.UUID `json:"id"`
	// SpaceID 为片段所属空间的 UUID。
	SpaceID uuid.UUID `json:"space_id"`
	// OwnerID 为创建者用户的 UUID。
	OwnerID uuid.UUID `json:"owner_id"`
	// Title 为片段标题，不能为空。
	Title string `json:"title"`
	// Description 为片段用途说明，nil 表示未填写。
	Description *string `json:"description"`
	// Language 为代码或脚本语言标识，默认 bash。
	Language string `json:"language"`
	// Category 为业务分类标签，nil 表示未分类。
	Category *string `json:"category"`
	// CommandTemplate 为包含可选占位符的命令或代码模板正文。
	CommandTemplate string `json:"command_template"`
	// Variables 为从 CommandTemplate 解析出的变量定义列表。
	Variables []Variable `json:"variables_schema"`
	// Tags 为片段检索标签列表，序列化时保证非 nil。
	Tags []string `json:"tags"`
	// UseCount 为片段被复制使用的累计次数。
	UseCount int32 `json:"use_count"`
	// CreatedAt 为片段创建时间。
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt 为片段最近一次更新时间或使用时间。
	UpdatedAt time.Time `json:"updated_at"`
}

// ExtractVariables 解析 {{name:default}} 占位符（保持首次出现顺序）。
func ExtractVariables(tmpl string) []Variable {
	// 使用正则提取模板中全部占位符及其分组（变量名与可选默认值）。
	matches := reVarToken.FindAllStringSubmatch(tmpl, -1)
	// 使用 map 记录已出现过的变量名以实现去重。
	seen := map[string]bool{}
	// 初始化非 nil 输出切片，保持变量首次出现顺序。
	out := []Variable{}
	// 遍历正则命中的所有占位符。
	for _, m := range matches {
		// 提取第一个捕获组作为变量名。
		name := m[1]
		// 同名变量已记录时跳过，保留首次出现时的默认值。
		if seen[name] {
			continue
		}
		// 标记该变量名已被记录。
		seen[name] = true
		// 将变量名与第二个捕获组（默认值）追加到结果切片。
		out = append(out, Variable{Name: name, Default: m[2]})
	}
	// 返回解析去重后的变量定义切片。
	return out
}

// Service 管理 code_snippets 并严格遵守空间可见性隔离。
type Service struct {
	// rt 提供数据库连接池等运行时基础设施。
	rt *runtime.Runtime
	// spaces 用于解析空间访问关系与校验写入权限。
	spaces *space.Service
}

// NewService 创建代码片段服务。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	// 组装运行时与空间服务并返回 Service 实例。
	return &Service{rt: rt, spaces: spaces}
}

// List 查询当前用户有权限访问的代码片段。
func (s *Service) List(ctx context.Context, actor space.Actor, spaceID *uuid.UUID, queryText, category, language string) ([]Snippet, error) {
	// 初始化 SQL 位置参数切片，$1 固定为当前用户 ID。
	args := []any{actor.ID}
	// 初始化 WHERE 子句片段列表，使用 1=1 简化后续 AND 拼接。
	where := []string{"1=1"}
	// 定义辅助闭包，追加参数并返回对应的 PostgreSQL 占位符（如 $2）。
	addArg := func(v any) string {
		// 将参数值追加到参数列表末尾。
		args = append(args, v)
		// 按新长度生成位置占位符。
		return fmt.Sprintf("$%d", len(args))
	}
	// 若指定空间过滤条件，则按 space_id 精确筛选。
	if spaceID != nil {
		where = append(where, "cs.space_id = "+addArg(*spaceID))
	}
	// 若关键字非空，则对标题、描述与命令模板执行大小写不敏感模糊匹配。
	if q := strings.TrimSpace(queryText); q != "" {
		// 绑定包含通配符的模糊匹配参数，复用同一占位符。
		p := addArg("%" + q + "%")
		// 追加三字段 OR 模糊查询条件。
		where = append(where, fmt.Sprintf("(cs.title ILIKE %s OR COALESCE(cs.description,'') ILIKE %s OR cs.command_template ILIKE %s)", p, p, p))
	}
	// 若指定分类过滤条件，则按 category 精确筛选。
	if c := strings.TrimSpace(category); c != "" {
		where = append(where, "cs.category = "+addArg(c))
	}
	// 若指定语言过滤条件，则按 language 精确筛选。
	if l := strings.TrimSpace(language); l != "" {
		where = append(where, "cs.language = "+addArg(l))
	}

	// 组装基于 CTE 可见空间隔离的查询 SQL，按使用次数与更新时间倒序限制最多 200 条。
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

	// 执行动态参数化查询。
	rows, err := s.rt.Pool().Query(ctx, sql, args...)
	// 查询失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 退出函数前关闭游标以归还数据库连接。
	defer rows.Close()

	// 初始化非 nil 切片，避免空列表序列化为 JSON null。
	out := []Snippet{}
	// 逐行扫描并反序列化代码片段记录。
	for rows.Next() {
		// 调用统一扫描函数转换当前行。
		item, err := scanSnippet(rows)
		// 扫描失败时立即终止并返回错误。
		if err != nil {
			return nil, err
		}
		// 追加片段对象到结果切片。
		out = append(out, item)
	}
	// 返回片段列表及结果集迭代错误。
	return out, rows.Err()
}

// Create 新增命令/代码片段。
func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, title, description, language, category, commandTemplate string, tags []string) (Snippet, error) {
	// 去除标题首尾空白。
	t := strings.TrimSpace(title)
	// 去除命令模板首尾空白。
	cmd := strings.TrimSpace(commandTemplate)
	// 标题或命令模板任一为空时返回参数无效错误。
	if t == "" || cmd == "" {
		return Snippet{}, ErrInvalid
	}
	// 解析目标空间信息与当前用户的成员角色。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	// 空间不存在或不可见时返回 ErrNotFound。
	if err != nil {
		return Snippet{}, ErrNotFound
	}
	// 校验当前操作者是否具备该空间的写权限。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		// 无写权限时返回 ErrForbidden。
		return Snippet{}, ErrForbidden
	}
	// 语言留空时默认回退为 bash。
	if strings.TrimSpace(language) == "" {
		language = "bash"
	}
	// 从命令模板中解析出占位符变量定义。
	vars := ExtractVariables(cmd)
	// 将变量定义序列化为 JSON 字节以存入 JSONB 字段。
	rawVars, _ := json.Marshal(vars)
	// 插入新代码片段并返回完整数据库记录。
	row := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO code_snippets (space_id, owner_id, title, description, language, category, command_template, variables_schema, tags)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, space_id, owner_id, title, description, language, category, command_template, variables_schema, tags, use_count, created_at, updated_at
	`, spaceID, actor.ID, t, nullable(description), strings.TrimSpace(language), nullable(category), cmd, rawVars, nonNil(tags))
	// 扫描并返回新建的 Snippet 对象。
	return scanSnippet(row)
}

// UpdateInput 更新命令/代码片段（nil 字段保持不变）。
type UpdateInput struct {
	// Title 为待更新的标题，nil 表示不修改。
	Title *string `json:"title"`
	// Description 为待更新的说明文本，nil 表示不修改，空字符串会存为 NULL。
	Description *string `json:"description"`
	// Language 为待更新的语言标识，nil 表示不修改，空字符串会回退为 bash。
	Language *string `json:"language"`
	// Category 为待更新的分类名称，nil 表示不修改，空字符串会存为 NULL。
	Category *string `json:"category"`
	// CommandTemplate 为待更新的命令模板，nil 表示不修改。
	CommandTemplate *string `json:"command_template"`
	// Tags 为待更新的标签列表，nil 表示保持原有标签不变。
	Tags []string `json:"tags"`
}

// Update 更新有写权限空间内的片段并重新提取占位变量。
func (s *Service) Update(ctx context.Context, actor space.Actor, id uuid.UUID, in UpdateInput) (Snippet, error) {
	// 先读取现有片段记录，以便获取所属空间并保留未传入字段。
	row := s.rt.Pool().QueryRow(ctx, `
		SELECT id, space_id, owner_id, title, description, language, category, command_template, variables_schema, tags, use_count, created_at, updated_at
		FROM code_snippets WHERE id = $1
	`, id)
	// 扫描现有片段数据。
	cur, err := scanSnippet(row)
	// 记录不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return Snippet{}, ErrNotFound
	}
	// 其他查询错误直接上抛。
	if err != nil {
		return Snippet{}, err
	}
	// 解析片段所属空间信息与当前用户的成员角色。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, cur.SpaceID)
	// 空间不存在或不可见时返回 ErrNotFound。
	if err != nil {
		return Snippet{}, ErrNotFound
	}
	// 校验当前操作者是否具备该空间的写权限。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		// 无写权限时返回 ErrForbidden。
		return Snippet{}, ErrForbidden
	}
	// 传入标题时去除空白并校验非空。
	if in.Title != nil {
		// 去除标题首尾空白。
		t := strings.TrimSpace(*in.Title)
		// 不允许将标题更新为空字符串。
		if t == "" {
			return Snippet{}, ErrInvalid
		}
		// 覆盖当前标题字段。
		cur.Title = t
	}
	// 传入描述时将空白字符串归一化为 nil。
	if in.Description != nil {
		cur.Description = nullable(*in.Description)
	}
	// 传入语言时去除空白，为空则默认 bash。
	if in.Language != nil {
		// 去除语言首尾空白。
		l := strings.TrimSpace(*in.Language)
		// 空值回退为 bash。
		if l == "" {
			l = "bash"
		}
		// 覆盖当前语言字段。
		cur.Language = l
	}
	// 传入分类时将空白字符串归一化为 nil。
	if in.Category != nil {
		cur.Category = nullable(*in.Category)
	}
	// 传入命令模板时去除空白并校验非空。
	if in.CommandTemplate != nil {
		// 去除命令模板首尾空白。
		cmd := strings.TrimSpace(*in.CommandTemplate)
		// 不允许将命令模板更新为空字符串。
		if cmd == "" {
			return Snippet{}, ErrInvalid
		}
		// 覆盖当前命令模板字段。
		cur.CommandTemplate = cmd
	}
	// 传入标签切片时确保非 nil。
	if in.Tags != nil {
		cur.Tags = nonNil(in.Tags)
	}
	// 基于最终命令模板重新提取占位符变量定义。
	vars := ExtractVariables(cur.CommandTemplate)
	// 将最新变量列表序列化为 JSON 字节。
	rawVars, _ := json.Marshal(vars)
	// 更新数据库记录并刷新 updated_at，返回更新后的完整行。
	updatedRow := s.rt.Pool().QueryRow(ctx, `
		UPDATE code_snippets
		SET title = $2, description = $3, language = $4, category = $5,
		    command_template = $6, variables_schema = $7, tags = $8, updated_at = now()
		WHERE id = $1
		RETURNING id, space_id, owner_id, title, description, language, category, command_template, variables_schema, tags, use_count, created_at, updated_at
	`, id, cur.Title, cur.Description, cur.Language, cur.Category, cur.CommandTemplate, rawVars, nonNil(cur.Tags))
	// 扫描并返回更新后的 Snippet 对象。
	return scanSnippet(updatedRow)
}

// Delete 删除有写权限空间内的片段。
func (s *Service) Delete(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	// 声明片段所属空间 UUID。
	var spaceID uuid.UUID
	// 查询片段对应的 space_id 用于后续鉴权。
	err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM code_snippets WHERE id = $1`, id).Scan(&spaceID)
	// 记录不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	// 其他查询错误直接上抛。
	if err != nil {
		return err
	}
	// 解析所属空间与当前用户访问权限。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	// 空间不存在或不可见时返回 ErrNotFound。
	if err != nil {
		return ErrNotFound
	}
	// 校验当前操作者是否具备该空间的写权限。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		// 无写权限时返回 ErrForbidden。
		return ErrForbidden
	}
	// 执行物理删除操作。
	_, err = s.rt.Pool().Exec(ctx, `DELETE FROM code_snippets WHERE id = $1`, id)
	// 返回删除错误（成功时为 nil）。
	return err
}

// IncrementUse 增加复制使用次数（校验可读权限）。
func (s *Service) IncrementUse(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	// 声明片段所属空间 UUID。
	var spaceID uuid.UUID
	// 查询片段对应的 space_id，失败统一视为不存在。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM code_snippets WHERE id = $1`, id).Scan(&spaceID); err != nil {
		return ErrNotFound
	}
	// 校验当前用户对所属空间具备可读访问权限。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return ErrNotFound
	}
	// 将片段使用次数原子加一并刷新更新时间。
	_, err := s.rt.Pool().Exec(ctx, `UPDATE code_snippets SET use_count = use_count + 1, updated_at = now() WHERE id = $1`, id)
	// 返回更新错误（成功时为 nil）。
	return err
}

// nullable 去除字符串首尾空白，空字符串返回 nil，用于映射数据库可空列。
func nullable(s string) *string {
	// 去除首尾空白。
	t := strings.TrimSpace(s)
	// 空白字符串返回 nil。
	if t == "" {
		return nil
	}
	// 返回非空字符串地址。
	return &t
}

// nonNil 将 nil 字符串切片归一化为空切片，防止写入 NULL 或序列化为 null。
func nonNil(xs []string) []string {
	// 为 nil 时返回空切片。
	if xs == nil {
		return []string{}
	}
	// 非 nil 时原样返回。
	return xs
}

// scanner 抽象 pgx.Row 与 pgx.Rows 的 Scan 方法，供 scanSnippet 复用。
type scanner interface {
	// Scan 将当前查询行的列值按顺序写入目标指针。
	Scan(dest ...any) error
}

// scanSnippet 将数据库行扫描为 Snippet 并反序列化变量定义与标签默认值。
func scanSnippet(row scanner) (Snippet, error) {
	// 声明目标代码片段结构体。
	var sn Snippet
	// 声明变量定义 JSONB 原始字节切片。
	var rawVars []byte
	// 按 SELECT/RETURNING 列顺序扫描字段。
	err := row.Scan(
		&sn.ID, &sn.SpaceID, &sn.OwnerID, &sn.Title, &sn.Description, &sn.Language,
		&sn.Category, &sn.CommandTemplate, &rawVars, &sn.Tags, &sn.UseCount, &sn.CreatedAt, &sn.UpdatedAt,
	)
	// 扫描出错时返回零值与原始错误（保留 pgx.ErrNoRows 供上层判断）。
	if err != nil {
		return Snippet{}, err
	}
	// 初始化变量切片为非 nil 空切片。
	sn.Variables = []Variable{}
	// 若 JSONB 字节非空则尝试反序列化为 Variable 切片。
	if len(rawVars) > 0 {
		_ = json.Unmarshal(rawVars, &sn.Variables)
	}
	// 若数据库中 tags 为 NULL，归一化为空切片。
	if sn.Tags == nil {
		sn.Tags = []string{}
	}
	// 返回构造完成的片段对象。
	return sn, nil
}

// Handler 暴露代码片段库 HTTP 接口。
type Handler struct {
	// svc 承载代码片段业务操作。
	svc *Service
	// audit 用于记录片段增删改审计日志，允许为 nil。
	audit *audit.Service
}

// NewHandler 创建处理器。
func NewHandler(svc *Service) *Handler {
	// 保存业务服务引用并返回 Handler 实例。
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 保存审计服务引用，供 HTTP 接口记录操作审计。
	h.audit = svc
}

// actorFrom 从 HTTP 请求上下文中提取当前登录用户并转换为 space.Actor。
func actorFrom(r *http.Request) space.Actor {
	// 读取认证中间件注入的用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 返回包含用户 ID 与全局角色的操作者结构体。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// List 处理查询代码片段列表的 HTTP 请求。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 声明可选的空间 UUID 指针。
	var spaceID *uuid.UUID
	// 若请求携带非空 space_id 查询参数，则解析为 UUID。
	if raw := strings.TrimSpace(r.URL.Query().Get("space_id")); raw != "" {
		// 解析空间标识字符串。
		parsed, err := uuid.Parse(raw)
		// 非法 UUID 返回 400 错误。
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
			return
		}
		// 保存解析后的空间 ID 地址。
		spaceID = &parsed
	}
	// 获取 URL 查询参数集合。
	q := r.URL.Query()
	// 调用业务服务按筛选条件与空间可见性查询片段列表。
	items, err := h.svc.List(r.Context(), actorFrom(r), spaceID, q.Get("q"), q.Get("category"), q.Get("language"))
	// 服务层返回错误时映射为对应 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 及代码片段列表 JSON。
	httpx.Data(w, http.StatusOK, items)
}

// Create 处理新建代码片段的 HTTP 请求。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 定义新建片段请求体结构。
	var in struct {
		// SpaceID 为片段所属空间 UUID。
		SpaceID uuid.UUID `json:"space_id"`
		// Title 为片段标题。
		Title string `json:"title"`
		// Description 为片段用途说明。
		Description string `json:"description"`
		// Language 为代码或脚本语言标识。
		Language string `json:"language"`
		// Category 为片段业务分类。
		Category string `json:"category"`
		// CommandTemplate 为带可选占位符的命令模板内容。
		CommandTemplate string `json:"command_template"`
		// Tags 为标签字符串列表。
		Tags []string `json:"tags"`
	}
	// 解析 JSON 请求体到输入结构体。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// JSON 格式非法时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务服务创建代码片段。
	sn, err := h.svc.Create(r.Context(), actorFrom(r), in.SpaceID, in.Title, in.Description, in.Language, in.Category, in.CommandTemplate, in.Tags)
	// 服务层返回错误时映射为对应 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录新建命令片段的文档类审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "snippet.create",
		ResourceType: "snippet",
		ResourceID:   sn.ID.String(),
		ResourceName: sn.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "新建命令片段 " + sn.Title,
	})
	// 返回 201 Created 及新建的片段详情。
	httpx.Data(w, http.StatusCreated, sn)
}

// Update 处理更新指定代码片段的 HTTP 请求。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析片段 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// UUID 解析失败时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "片段标识无效")
		return
	}
	// 声明局部更新请求体结构。
	var in UpdateInput
	// 解码 JSON 请求体到更新结构。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// JSON 格式非法时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务服务执行片段更新。
	sn, err := h.svc.Update(r.Context(), actorFrom(r), id, in)
	// 服务层返回错误时映射为对应 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录更新命令片段的文档类审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "snippet.update",
		ResourceType: "snippet",
		ResourceID:   sn.ID.String(),
		ResourceName: sn.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新命令片段 " + sn.Title,
	})
	// 返回 200 OK 及更新后的片段详情。
	httpx.Data(w, http.StatusOK, sn)
}

// Delete 处理删除指定代码片段的 HTTP 请求。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析片段 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// UUID 解析失败时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "片段标识无效")
		return
	}
	// 调用业务服务删除代码片段。
	if err := h.svc.Delete(r.Context(), actorFrom(r), id); err != nil {
		// 服务层返回错误时映射为对应 HTTP 错误响应。
		writeErr(w, r, err)
		return
	}
	// 记录删除命令片段的文档类审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "snippet.delete",
		ResourceType: "snippet",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除命令片段",
	})
	// 返回 200 OK 表示删除成功。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Use 处理代码片段复制使用次数递增的 HTTP 请求。
func (h *Handler) Use(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析片段 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// UUID 解析失败时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "片段标识无效")
		return
	}
	// 调用业务服务递增片段使用次数。
	if err := h.svc.IncrementUse(r.Context(), actorFrom(r), id); err != nil {
		// 服务层返回错误时映射为对应 HTTP 错误响应。
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 表示计数已更新。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// writeErr 将代码片段业务错误统一映射为 HTTP 状态码与错误响应 JSON。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	// 按哨兵错误类型分支输出响应。
	switch {
	case errors.Is(err, ErrNotFound):
		// 片段或空间不存在返回 404。
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "片段或空间不存在")
	case errors.Is(err, ErrForbidden):
		// 无空间写权限返回 403。
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权操作该空间片段")
	case errors.Is(err, ErrInvalid):
		// 标题或命令模板为空返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "标题与命令模板不能为空")
	default:
		// 未预期内部错误记录日志并返回 500。
		slog.Error("snippet error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
