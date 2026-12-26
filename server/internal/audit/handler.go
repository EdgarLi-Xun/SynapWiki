// Package audit 提供管理员只读审计日志的查询、概览统计与 CSV 导出 HTTP 接口。
package audit

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/synapwiki/synapwiki/server/internal/httpx"
)

// Handler 暴露管理员只读审计日志查询、概览统计与 CSV 导出接口。
type Handler struct {
	// svc 提供审计日志的业务查询、导出与自身操作记录能力。
	svc *Service
}

// NewHandler 创建审计日志处理器实例。
func NewHandler(svc *Service) *Handler {
	// 注入审计服务并返回处理器。
	return &Handler{svc: svc}
}

// List 返回分页审计日志列表（仅管理员）。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 从 URL 查询参数解析并校验分页及筛选条件。
	filter, err := ParseFilterFromQuery(r)
	if err != nil {
		// 筛选参数格式或取值无效时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_FILTER", "筛选参数无效")
		return
	}
	// 调用服务层执行分页查询。
	res, err := h.svc.List(r.Context(), filter)
	if err != nil {
		// 记录包含 request_id 的错误日志便于排查。
		slog.Error("list audit logs error", "request_id", httpx.RequestIDFrom(r), "err", err)
		// 对外返回统一 500 错误响应。
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取审计日志失败")
		return
	}
	// 返回 200 及分页审计日志结果。
	httpx.Data(w, http.StatusOK, res)
}

// Meta 返回分类列表、已有动作列表与近 24h / 7d 统计数据（仅管理员）。
func (h *Handler) Meta(w http.ResponseWriter, r *http.Request) {
	// 查询筛选元数据与顶部统计概览。
	res, err := h.svc.Meta(r.Context())
	if err != nil {
		// 记录加载元数据失败的结构化日志。
		slog.Error("load audit meta error", "request_id", httpx.RequestIDFrom(r), "err", err)
		// 返回 500 内部错误提示。
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取审计概览失败")
		return
	}
	// 返回 200 及元数据概览结果。
	res.Categories = KnownCategoriesForLocale(httpx.ResolveLocale(r))
	httpx.Data(w, http.StatusOK, res)
}

// Export 按当前筛选条件导出审计日志 CSV 文件（仅管理员，单次上限 5000 条）。
func (h *Handler) Export(w http.ResponseWriter, r *http.Request) {
	// 解析并校验 URL 中的筛选条件。
	filter, err := ParseFilterFromQuery(r)
	if err != nil {
		// 参数非法时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_FILTER", "筛选参数无效")
		return
	}
	// 拉取待导出的审计记录列表（受服务层 maxExportRows 限制）。
	items, err := h.svc.ListForExport(r.Context(), filter)
	if err != nil {
		// 记录导出失败错误日志。
		slog.Error("export audit logs error", "request_id", httpx.RequestIDFrom(r), "err", err)
		// 返回 500 内部错误提示。
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "导出审计日志失败")
		return
	}

	// 在内存中缓冲生成的 CSV 字节内容。
	var buf bytes.Buffer
	// 写入 UTF-8 BOM 以便 Excel 直接正确识别中文。
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	// 基于缓冲区创建 CSV 写入器。
	cw := csv.NewWriter(&buf)
	// 写入 CSV 表头行，忽略内存缓冲写入错误。
	_ = cw.Write([]string{
		"time", "actor_name", "actor_role", "category", "action",
		"outcome", "resource_type", "resource_id", "resource_name",
		"ip_address", "request_id", "summary", "details",
	})
	// 逐条序列化审计记录为 CSV 数据行。
	for _, item := range items {
		// 将扩展详情 map 序列化为 JSON 字符串，忽略异常保持导出可用。
		detailsRaw, _ := json.Marshal(item.Details)
		// 对每个文本单元格做公式注入转义后写入 CSV 行。
		_ = cw.Write([]string{
			item.CreatedAt.UTC().Format(time.RFC3339),
			sanitizeCSVCell(item.ActorName),
			sanitizeCSVCell(item.ActorRole),
			sanitizeCSVCell(item.Category),
			sanitizeCSVCell(item.Action),
			sanitizeCSVCell(item.Outcome),
			sanitizeCSVCell(item.ResourceType),
			sanitizeCSVCell(item.ResourceID),
			sanitizeCSVCell(item.ResourceName),
			sanitizeCSVCell(item.IPAddress),
			sanitizeCSVCell(item.RequestID),
			sanitizeCSVCell(item.Summary),
			sanitizeCSVCell(string(detailsRaw)),
		})
	}
	// 刷新 CSV 写入器内部缓冲确保全部内容落入 buf。
	cw.Flush()

	// 记录本次审计导出操作本身，形成可追溯审计闭环。
	h.svc.RecordFromRequest(r, Entry{
		Category:     "audit",
		Action:       "audit.export",
		ResourceType: "audit_log",
		Outcome:      OutcomeSuccess,
		Summary:      fmt.Sprintf("导出审计日志 %d 条", len(items)),
		Details: map[string]any{
			"row_count": len(items),
			"category":  filter.Category,
			"action":    filter.Action,
			"outcome":   filter.Outcome,
		},
	})

	// 按当前 UTC 时间戳生成下载文件名。
	filename := fmt.Sprintf("synapwiki-audit-%s.csv", time.Now().UTC().Format("20060102-150405"))
	// 设置 UTF-8 CSV 响应类型头。
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	// 设置附件下载响应头及建议文件名。
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	// 显式写入 200 状态码。
	w.WriteHeader(http.StatusOK)
	// 将完整 CSV 内容输出至响应体，忽略客户端断连等写入错误。
	_, _ = w.Write(buf.Bytes())
}

// sanitizeCSVCell 防止 Excel/Calc 将以 =、+、-、@、Tab 或回车开头的单元格作为公式执行。
func sanitizeCSVCell(raw string) string {
	// 空字符串无需转义，直接返回。
	if raw == "" {
		return ""
	}
	// 检查首字节是否为电子表格公式触发字符或控制字符。
	switch raw[0] {
	case '=', '+', '-', '@', '\t', '\r':
		// 在开头补单引号使电子表格软件将其视作纯文本。
		return "'" + raw
	}
	// 额外拦截前导空格后紧跟等号的潜在公式注入写法。
	if strings.HasPrefix(strings.TrimLeft(raw, " "), "=") {
		return "'" + raw
	}
	// 普通安全文本原样返回。
	return raw
}
