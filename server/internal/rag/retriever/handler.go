package retriever

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
)

// Handler 暴露 POST /api/v1/search。
type Handler struct {
	svc *Service
}

// NewHandler 创建搜索处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// Search 执行权限隔离混合检索或词法检索。
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	var input SearchInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	res, err := h.svc.Search(r.Context(), user.ID, input)
	if err != nil {
		slog.Error("search error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "SEARCH_FAILED", "检索失败")
		return
	}
	httpx.Data(w, http.StatusOK, res)
}
