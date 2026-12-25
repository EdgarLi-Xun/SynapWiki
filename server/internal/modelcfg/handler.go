package modelcfg

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
)

// Handler 暴露 /api/v1/models 接口。
type Handler struct {
	svc   *Service
	audit *audit.Service
}

// NewHandler 创建模型配置处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	h.audit = svc
}

// Presets 返回内置模型配置模板。
func (h *Handler) Presets(w http.ResponseWriter, r *http.Request) {
	httpx.Data(w, http.StatusOK, Presets())
}

// List 返回脱敏后的模型列表。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.List(r.Context(), r.URL.Query().Get("model_type"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// Create 新增模型配置（Admin）。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var input CreateInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	item, err := h.svc.Create(r.Context(), input)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "model.create",
		ResourceType: "ai_model",
		ResourceID:   item.ID.String(),
		ResourceName: item.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "新增模型配置 " + item.Name,
		Details: map[string]any{
			"provider":         item.Provider,
			"model_identifier": item.ModelIdentifier,
			"model_types":      item.ModelTypes,
			"is_local":         item.IsLocal,
		},
	})
	httpx.Data(w, http.StatusCreated, item)
}

// Update 更新模型配置（Admin）。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "模型标识无效")
		return
	}
	var input UpdateInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	item, err := h.svc.Update(r.Context(), id, input)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "model.update",
		ResourceType: "ai_model",
		ResourceID:   item.ID.String(),
		ResourceName: item.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新模型配置 " + item.Name,
		Details: map[string]any{
			"provider":         item.Provider,
			"model_identifier": item.ModelIdentifier,
			"model_types":      item.ModelTypes,
			"default_for":      item.DefaultFor,
		},
	})
	httpx.Data(w, http.StatusOK, item)
}

// Delete 删除模型配置（Admin）。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "模型标识无效")
		return
	}
	if err := h.svc.Delete(r.Context(), id); err != nil {
		writeErr(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "model.delete",
		ResourceType: "ai_model",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除模型配置",
	})
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Test 探活模型连通性与延迟（Admin）；可选 model_type 参数指定探测单个协议。
func (h *Handler) Test(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "模型标识无效")
		return
	}
	targetType := strings.TrimSpace(r.URL.Query().Get("model_type"))
	if targetType == "" && r.Body != nil && r.ContentLength != 0 {
		var body struct {
			ModelType string `json:"model_type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
			return
		}
		targetType = strings.TrimSpace(body.ModelType)
	}
	result, err := h.svc.Test(r.Context(), id, targetType)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	outcome := audit.OutcomeSuccess
	if !result.OK {
		outcome = audit.OutcomeFailure
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "model.test",
		ResourceType: "ai_model",
		ResourceID:   id.String(),
		Outcome:      outcome,
		Summary:      "测试模型连通性",
		Details:      map[string]any{"ok": result.OK, "latency_ms": result.LatencyMs, "model_type": targetType},
	})
	httpx.Data(w, http.StatusOK, result)
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "MODEL_NOT_FOUND", "模型配置不存在")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_MODEL", "模型配置参数无效，请检查类型、地址与模型标识")
	default:
		slog.Error("modelcfg error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "模型配置操作失败")
	}
}
