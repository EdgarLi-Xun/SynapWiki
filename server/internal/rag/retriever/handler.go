// Package retriever 实现基于空间与文档权限隔离的混合检索与词法检索能力。
package retriever

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
)

// Handler 暴露 POST /api/v1/search HTTP 搜索接口。
type Handler struct {
	// svc 提供底层权限隔离检索服务。
	svc *Service
}

// NewHandler 创建搜索 HTTP 处理器实例。
func NewHandler(svc *Service) *Handler {
	// 注入检索服务并构造处理器。
	return &Handler{svc: svc}
}

// Search 解析检索请求并执行权限隔离的混合检索或词法检索。
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	// 声明用于接收 JSON 请求体的检索输入结构。
	var input SearchInput
	// 解码请求体 JSON；格式非法时直接返回 400。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// 输出统一格式的参数解析错误响应。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		// 终止后续检索逻辑。
		return
	}
	// 从请求上下文提取当前已认证用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 以当前用户 ID 作为权限主体调用检索服务。
	res, err := h.svc.Search(r.Context(), user.ID, input)
	// 若检索执行失败则记录结构化错误日志并返回 500。
	if err != nil {
		// 记录请求 ID 与具体错误便于排查。
		slog.Error("search error", "request_id", httpx.RequestIDFrom(r), "err", err)
		// 返回统一的检索失败响应，避免泄露内部错误细节。
		httpx.Error(w, r, http.StatusInternalServerError, "SEARCH_FAILED", "检索失败")
		// 终止响应处理。
		return
	}
	// 按请求语言翻译降级原因后再返回检索结果。
	res.DegradeReason = httpx.TranslateUserMessage(r, res.DegradeReason)
	// 返回 HTTP 200 及检索结果负载。
	httpx.Data(w, http.StatusOK, res)
}
