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

const (
	OutcomeSuccess = "success"
	OutcomeFailure = "failure"
	OutcomeDenied  = "denied"

	defaultPageSize = 30
	maxPageSize     = 100
	maxExportRows   = 5000
	maxUserAgentLen = 256
	maxSummaryLen   = 500
	retentionTick   = 24 * time.Hour
)

// CategoryOption 定义筛选元数据中的分类选项。
type CategoryOption struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// KnownCategories 定义审计日志分类枚举。
var KnownCategories = []CategoryOption{
	{Key: "auth", Label: "认证与账号"},
	{Key: "security", Label: "安全与令牌"},
	{Key: "model", Label: "模型配置"},
	{Key: "space", Label: "空间与成员"},
	{Key: "document", Label: "文档操作"},
	{Key: "backup", Label: "备份与恢复"},
	{Key: "integration", Label: "集成与分享"},
	{Key: "audit", Label: "审计管理"},
}

// Entry 表示待写入的一条审计事件。
type Entry struct {
	ActorID      *uuid.UUID
	ActorName    string
	ActorRole    string
	Action       string
	Category     string
	ResourceType string
	ResourceID   string
	ResourceName string
	Outcome      string
	IPAddress    string
	UserAgent    string
	RequestID    string
	Summary      string
	Details      map[string]any
}

// RecordView 是返回给管理后台的单条审计记录。
type RecordView struct {
	ID           uuid.UUID      `json:"id"`
	ActorID      *uuid.UUID     `json:"actor_id"`
	ActorName    string         `json:"actor_name"`
	ActorRole    string         `json:"actor_role"`
	Action       string         `json:"action"`
	Category     string         `json:"category"`
	ResourceType string         `json:"resource_type"`
	ResourceID   string         `json:"resource_id"`
	ResourceName string         `json:"resource_name"`
	Outcome      string         `json:"outcome"`
	IPAddress    string         `json:"ip_address"`
	UserAgent    string         `json:"user_agent"`
	RequestID    string         `json:"request_id"`
	Summary      string         `json:"summary"`
	Details      map[string]any `json:"details"`
	CreatedAt    time.Time      `json:"created_at"`
}

// ListFilter 定义审计日志查询筛选条件。
type ListFilter struct {
	Page     int
	PageSize int
	Category string
	Action   string
	Outcome  string
	ActorID  *uuid.UUID
	Query    string
	From     *time.Time
	To       *time.Time
}

// ListResult 定义分页查询结果。
type ListResult struct {
	Items    []RecordView `json:"items"`
	Total    int64        `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"page_size"`
}

// MetaStats 定义管理后台顶部概览统计。
type MetaStats struct {
	Total       int64 `json:"total"`
	Last24Hours int64 `json:"last_24h"`
	Last7Days   int64 `json:"last_7d"`
	Failures24h int64 `json:"failures_24h"`
}

// MetaResult 定义筛选项与概览统计响应。
type MetaResult struct {
	Categories []CategoryOption `json:"categories"`
	Actions    []string         `json:"actions"`
	Stats      MetaStats        `json:"stats"`
}

// Service 负责审计日志落库、查询、导出与保留期清理。
type Service struct {
	rt            *rt.Runtime
	retentionDays int
}

// NewService 创建审计服务。
func NewService(runtime *rt.Runtime, retentionDays int) *Service {
	if retentionDays < 0 {
		retentionDays = 180
	}
	return &Service{rt: runtime, retentionDays: retentionDays}
}

// Record 写入一条审计日志，并同步输出结构化 slog；数据库写入失败时仅记错误日志，不阻断主流程。
func (s *Service) Record(ctx context.Context, entry Entry) {
	if ctx != nil {
		if entry.RequestID == "" {
			entry.RequestID = httpx.RequestIDFromContext(ctx)
		}
		if meta := httpx.RequestMetaFromContext(ctx); meta != nil {
			if entry.IPAddress == "" {
				entry.IPAddress = meta.ClientIP
			}
			if entry.UserAgent == "" {
				entry.UserAgent = meta.Agent
			}
			if entry.ActorRole == "" {
				entry.ActorRole = meta.UserRole
			}
		}
	}
	if entry.Outcome == "" {
		entry.Outcome = OutcomeSuccess
	}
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
	safeDetails := sanitizeDetails(entry.Details)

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
	if entry.ActorID != nil {
		logArgs = append(logArgs, "actor_id", entry.ActorID.String())
	}
	if entry.Outcome == OutcomeSuccess {
		slog.Info("audit", logArgs...)
	} else {
		slog.Warn("audit", logArgs...)
	}

	if s == nil || s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	if entry.ActorID != nil && *entry.ActorID != uuid.Nil && entry.ActorName == "" {
		var displayName, username string
		if err := s.rt.Pool().QueryRow(ctx, `SELECT COALESCE(display_name, ''), COALESCE(username, '') FROM users WHERE id = $1`, *entry.ActorID).Scan(&displayName, &username); err == nil {
			if strings.TrimSpace(displayName) != "" {
				entry.ActorName = displayName
			} else {
				entry.ActorName = username
			}
		}
	}
	detailsBytes, err := json.Marshal(safeDetails)
	if err != nil || len(detailsBytes) == 0 {
		detailsBytes = []byte(`{}`)
	}
	var actorID any
	if entry.ActorID != nil && *entry.ActorID != uuid.Nil {
		actorID = *entry.ActorID
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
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
		slog.Error("write audit log failed",
			"audit_action", entry.Action,
			"request_id", entry.RequestID,
			"err", err,
		)
	}
}

// RecordFromRequest 自动补全请求中的操作人、来源 IP、UA 与 request_id 后写入审计。
func (s *Service) RecordFromRequest(r *http.Request, entry Entry) {
	if s == nil {
		return
	}
	var ctx context.Context = context.Background()
	if r != nil {
		ctx = r.Context()
		if user, ok := middleware.UserFrom(ctx); ok {
			if entry.ActorID == nil && user.ID != uuid.Nil {
				id := user.ID
				entry.ActorID = &id
			}
			if entry.ActorRole == "" {
				entry.ActorRole = user.Role
			}
			if entry.ActorName == "" {
				if strings.TrimSpace(user.DisplayName) != "" {
					entry.ActorName = user.DisplayName
				} else if strings.TrimSpace(user.Username) != "" {
					entry.ActorName = user.Username
				}
			}
		}
		if entry.IPAddress == "" {
			entry.IPAddress = middleware.ClientIP(r)
		}
		if entry.UserAgent == "" {
			entry.UserAgent = r.UserAgent()
		}
		if entry.RequestID == "" {
			entry.RequestID = httpx.RequestIDFrom(r)
		}
	}
	s.Record(ctx, entry)
}

// StartRetentionCleaner 按日清理超过保留期的审计日志；retentionDays <= 0 时不启用清理。
func (s *Service) StartRetentionCleaner(ctx context.Context) {
	if s == nil || s.retentionDays <= 0 {
		return
	}
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Minute):
		}
		s.cleanupExpired(ctx)
		ticker := time.NewTicker(retentionTick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.cleanupExpired(ctx)
			}
		}
	}()
}

func (s *Service) cleanupExpired(ctx context.Context) {
	if s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -s.retentionDays)
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM audit_logs WHERE created_at < $1`, cutoff)
	if err != nil {
		slog.Warn("audit retention cleanup failed", "retention_days", s.retentionDays, "err", err)
		return
	}
	if tag.RowsAffected() > 0 {
		slog.Info("audit retention cleanup completed", "deleted_rows", tag.RowsAffected(), "retention_days", s.retentionDays)
	}
}

// NormalizeFilter 归一化分页与筛选参数。
func NormalizeFilter(f ListFilter) ListFilter {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 {
		f.PageSize = defaultPageSize
	}
	if f.PageSize > maxPageSize {
		f.PageSize = maxPageSize
	}
	f.Category = strings.TrimSpace(f.Category)
	f.Action = strings.TrimSpace(f.Action)
	f.Outcome = strings.TrimSpace(f.Outcome)
	f.Query = strings.TrimSpace(f.Query)
	return f
}

func buildWhereClause(f ListFilter) (string, []any) {
	clauses := []string{"1=1"}
	args := make([]any, 0, 8)
	add := func(expr string, val any) {
		args = append(args, val)
		clauses = append(clauses, fmt.Sprintf(expr, len(args)))
	}
	if f.Category != "" {
		add("category = $%d", f.Category)
	}
	if f.Action != "" {
		add("action = $%d", f.Action)
	}
	if f.Outcome != "" {
		add("outcome = $%d", f.Outcome)
	}
	if f.ActorID != nil && *f.ActorID != uuid.Nil {
		add("actor_id = $%d", *f.ActorID)
	}
	if f.From != nil {
		add("created_at >= $%d", f.From.UTC())
	}
	if f.To != nil {
		add("created_at <= $%d", f.To.UTC())
	}
	if f.Query != "" {
		pattern := "%" + escapeLike(f.Query) + "%"
		args = append(args, pattern)
		idx := len(args)
		clauses = append(clauses, fmt.Sprintf(
			"(actor_name ILIKE $%d ESCAPE '\\' OR summary ILIKE $%d ESCAPE '\\' OR resource_name ILIKE $%d ESCAPE '\\' OR request_id ILIKE $%d ESCAPE '\\' OR action ILIKE $%d ESCAPE '\\')",
			idx, idx, idx, idx, idx,
		))
	}
	return strings.Join(clauses, " AND "), args
}

func escapeLike(raw string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(raw)
}

// List 分页查询审计日志。
func (s *Service) List(ctx context.Context, filter ListFilter) (ListResult, error) {
	f := NormalizeFilter(filter)
	where, args := buildWhereClause(f)

	var total int64
	countSQL := `SELECT COUNT(*) FROM audit_logs WHERE ` + where
	if err := s.rt.Pool().QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return ListResult{}, err
	}

	offset := (f.Page - 1) * f.PageSize
	listArgs := append(append([]any{}, args...), f.PageSize, offset)
	listSQL := fmt.Sprintf(`
		SELECT id, actor_id, actor_name, actor_role, action, category,
		       resource_type, resource_id, resource_name, outcome,
		       ip_address, user_agent, request_id, summary, details, created_at
		FROM audit_logs
		WHERE %s
		ORDER BY created_at DESC, id DESC
		LIMIT $%d OFFSET $%d
	`, where, len(args)+1, len(args)+2)

	rows, err := s.rt.Pool().Query(ctx, listSQL, listArgs...)
	if err != nil {
		return ListResult{}, err
	}
	defer rows.Close()

	items, err := scanRecords(rows)
	if err != nil {
		return ListResult{}, err
	}
	return ListResult{
		Items:    items,
		Total:    total,
		Page:     f.Page,
		PageSize: f.PageSize,
	}, nil
}

// ListForExport 查询最多 maxExportRows 条符合筛选条件的审计日志供 CSV 导出。
func (s *Service) ListForExport(ctx context.Context, filter ListFilter) ([]RecordView, error) {
	f := NormalizeFilter(filter)
	where, args := buildWhereClause(f)
	args = append(args, maxExportRows)
	sqlText := fmt.Sprintf(`
		SELECT id, actor_id, actor_name, actor_role, action, category,
		       resource_type, resource_id, resource_name, outcome,
		       ip_address, user_agent, request_id, summary, details, created_at
		FROM audit_logs
		WHERE %s
		ORDER BY created_at DESC, id DESC
		LIMIT $%d
	`, where, len(args))
	rows, err := s.rt.Pool().Query(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRecords(rows)
}

type rowScanner interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}

func scanRecords(rows rowScanner) ([]RecordView, error) {
	items := []RecordView{}
	for rows.Next() {
		var (
			item       RecordView
			rawDetails []byte
		)
		if err := rows.Scan(
			&item.ID, &item.ActorID, &item.ActorName, &item.ActorRole,
			&item.Action, &item.Category, &item.ResourceType, &item.ResourceID,
			&item.ResourceName, &item.Outcome, &item.IPAddress, &item.UserAgent,
			&item.RequestID, &item.Summary, &rawDetails, &item.CreatedAt,
		); err != nil {
			return nil, err
		}
		item.Details = map[string]any{}
		if len(rawDetails) > 0 {
			_ = json.Unmarshal(rawDetails, &item.Details)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// Meta 返回筛选元数据与概览统计。
func (s *Service) Meta(ctx context.Context) (MetaResult, error) {
	res := MetaResult{
		Categories: KnownCategories,
		Actions:    []string{},
	}
	now := time.Now().UTC()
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
		return MetaResult{}, err
	}

	rows, err := s.rt.Pool().Query(ctx, `
		SELECT DISTINCT action FROM audit_logs WHERE action <> '' ORDER BY action ASC LIMIT 200
	`)
	if err != nil {
		return MetaResult{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var act string
		if err := rows.Scan(&act); err != nil {
			return MetaResult{}, err
		}
		res.Actions = append(res.Actions, act)
	}
	return res, rows.Err()
}

var reSensitiveKey = regexp.MustCompile(`(?i)(password|passwd|secret|api[_-]?key|access[_-]?token|refresh[_-]?token|^token$|passphrase|dsn|database_url|authorization|cookie)`)

func sanitizeDetails(details map[string]any) map[string]any {
	if len(details) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(details))
	for k, v := range details {
		if reSensitiveKey.MatchString(k) {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = sanitizeValue(v)
	}
	return out
}

func sanitizeValue(v any) any {
	switch val := v.(type) {
	case string:
		return logging.Truncate(logging.Redact(val), 500)
	case map[string]any:
		return sanitizeDetails(val)
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = sanitizeValue(item)
		}
		return out
	default:
		return val
	}
}

// ParseFilterFromQuery 从 HTTP 查询参数解析筛选条件。
func ParseFilterFromQuery(r *http.Request) (ListFilter, error) {
	q := r.URL.Query()
	var f ListFilter
	if raw := strings.TrimSpace(q.Get("page")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return f, fmt.Errorf("invalid page")
		}
		f.Page = n
	}
	if raw := strings.TrimSpace(q.Get("page_size")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxPageSize {
			return f, fmt.Errorf("invalid page_size")
		}
		f.PageSize = n
	}
	f.Category = strings.TrimSpace(q.Get("category"))
	f.Action = strings.TrimSpace(q.Get("action"))
	f.Outcome = strings.TrimSpace(q.Get("outcome"))
	if f.Outcome != "" && f.Outcome != OutcomeSuccess && f.Outcome != OutcomeFailure && f.Outcome != OutcomeDenied {
		return f, fmt.Errorf("invalid outcome")
	}
	if raw := strings.TrimSpace(q.Get("actor_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return f, fmt.Errorf("invalid actor_id")
		}
		f.ActorID = &id
	}
	f.Query = strings.TrimSpace(q.Get("q"))
	if raw := strings.TrimSpace(q.Get("from")); raw != "" {
		t, err := parseQueryTime(raw, false)
		if err != nil {
			return f, fmt.Errorf("invalid from")
		}
		f.From = &t
	}
	if raw := strings.TrimSpace(q.Get("to")); raw != "" {
		t, err := parseQueryTime(raw, true)
		if err != nil {
			return f, fmt.Errorf("invalid to")
		}
		f.To = &t
	}
	return NormalizeFilter(f), nil
}

func parseQueryTime(raw string, endOfDay bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	if d, err := time.Parse("2006-01-02", raw); err == nil {
		if endOfDay {
			return d.Add(24*time.Hour - time.Nanosecond), nil
		}
		return d, nil
	}
	return time.Time{}, fmt.Errorf("unsupported time format")
}
