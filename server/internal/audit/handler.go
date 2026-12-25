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

// Handler 暴露管理员只读审计日志查询与 CSV 导出接口。
type Handler struct {
	svc *Service
}

// NewHandler 创建审计日志处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// List 返回分页审计日志列表（Admin）。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	filter, err := ParseFilterFromQuery(r)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_FILTER", "筛选参数无效")
		return
	}
	res, err := h.svc.List(r.Context(), filter)
	if err != nil {
		slog.Error("list audit logs error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取审计日志失败")
		return
	}
	httpx.Data(w, http.StatusOK, res)
}

// Meta 返回分类列表、已有动作与近 24h / 7d 统计（Admin）。
func (h *Handler) Meta(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.Meta(r.Context())
	if err != nil {
		slog.Error("load audit meta error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取审计概览失败")
		return
	}
	httpx.Data(w, http.StatusOK, res)
}

// Export 按当前筛选条件导出审计日志 CSV（Admin，上限 5000 条）。
func (h *Handler) Export(w http.ResponseWriter, r *http.Request) {
	filter, err := ParseFilterFromQuery(r)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_FILTER", "筛选参数无效")
		return
	}
	items, err := h.svc.ListForExport(r.Context(), filter)
	if err != nil {
		slog.Error("export audit logs error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "导出审计日志失败")
		return
	}

	var buf bytes.Buffer
	// 写入 UTF-8 BOM 以便 Excel 直接正确识别中文。
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(&buf)
	_ = cw.Write([]string{
		"time", "actor_name", "actor_role", "category", "action",
		"outcome", "resource_type", "resource_id", "resource_name",
		"ip_address", "request_id", "summary", "details",
	})
	for _, item := range items {
		detailsRaw, _ := json.Marshal(item.Details)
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
	cw.Flush()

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

	filename := fmt.Sprintf("synapwiki-audit-%s.csv", time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// sanitizeCSVCell 防止 Excel/Calc 将以 =、+、-、@、Tab 或回车开头的单元格作为公式执行。
func sanitizeCSVCell(raw string) string {
	if raw == "" {
		return ""
	}
	switch raw[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + raw
	}
	if strings.HasPrefix(strings.TrimLeft(raw, " "), "=") {
		return "'" + raw
	}
	return raw
}
