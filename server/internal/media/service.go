package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var (
	ErrNoVLM    = errors.New("no vlm model configured")
	ErrNotFound = errors.New("asset not found")
)

// Service 提供基于默认 VLM 模型（OpenAI 兼容 Vision 接口）的图片 OCR 与白板描述提取适配器。
type Service struct {
	rt      *runtime.Runtime
	spaces  *space.Service
	store   storage.Store
	models  *modelcfg.Service
	httpCli *http.Client
}

// NewService 创建多模态 OCR 服务。
func NewService(rt *runtime.Runtime, spaces *space.Service, store storage.Store, models *modelcfg.Service) *Service {
	return &Service{
		rt:      rt,
		spaces:  spaces,
		store:   store,
		models:  models,
		httpCli: &http.Client{Timeout: 60 * time.Second},
	}
}

// ExtractAssetOCR 对已有附件执行 VLM 文字/架构描述提取并写入 media_assets。
func (s *Service) ExtractAssetOCR(ctx context.Context, actor space.Actor, assetID uuid.UUID) (string, error) {
	item, err := s.rt.Queries().GetAttachmentByID(ctx, assetID)
	if err != nil {
		return "", ErrNotFound
	}
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, item.SpaceID); err != nil {
		return "", ErrNotFound
	}
	vlmModel, ok, err := s.models.DefaultVLM(ctx)
	if err != nil || !ok {
		return "", ErrNoVLM
	}
	rc, ct, err := s.store.Open(item.StorageKey)
	if err != nil {
		return "", ErrNotFound
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 8<<20))
	if err != nil {
		return "", err
	}
	mimeType := item.ContentType
	if mimeType == "" {
		mimeType = ct
	}
	if mimeType == "" {
		mimeType = "image/png"
	}

	text, err := s.callVision(ctx, vlmModel.Endpoint, mimeType, data)
	if err != nil {
		_, _ = s.rt.Pool().Exec(ctx, `
			INSERT INTO media_assets (space_id, uploader_id, storage_key, mime_type, size_bytes, extract_status)
			VALUES ($1, $2, $3, $4, $5, 'failed')
			ON CONFLICT (storage_key) DO UPDATE SET extract_status = 'failed'
		`, item.SpaceID, actor.ID, item.StorageKey, mimeType, item.SizeBytes)
		return "", err
	}
	_, _ = s.rt.Pool().Exec(ctx, `
		INSERT INTO media_assets (space_id, uploader_id, storage_key, mime_type, size_bytes, extracted_text, extract_status)
		VALUES ($1, $2, $3, $4, $5, $6, 'ready')
		ON CONFLICT (storage_key) DO UPDATE SET extracted_text = EXCLUDED.extracted_text, extract_status = 'ready'
	`, item.SpaceID, actor.ID, item.StorageKey, mimeType, item.SizeBytes, text)
	return text, nil
}

func (s *Service) callVision(ctx context.Context, ep llm.Endpoint, mimeType string, imgBytes []byte) (string, error) {
	dataURI := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(imgBytes)
	base := llm.NormalizeBaseURL(ep.BaseURL)
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	payload := map[string]any{
		"model":      ep.ModelIdentifier,
		"max_tokens": 1024,
		"messages": []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": "请准确提取图片中的全部报错文字、命令、配置与白板架构节点关系，使用简洁中文 Markdown 输出，不要编造看不清的内容。"},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURI}},
				},
			},
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if ep.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+ep.APIKey)
	}
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("vlm provider status %d", resp.StatusCode)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("empty vlm response")
	}
	return strings.TrimSpace(out.Choices[0].Message.Content), nil
}

// Handler 暴露 POST /api/v1/assets/{id}/ocr。
type Handler struct{ svc *Service }

// NewHandler 创建处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) ExtractOCR(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "附件标识无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	text, err := h.svc.ExtractAssetOCR(r.Context(), space.Actor{ID: user.ID, GlobalRole: user.Role}, id)
	if err != nil {
		switch {
		case errors.Is(err, ErrNoVLM):
			httpx.Error(w, r, http.StatusServiceUnavailable, "NO_VLM_MODEL", "请先在系统设置中配置默认 VLM 视觉模型")
		case errors.Is(err, ErrNotFound):
			httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		default:
			slog.Error("vlm ocr error", "request_id", httpx.RequestIDFrom(r), "err", err)
			httpx.Error(w, r, http.StatusBadGateway, "VLM_FAILED", "视觉模型提取失败")
		}
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"extracted_text": text, "extract_status": "ready"})
}
