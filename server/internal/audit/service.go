// Package audit 实现审计日志的脱敏、落库、分页查询、导出、概览统计与保留期清理服务。
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/logging"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	rt "github.com/synapwiki/synapwiki/server/internal/platform/runtime"
)

// 审计事件结果常量与分页、导出、字段截断及定时清理阈值配置。
const (
	// OutcomeSuccess 表示操作执行成功。
	OutcomeSuccess = "success"
	// OutcomeFailure 表示操作因异常或错误执行失败。
	OutcomeFailure = "failure"
	// OutcomeDenied 表示操作因权限不足或策略拦截被拒绝。
	OutcomeDenied  = "denied"

	// defaultPageSize 表示分页查询未指定 page_size 时的默认每页条数。
	defaultPageSize = 30
	// maxPageSize 表示分页查询允许的最大每页条数。
	maxPageSize     = 100
	// maxExportRows 表示单次 CSV 导出允许读取的最大审计记录数。
	maxExportRows   = 5000
	// maxUserAgentLen 表示写入审计日志的 User-Agent 最大截断长度。
	maxUserAgentLen = 256
	// maxSummaryLen 表示脱敏后摘要文本的最大截断长度。
	maxSummaryLen   = 500
	// retentionTick 表示后台过期日志清理任务的执行周期（每 24 小时一次）。
	retentionTick   = 24 * time.Hour
)

// CategoryOption 定义筛选元数据中的分类选项。
type CategoryOption struct {
	// Key 表示分类机器标识，与 audit_logs.category 字段值一致。
	Key   string `json:"key"`
	// Label 表示管理后台展示的分类中文名称。
	Label string `json:"label"`
}

// KnownCategories 定义系统支持的审计日志分类枚举列表。
var KnownCategories = []CategoryOption{
	// 账号登录、登出及身份认证相关事件。
	{Key: "auth", Label: "认证与账号"},
	// 令牌签发、吊销及安全策略相关事件。
	{Key: "security", Label: "安全与令牌"},
	// LLM 或向量模型配置变更事件。
	{Key: "model", Label: "模型配置"},
	// 空间创建、修改及成员权限变更事件。
	{Key: "space", Label: "空间与成员"},
	// 文档新建、编辑、删除等操作事件。
	{Key: "document", Label: "文档操作"},
	// 数据备份与恢复相关事件。
	{Key: "backup", Label: "备份与恢复"},
	// 外部集成配置与文档分享相关事件。
	{Key: "integration", Label: "集成与分享"},
	// 审计导出等审计管理自身操作事件。
	{Key: "audit", Label: "审计管理"},
}

// KnownCategoriesForLocale 按请求语言返回审计日志分类枚举列表。
func KnownCategoriesForLocale(locale string) []CategoryOption {
	if httpx.NormalizeLocale(locale) != httpx.LocaleEN {
		return KnownCategories
	}
	return []CategoryOption{
		{Key: "auth", Label: "Auth & Accounts"},
		{Key: "security", Label: "Security & Tokens"},
		{Key: "model", Label: "Model Config"},
		{Key: "space", Label: "Spaces & Members"},
		{Key: "document", Label: "Documents"},
		{Key: "backup", Label: "Backup & Restore"},
		{Key: "integration", Label: "Integrations & Shares"},
		{Key: "audit", Label: "Audit Admin"},
	}
}

// Entry 表示待写入的一条审计事件载荷。
type Entry struct {
	// ActorID 表示操作人用户 UUID；系统任务或匿名请求可为 nil。
	ActorID      *uuid.UUID
	// ActorName 表示操作人展示名或用户名快照。
	ActorName    string
	// ActorRole 表示操作人全局角色快照。
	ActorRole    string
	// Action 表示具体动作标识（如 audit.export）。
	Action       string
	// Category 表示事件所属分类键。
	Category     string
	// ResourceType 表示受影响资源类型（如 document、space、audit_log）。
	ResourceType string
	// ResourceID 表示受影响资源标识字符串。
	ResourceID   string
	// ResourceName 表示受影响资源名称快照。
	ResourceName string
	// Outcome 表示操作结果，取值见 OutcomeSuccess/OutcomeFailure/OutcomeDenied；为空时默认成功。
	Outcome      string
	// IPAddress 表示客户端来源 IP 地址。
	IPAddress    string
	// UserAgent 表示客户端 User-Agent 字符串。
	UserAgent    string
	// RequestID 表示关联的 HTTP 请求追踪 ID。
	RequestID    string
	// Summary 表示面向人类阅读的操作摘要，写入前会自动脱敏与截断。
	Summary      string
	// Details 表示结构化扩展详情，写入前会递归对敏感键与字符串值脱敏。
	Details      map[string]any
}

// RecordView 是返回给管理后台的单条审计记录视图模型。
type RecordView struct {
	// ID 表示审计记录主键 UUID。
	ID           uuid.UUID      `json:"id"`
	// ActorID 表示操作人 UUID；为空时表示无绑定用户。
	ActorID      *uuid.UUID     `json:"actor_id"`
	// ActorName 表示操作人名称快照。
	ActorName    string         `json:"actor_name"`
	// ActorRole 表示操作人角色快照。
	ActorRole    string         `json:"actor_role"`
	// Action 表示动作标识。
	Action       string         `json:"action"`
	// Category 表示分类标识。
	Category     string         `json:"category"`
	// ResourceType 表示目标资源类型。
	ResourceType string         `json:"resource_type"`
	// ResourceID 表示目标资源标识。
	ResourceID   string         `json:"resource_id"`
	// ResourceName 表示目标资源名称快照。
	ResourceName string         `json:"resource_name"`
	// Outcome 表示执行结果（success/failure/denied）。
	Outcome      string         `json:"outcome"`
	// IPAddress 表示客户端来源 IP。
	IPAddress    string         `json:"ip_address"`
	// UserAgent 表示客户端 User-Agent。
	UserAgent    string         `json:"user_agent"`
	// RequestID 表示请求追踪 ID。
	RequestID    string         `json:"request_id"`
	// Summary 表示脱敏后的事件摘要。
	Summary      string         `json:"summary"`
	// Details 表示反序列化后的扩展详情对象，保证非 nil。
	Details      map[string]any `json:"details"`
	// CreatedAt 表示审计事件入库时间。
	CreatedAt    time.Time      `json:"created_at"`
}

// ListFilter 定义审计日志分页查询与导出的筛选条件。
type ListFilter struct {
	// Page 表示目标页码，从 1 开始。
	Page     int
	// PageSize 表示每页返回条数，取值范围 1..maxPageSize。
	PageSize int
	// Category 表示按分类精确筛选，为空时不限制。
	Category string
	// Action 表示按动作精确筛选，为空时不限制。
	Action   string
	// Outcome 表示按结果精确筛选（success/failure/denied），为空时不限制。
	Outcome  string
	// ActorID 表示按操作人 UUID 精确筛选，为 nil 或 Nil UUID 时不限制。
	ActorID  *uuid.UUID
	// Query 表示模糊搜索关键词，匹配操作人名、摘要、资源名、请求 ID 与动作。
	Query    string
	// From 表示起始时间（含），按 UTC 比较；为 nil 时不限下界。
	From     *time.Time
	// To 表示结束时间（含），按 UTC 比较；为 nil 时不限上界。
	To       *time.Time
}

// ListResult 定义审计日志分页查询响应结构。
type ListResult struct {
	// Items 表示当前页审计记录列表。
	Items    []RecordView `json:"items"`
	// Total 表示符合筛选条件的总记录数。
	Total    int64        `json:"total"`
	// Page 表示当前页码（已归一化）。
	Page     int          `json:"page"`
	// PageSize 表示当前每页条数（已归一化）。
	PageSize int          `json:"page_size"`
}

// MetaStats 定义管理后台顶部审计概览统计指标。
type MetaStats struct {
	// Total 表示审计日志表中的历史总条数。
	Total       int64 `json:"total"`
	// Last24Hours 表示近 24 小时内的审计记录数。
	Last24Hours int64 `json:"last_24h"`
	// Last7Days 表示近 7 天内的审计记录数。
	Last7Days   int64 `json:"last_7d"`
	// Failures24h 表示近 24 小时内结果为 failure 或 denied 的记录数。
	Failures24h int64 `json:"failures_24h"`
}

// MetaResult 定义管理后台筛选项元数据与概览统计响应。
type MetaResult struct {
	// Categories 表示预定义的审计分类选项列表。
	Categories []CategoryOption `json:"categories"`
	// Actions 表示库中已出现过的去重动作列表（按字典序最多 200 条）。
	Actions    []string         `json:"actions"`
	// Stats 表示审计记录规模与近 24h 异常统计。
	Stats      MetaStats        `json:"stats"`
}

// Service 负责审计日志的脱敏、落库、查询、导出与保留期清理。
type Service struct {
	// rt 提供运行状态判定与数据库连接池。
	rt            *rt.Runtime
	// retentionDays 表示审计日志保留天数；小于等于 0 时不启用自动清理。
	retentionDays int
}

// NewService 创建审计服务实例。
func NewService(runtime *rt.Runtime, retentionDays int) *Service {
	// 传入负保留天数时回退为默认 180 天，保留 0 作为禁用清理的显式开关。
	if retentionDays < 0 {
		retentionDays = 180
	}
	// 返回配置好的审计服务对象。
	return &Service{rt: runtime, retentionDays: retentionDays}
}

// Record 写入一条审计日志，并同步输出结构化 slog；数据库写入失败时仅记错误日志，不阻断主流程。
func (s *Service) Record(ctx context.Context, entry Entry) {
	// 当上下文非空时，自动从上下文回填缺失的请求追踪与元数据字段。
	if ctx != nil {
		// 缺失 request_id 时从上下文获取。
		if entry.RequestID == "" {
			entry.RequestID = httpx.RequestIDFromContext(ctx)
		}
		// 读取中间件注入的请求元数据快照。
		if meta := httpx.RequestMetaFromContext(ctx); meta != nil {
			// 缺失来源 IP 时取客户端 IP。
			if entry.IPAddress == "" {
				entry.IPAddress = meta.ClientIP
			}
			// 缺失 User-Agent 时取元数据中的 UA。
			if entry.UserAgent == "" {
				entry.UserAgent = meta.Agent
			}
			// 缺失操作人角色时取元数据中的用户角色。
			if entry.ActorRole == "" {
				entry.ActorRole = meta.UserRole
			}
		}
	}
	// 未显式指定执行结果时默认为成功。
	if entry.Outcome == "" {
		entry.Outcome = OutcomeSuccess
	}
	// 对各文本字段执行长度截断，并对摘要额外执行敏感信息脱敏，匹配数据库列宽与安全要求。
	entry.ActorName = logging.Truncate(entry.ActorName, 128)
	entry.ActorRole = logging.Truncate(entry.ActorRole, 32)
	entry.Action = logging.Truncate(entry.Action, 128)
	entry.Category = logging.Truncate(entry.Category, 64)
	entry.ResourceType = logging.Truncate(entry.ResourceType, 64)
	entry.ResourceID = logging.Truncate(entry.ResourceID, 128)
	entry.ResourceName = logging.Truncate(entry.ResourceName, 200)
	entry.IPAddress = logging.Truncate(entry.IPAddress, 64)
	entry.UserAgent = logging.Truncate(entry.UserAgent, maxUserAgentLen)
	entry.RequestID = logging.Truncate(entry.RequestID, 128)
	entry.Summary = logging.Truncate(logging.Redact(entry.Summary), maxSummaryLen)
	// 递归清洗详情对象中的敏感字段键名与字符串值。
	safeDetails := sanitizeDetails(entry.Details)

	// 组装结构化日志键值对切片。
	logArgs := []any{
		"audit_category", entry.Category,
		"audit_action", entry.Action,
		"outcome", entry.Outcome,
		"resource_type", entry.ResourceType,
		"resource_id", entry.ResourceID,
		"actor_role", entry.ActorRole,
		"ip", entry.IPAddress,
		"request_id", entry.RequestID,
		"summary", entry.Summary,
	}
	// 若存在操作人 UUID，则附加 actor_id 字段。
	if entry.ActorID != nil {
		logArgs = append(logArgs, "actor_id", entry.ActorID.String())
	}
	// 成功事件按 Info 级别记录，失败或拒绝事件按 Warn 级别记录。
	if entry.Outcome == OutcomeSuccess {
		slog.Info("audit", logArgs...)
	} else {
		slog.Warn("audit", logArgs...)
	}

	// 服务未初始化、运行时未就绪或连接池为空时仅保留 slog 输出，直接跳过入库。
	if s == nil || s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	// 若提供了有效操作人 ID 但缺少名称快照，则查 users 表补全展示名或用户名。
	if entry.ActorID != nil && *entry.ActorID != uuid.Nil && entry.ActorName == "" {
		// 暂存数据库查询得到的展示名与用户名。
		var displayName, username string
		// 查询失败时静默忽略，不阻碍后续审计入库。
		if err := s.rt.Pool().QueryRow(ctx, `SELECT COALESCE(display_name, ''), COALESCE(username, '') FROM users WHERE id = $1`, *entry.ActorID).Scan(&displayName, &username); err == nil {
			// 优先采用非空白的 display_name，否则回退为 username。
			if strings.TrimSpace(displayName) != "" {
				entry.ActorName = displayName
			} else {
				entry.ActorName = username
			}
		}
	}
	// 将脱敏后的详情 map 序列化为 JSON 字节。
	detailsBytes, err := json.Marshal(safeDetails)
	// 序列化异常或结果为空时兜底为空 JSON 对象。
	if err != nil || len(detailsBytes) == 0 {
		detailsBytes = []byte(`{}`)
	}
	// 仅在 ActorID 非 nil 且非全零 UUID 时传实际值，否则保持 nil 以便入库为 NULL。
	var actorID any
	if entry.ActorID != nil && *entry.ActorID != uuid.Nil {
		actorID = *entry.ActorID
	}
	// 脱离请求取消信号并设置 3 秒独立写超时，确保响应结束时审计写入仍能完成。
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	// 函数退出前释放超时上下文资源。
	defer cancel()
	// 向 audit_logs 表插入单条审计记录。
	if _, err := s.rt.Pool().Exec(writeCtx, `
		INSERT INTO audit_logs (
			actor_id, actor_name, actor_role, action, category,
			resource_type, resource_id, resource_name, outcome,
			ip_address, user_agent, request_id, summary, details
		)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
	`,
		actorID, entry.ActorName, entry.ActorRole, entry.Action, entry.Category,
		entry.ResourceType, entry.ResourceID, entry.ResourceName, entry.Outcome,
		entry.IPAddress, entry.UserAgent, entry.RequestID, entry.Summary, detailsBytes,
	); err != nil {
		// 数据库写入失败时记录错误日志，不向上抛出以保护业务主流程。
		slog.Error("write audit log failed",
			"audit_action", entry.Action,
			"request_id", entry.RequestID,
			"err", err,
		)
	}
}

// RecordFromRequest 自动补全 HTTP 请求中的操作人、来源 IP、UA 与 request_id 后写入审计。
func (s *Service) RecordFromRequest(r *http.Request, entry Entry) {
	// 服务实例为空时直接返回，防止空指针解引用。
	if s == nil {
		return
	}
	// 当请求对象为空时默认使用后台上下文。
	var ctx context.Context = context.Background()
	// 请求非空时从中提取上下文与身份、网络信息。
	if r != nil {
		// 切换为当前 HTTP 请求上下文。
		ctx = r.Context()
		// 若请求已通过认证中间件注入用户信息，则按缺失情况逐项补齐。
		if user, ok := middleware.UserFrom(ctx); ok {
			// 未指定 ActorID 且用户 ID 有效时拷贝一份 UUID 指针避免引用局部变量风险。
			if entry.ActorID == nil && user.ID != uuid.Nil {
				id := user.ID
				entry.ActorID = &id
			}
			// 缺失角色时使用用户当前全局角色。
			if entry.ActorRole == "" {
				entry.ActorRole = user.Role
			}
			// 缺失操作人名称时优先取 DisplayName，其次取 Username。
			if entry.ActorName == "" {
				if strings.TrimSpace(user.DisplayName) != "" {
					entry.ActorName = user.DisplayName
				} else if strings.TrimSpace(user.Username) != "" {
					entry.ActorName = user.Username
				}
			}
		}
		// 缺失客户端 IP 时调用中间件方法解析真实 IP。
		if entry.IPAddress == "" {
			entry.IPAddress = middleware.ClientIP(r)
		}
		// 缺失 User-Agent 时读取请求头。
		if entry.UserAgent == "" {
			entry.UserAgent = r.UserAgent()
		}
		// 缺失请求 ID 时从请求中提取。
		if entry.RequestID == "" {
			entry.RequestID = httpx.RequestIDFrom(r)
		}
	}
	// 委托 Record 完成脱敏、slog 输出与数据库写入。
	s.Record(ctx, entry)
}

// StartRetentionCleaner 启动后台协程按日清理超过保留期的审计日志；retentionDays <= 0 时不启用清理。
func (s *Service) StartRetentionCleaner(ctx context.Context) {
	// 服务为空或保留期未启用（<= 0）时直接返回。
	if s == nil || s.retentionDays <= 0 {
		return
	}
	// 启动后台清理协程，生命周期随 ctx 取消而退出。
	go func() {
		// 进程启动后延迟 2 分钟再执行首次清理，避开启动高峰。
		select {
		case <-ctx.Done():
			// 等待期间若已收到退出信号则直接结束协程。
			return
		case <-time.After(2 * time.Minute):
		}
		// 立即执行一次过期审计日志清理。
		s.cleanupExpired(ctx)
		// 创建每 24 小时触发一次的定时器。
		ticker := time.NewTicker(retentionTick)
		// 协程退出时停止定时器释放资源。
		defer ticker.Stop()
		// 持续监听取消信号与周期性清理事件。
		for {
			select {
			case <-ctx.Done():
				// 收到上下文取消信号后退出后台循环。
				return
			case <-ticker.C:
				// 每个周期执行一次保留期清理。
				s.cleanupExpired(ctx)
			}
		}
	}()
}

// cleanupExpired 删除创建时间早于 retentionDays 天前的过期审计日志。
func (s *Service) cleanupExpired(ctx context.Context) {
	// 运行时或数据库连接池未就绪时跳过本轮清理。
	if s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	// 计算 UTC 基准下的清理截止时间点。
	cutoff := time.Now().UTC().AddDate(0, 0, -s.retentionDays)
	// 执行按时间截止点的批量删除 SQL。
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM audit_logs WHERE created_at < $1`, cutoff)
	if err != nil {
		// 清理失败时记录告警日志，等待下个周期重试。
		slog.Warn("audit retention cleanup failed", "retention_days", s.retentionDays, "err", err)
		return
	}
	// 实际删除了记录时输出 Info 日志记录清理行数。
	if tag.RowsAffected() > 0 {
		slog.Info("audit retention cleanup completed", "deleted_rows", tag.RowsAffected(), "retention_days", s.retentionDays)
	}
}

// NormalizeFilter 归一化分页参数并去除文本筛选字段首尾空白。
func NormalizeFilter(f ListFilter) ListFilter {
	// 页码小于 1 时重置为第 1 页。
	if f.Page < 1 {
		f.Page = 1
	}
	// 每页条数未设置或小于 1 时使用默认值。
	if f.PageSize < 1 {
		f.PageSize = defaultPageSize
	}
	// 每页条数超过上限时钳制为 maxPageSize。
	if f.PageSize > maxPageSize {
		f.PageSize = maxPageSize
	}
	// 去除分类、动作、结果及搜索词首尾空白字符。
	f.Category = strings.TrimSpace(f.Category)
	f.Action = strings.TrimSpace(f.Action)
	f.Outcome = strings.TrimSpace(f.Outcome)
	f.Query = strings.TrimSpace(f.Query)
	// 返回归一化后的筛选条件副本。
	return f
}

// buildWhereClause 根据归一化筛选条件动态拼装参数化 SQL WHERE 子句与绑定参数切片。
func buildWhereClause(f ListFilter) (string, []any) {
	// 初始放入恒真条件 1=1，便于后续统一用 AND 拼接。
	clauses := []string{"1=1"}
	// 预分配容量为 8 的参数切片，减少动态扩容次数。
	args := make([]any, 0, 8)
	// add 闭包用于追加参数值并生成带正确序号占位符的条件表达式。
	add := func(expr string, val any) {
		args = append(args, val)
		clauses = append(clauses, fmt.Sprintf(expr, len(args)))
	}
	// 若指定了分类，追加 category 等值过滤条件。
	if f.Category != "" {
		add("category = $%d", f.Category)
	}
	// 若指定了动作，追加 action 等值过滤条件。
	if f.Action != "" {
		add("action = $%d", f.Action)
	}
	// 若指定了结果，追加 outcome 等值过滤条件。
	if f.Outcome != "" {
		add("outcome = $%d", f.Outcome)
	}
	// 若指定了有效的操作人 UUID，追加 actor_id 过滤条件。
	if f.ActorID != nil && *f.ActorID != uuid.Nil {
		add("actor_id = $%d", *f.ActorID)
	}
	// 若指定了起始时间，转换为 UTC 后追加下界过滤。
	if f.From != nil {
		add("created_at >= $%d", f.From.UTC())
	}
	// 若指定了结束时间，转换为 UTC 后追加上界过滤。
	if f.To != nil {
		add("created_at <= $%d", f.To.UTC())
	}
	// 若指定了模糊搜索词，对多列执行转义后的大小写不敏感 ILIKE 匹配。
	if f.Query != "" {
		// 先转义 LIKE 通配符再包裹百分号实现子串匹配。
		pattern := "%" + escapeLike(f.Query) + "%"
		// 将匹配模式作为单个参数复用。
		args = append(args, pattern)
		// 记录该模式对应的 PostgreSQL 占位符序号。
		idx := len(args)
		// 拼接覆盖操作人名、摘要、资源名、请求 ID 与动作的 OR 组合条件。
		clauses = append(clauses, fmt.Sprintf(
			"(actor_name ILIKE $%d ESCAPE '\\' OR summary ILIKE $%d ESCAPE '\\' OR resource_name ILIKE $%d ESCAPE '\\' OR request_id ILIKE $%d ESCAPE '\\' OR action ILIKE $%d ESCAPE '\\')",
			idx, idx, idx, idx, idx,
		))
	}
	// 使用 AND 连接所有子句并返回参数切片。
	return strings.Join(clauses, " AND "), args
}

// escapeLike 转义 SQL LIKE/ILIKE 模式中的反斜杠、百分号和下划线字符。
func escapeLike(raw string) string {
	// 构造替换器，按字面匹配转义特殊通配符。
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	// 返回转义后的安全模式片段。
	return r.Replace(raw)
}

// List 分页查询符合条件的审计日志列表及总数。
func (s *Service) List(ctx context.Context, filter ListFilter) (ListResult, error) {
	// 先归一化分页与文本筛选字段。
	f := NormalizeFilter(filter)
	// 构建参数化 WHERE 子句与绑定参数。
	where, args := buildWhereClause(f)

	// 保存符合筛选条件的记录总数。
	var total int64
	// 构造统计总数的 SQL 语句。
	countSQL := `SELECT COUNT(*) FROM audit_logs WHERE ` + where
	// 执行总数统计查询。
	if err := s.rt.Pool().QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		// 查询失败时返回零值结果与错误。
		return ListResult{}, err
	}

	// 计算当前页偏移量。
	offset := (f.Page - 1) * f.PageSize
	// 基于原参数切片复制并追加 LIMIT 与 OFFSET 参数，避免污染 args 底层数组。
	listArgs := append(append([]any{}, args...), f.PageSize, offset)
	// 构造按时间与 ID 倒序的分页列表查询 SQL。
	listSQL := fmt.Sprintf(`
		SELECT id, actor_id, actor_name, actor_role, action, category,
		       resource_type, resource_id, resource_name, outcome,
		       ip_address, user_agent, request_id, summary, details, created_at
		FROM audit_logs
		WHERE %s
		ORDER BY created_at DESC, id DESC
		LIMIT $%d OFFSET $%d
	`, where, len(args)+1, len(args)+2)

	// 执行分页记录查询。
	rows, err := s.rt.Pool().Query(ctx, listSQL, listArgs...)
	if err != nil {
		// 查询失败时返回零值结果与错误。
		return ListResult{}, err
	}
	// 函数退出前关闭结果集释放数据库连接。
	defer rows.Close()

	// 逐行扫描并反序列化审计记录。
	items, err := scanRecords(rows)
	if err != nil {
		// 扫描或迭代错误时直接返回。
		return ListResult{}, err
	}
	// 返回包含记录列表、总数和归一化分页信息的结果。
	return ListResult{
		Items:    items,
		Total:    total,
		Page:     f.Page,
		PageSize: f.PageSize,
	}, nil
}

// ListForExport 查询最多 maxExportRows 条符合筛选条件的审计日志供 CSV 导出使用。
func (s *Service) ListForExport(ctx context.Context, filter ListFilter) ([]RecordView, error) {
	// 归一化筛选条件。
	f := NormalizeFilter(filter)
	// 构建参数化 WHERE 子句与绑定参数。
	where, args := buildWhereClause(f)
	// 在参数末尾追加导出行数上限。
	args = append(args, maxExportRows)
	// 构造按时间与 ID 倒序的限流导出查询 SQL。
	sqlText := fmt.Sprintf(`
		SELECT id, actor_id, actor_name, actor_role, action, category,
		       resource_type, resource_id, resource_name, outcome,
		       ip_address, user_agent, request_id, summary, details, created_at
		FROM audit_logs
		WHERE %s
		ORDER BY created_at DESC, id DESC
		LIMIT $%d
	`, where, len(args))
	// 执行导出查询。
	rows, err := s.rt.Pool().Query(ctx, sqlText, args...)
	if err != nil {
		// 查询失败时返回错误。
		return nil, err
	}
	// 函数返回前关闭结果集。
	defer rows.Close()
	// 复用公共扫描逻辑转换结果行。
	return scanRecords(rows)
}

// rowScanner 抽象 pgx.Rows 的行迭代与扫描接口，便于复用及单元测试替身注入。
type rowScanner interface {
	// Next 将游标推进到下一行，若存在更多行返回 true。
	Next() bool
	// Scan 将当前行各列值读取到目标指针。
	Scan(dest ...any) error
	// Err 返回迭代过程中遇到的错误。
	Err() error
}

// scanRecords 将查询结果行批量扫描为 RecordView 切片，并反序列化 details JSON 字段。
func scanRecords(rows rowScanner) ([]RecordView, error) {
	// 初始化非 nil 空切片，保证 JSON 序列化输出 [] 而非 null。
	items := []RecordView{}
	// 逐行读取审计记录。
	for rows.Next() {
		// 声明单行目标结构及 details 原始字节切片。
		var (
			item       RecordView
			rawDetails []byte
		)
		// 按 SELECT 列顺序扫描字段值。
		if err := rows.Scan(
			&item.ID, &item.ActorID, &item.ActorName, &item.ActorRole,
			&item.Action, &item.Category, &item.ResourceType, &item.ResourceID,
			&item.ResourceName, &item.Outcome, &item.IPAddress, &item.UserAgent,
			&item.RequestID, &item.Summary, &rawDetails, &item.CreatedAt,
		); err != nil {
			// 单行扫描失败立即终止并返回错误。
			return nil, err
		}
		// 预先初始化空 map，防止反序列化为空或失败时对外出现 nil。
		item.Details = map[string]any{}
		// 若数据库返回了非空 JSON 字节，则尝试反序列化到 Details，忽略异常避免单条脏数据阻断整页。
		if len(rawDetails) > 0 {
			_ = json.Unmarshal(rawDetails, &item.Details)
		}
		// 将解析完成的记录追加到结果切片。
		items = append(items, item)
	}
	// 返回切片及迭代收尾错误。
	return items, rows.Err()
}

// Meta 返回管理后台所需的分类列表、已出现动作集合与概览统计指标。
func (s *Service) Meta(ctx context.Context) (MetaResult, error) {
	// 初始化包含预定义分类和空动作切片的响应结构。
	res := MetaResult{
		Categories: KnownCategories,
		Actions:    []string{},
	}
	// 取当前 UTC 时间作为 24h 与 7d 窗口计算基准。
	now := time.Now().UTC()
	// 单条 SQL 使用 FILTER 子句聚合总量、近 24h、近 7d 及近 24h 异常数。
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE created_at >= $1),
			COUNT(*) FILTER (WHERE created_at >= $2),
			COUNT(*) FILTER (WHERE created_at >= $1 AND outcome IN ('failure', 'denied'))
		FROM audit_logs
	`, now.Add(-24*time.Hour), now.Add(-7*24*time.Hour)).Scan(
		&res.Stats.Total, &res.Stats.Last24Hours, &res.Stats.Last7Days, &res.Stats.Failures24h,
	); err != nil {
		// 统计查询失败时返回错误。
		return MetaResult{}, err
	}

	// 查询库中已出现的非空去重动作名，按字典序最多取 200 项。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT DISTINCT action FROM audit_logs WHERE action <> '' ORDER BY action ASC LIMIT 200
	`)
	if err != nil {
		// 查询失败时返回错误。
		return MetaResult{}, err
	}
	// 函数退出前关闭结果集。
	defer rows.Close()
	// 逐行收集动作名称。
	for rows.Next() {
		// 暂存当前行的动作标识字符串。
		var act string
		// 扫描动作列值。
		if err := rows.Scan(&act); err != nil {
			return MetaResult{}, err
		}
		// 追加到动作列表。
		res.Actions = append(res.Actions, act)
	}
	// 返回元数据结果及结果集迭代错误。
	return res, rows.Err()
}

// reSensitiveKey 匹配需要整键脱敏的敏感字段名（大小写不敏感）。
var reSensitiveKey = regexp.MustCompile(`(?i)(password|passwd|secret|api[_-]?key|access[_-]?token|refresh[_-]?token|^token$|passphrase|dsn|database_url|authorization|cookie)`)

// sanitizeDetails 递归脱敏详情 map，敏感键直接替换为 [REDACTED]，其余值交由 sanitizeValue 处理。
func sanitizeDetails(details map[string]any) map[string]any {
	// 空或 nil map 直接返回新的空 map，避免调用方拿到 nil。
	if len(details) == 0 {
		return map[string]any{}
	}
	// 预分配与输入等容的新 map，避免原地修改调用方传入对象。
	out := make(map[string]any, len(details))
	// 遍历每个键值对执行敏感键检测与递归清洗。
	for k, v := range details {
		// 命中敏感键正则时直接替换为脱敏占位符。
		if reSensitiveKey.MatchString(k) {
			out[k] = "[REDACTED]"
			continue
		}
		// 非敏感键的值继续做递归脱敏与截断处理。
		out[k] = sanitizeValue(v)
	}
	// 返回脱敏后的新 map。
	return out
}

// sanitizeValue 按动态类型递归清洗字符串、嵌套 map 与切片元素中的敏感信息。
func sanitizeValue(v any) any {
	// 根据值的实际类型分派脱敏策略。
	switch val := v.(type) {
	case string:
		// 字符串值先做敏感模式脱敏再截断为最多 500 字符。
		return logging.Truncate(logging.Redact(val), 500)
	case map[string]any:
		// 嵌套对象递归调用 sanitizeDetails。
		return sanitizeDetails(val)
	case []any:
		// 切片按原长度构造副本并逐元素递归脱敏。
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = sanitizeValue(item)
		}
		return out
	default:
		// 数字、布尔、nil 等标量值原样保留。
		return val
	}
}

// ParseFilterFromQuery 从 HTTP 查询参数解析并校验审计日志筛选条件。
func ParseFilterFromQuery(r *http.Request) (ListFilter, error) {
	// 提取 URL 查询参数集合。
	q := r.URL.Query()
	// 初始化筛选结构体。
	var f ListFilter
	// 解析可选页码参数 page（必须为 >= 1 的整数）。
	if raw := strings.TrimSpace(q.Get("page")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return f, fmt.Errorf("invalid page")
		}
		f.Page = n
	}
	// 解析可选每页条数参数 page_size（必须位于 1..maxPageSize）。
	if raw := strings.TrimSpace(q.Get("page_size")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxPageSize {
			return f, fmt.Errorf("invalid page_size")
		}
		f.PageSize = n
	}
	// 读取并裁剪分类、动作与结果字符串参数。
	f.Category = strings.TrimSpace(q.Get("category"))
	f.Action = strings.TrimSpace(q.Get("action"))
	f.Outcome = strings.TrimSpace(q.Get("outcome"))
	// 校验 outcome 若非空则必须属于预定义结果枚举。
	if f.Outcome != "" && f.Outcome != OutcomeSuccess && f.Outcome != OutcomeFailure && f.Outcome != OutcomeDenied {
		return f, fmt.Errorf("invalid outcome")
	}
	// 解析可选操作人 UUID 参数 actor_id。
	if raw := strings.TrimSpace(q.Get("actor_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return f, fmt.Errorf("invalid actor_id")
		}
		f.ActorID = &id
	}
	// 读取并裁剪模糊搜索关键词 q。
	f.Query = strings.TrimSpace(q.Get("q"))
	// 解析可选起始时间参数 from（纯日期取当日 00:00:00）。
	if raw := strings.TrimSpace(q.Get("from")); raw != "" {
		t, err := parseQueryTime(raw, false)
		if err != nil {
			return f, fmt.Errorf("invalid from")
		}
		f.From = &t
	}
	// 解析可选结束时间参数 to（纯日期扩展至当日最后一纳秒）。
	if raw := strings.TrimSpace(q.Get("to")); raw != "" {
		t, err := parseQueryTime(raw, true)
		if err != nil {
			return f, fmt.Errorf("invalid to")
		}
		f.To = &t
	}
	// 统一归一化默认值后返回筛选条件。
	return NormalizeFilter(f), nil
}

// parseQueryTime 解析查询时间字符串，支持 RFC3339 时间戳或 YYYY-MM-DD 纯日期格式。
func parseQueryTime(raw string, endOfDay bool) (time.Time, error) {
	// 优先尝试按完整 RFC3339 时间戳解析。
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	// 其次尝试按 YYYY-MM-DD 纯日期格式解析。
	if d, err := time.Parse("2006-01-02", raw); err == nil {
		// 作为结束边界时推进至当日 23:59:59.999999999。
		if endOfDay {
			return d.Add(24*time.Hour - time.Nanosecond), nil
		}
		// 作为起始边界时返回当日零点。
		return d, nil
	}
	// 两种格式均不匹配时返回不支持格式错误。
	return time.Time{}, fmt.Errorf("unsupported time format")
}
