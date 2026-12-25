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
	"github.com/pgvector/pgvector-go"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	ragworker "github.com/synapwiki/synapwiki/server/internal/rag/worker"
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

// ExtractAssetOCR 对已有附件执行 VLM 文字/架构描述提取并写入 media_assets，若已关联文档且配置了 Embedding 则自动写入 ocr_image 分块。
func (s *Service) ExtractAssetOCR(ctx context.Context, actor space.Actor, assetID uuid.UUID) (string, bool, error) {
	item, err := s.rt.Queries().GetAttachmentByID(ctx, assetID)
	if err != nil {
		return "", false, ErrNotFound
	}
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, item.SpaceID); err != nil {
		return "", false, ErrNotFound
	}
	vlmModel, ok, err := s.models.DefaultVLM(ctx)
	if err != nil || !ok {
		return "", false, ErrNoVLM
	}
	rc, ct, err := s.store.Open(item.StorageKey)
	if err != nil {
		return "", false, ErrNotFound
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 8<<20))
	if err != nil {
		return "", false, err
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
		return "", false, err
	}
	_, _ = s.rt.Pool().Exec(ctx, `
		INSERT INTO media_assets (space_id, uploader_id, storage_key, mime_type, size_bytes, extracted_text, extract_status)
		VALUES ($1, $2, $3, $4, $5, $6, 'ready')
		ON CONFLICT (storage_key) DO UPDATE SET extracted_text = EXCLUDED.extracted_text, extract_status = 'ready'
	`, item.SpaceID, actor.ID, item.StorageKey, mimeType, item.SizeBytes, text)

	indexed := false
	if item.DocumentID.Valid && strings.TrimSpace(text) != "" {
		if idxErr := s.indexOCRChunk(ctx, uuid.UUID(item.DocumentID.Bytes), item.Filename, text); idxErr == nil {
			indexed = true
		} else {
			slog.Warn("ocr chunk indexing skipped", "asset_id", assetID, "err", idxErr)
		}
	}
	return text, indexed, nil
}

func (s *Service) indexOCRChunk(ctx context.Context, docID uuid.UUID, filename, text string) error {
	embedModel, ok, err := s.models.DefaultEmbedding(ctx)
	if err != nil || !ok {
		return fmt.Errorf("no embedding model")
	}
	var (
		spaceID       uuid.UUID
		spaceType     string
		spaceVis      string
		docVis        *string
		ownerID       uuid.UUID
		docType       string
		docStatus     string
		nextReviewAt  *time.Time
		title         string
		excludeFromAI bool
	)
	err = s.rt.Pool().QueryRow(ctx, `
		SELECT d.space_id, sp.space_type, sp.visibility, d.visibility, d.owner_id,
		       d.doc_type, d.status, d.next_review_at, d.title, d.exclude_from_ai
		FROM documents d
		JOIN spaces sp ON sp.id = d.space_id
		WHERE d.id = $1 AND d.deleted_at IS NULL AND d.is_folder = false
	`, docID).Scan(&spaceID, &spaceType, &spaceVis, &docVis, &ownerID, &docType, &docStatus, &nextReviewAt, &title, &excludeFromAI)
	if err != nil || excludeFromAI {
		return fmt.Errorf("doc unavailable or excluded")
	}
	heading := "图片 OCR: " + filename
	chunkContent := fmt.Sprintf("[%s > %s]\n%s", title, heading, text)
	vectors, err := llm.NewClient(45*time.Second).Embed(ctx, embedModel.Endpoint, []string{chunkContent})
	if err != nil || len(vectors) == 0 || len(vectors[0]) == 0 {
		return fmt.Errorf("embed ocr chunk failed")
	}
	effVis := ragworker.EffectiveVisibility(spaceType, spaceVis, docVis)
	tokenCount := len([]rune(chunkContent)) / 2
	if tokenCount < 1 {
		tokenCount = 1
	}
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		DELETE FROM document_chunks
		WHERE document_id = $1 AND chunk_kind = 'ocr_image' AND heading_path = $2
	`, docID, heading); err != nil {
		return err
	}
	var nextIdx int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(chunk_index), 8999) + 1 FROM document_chunks WHERE document_id = $1 AND chunk_kind = 'ocr_image'`, docID).Scan(&nextIdx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO document_chunks (
			document_id, space_id, space_type, doc_owner_id, effective_vis,
			doc_type, doc_status, doc_next_review_at,
			chunk_index, heading_path, content, chunk_kind, token_count,
			embedding_model_id, embedding_dim, embedding
		)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'ocr_image',$12,$13,$14,$15)
	`, docID, spaceID, spaceType, ownerID, effVis, docType, docStatus, nextReviewAt,
		nextIdx, heading, chunkContent, tokenCount, embedModel.ID, len(vectors[0]), pgvector.NewVector(vectors[0])); err != nil {
		return err
	}
	return tx.Commit(ctx)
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
	text, indexed, err := h.svc.ExtractAssetOCR(r.Context(), space.Actor{ID: user.ID, GlobalRole: user.Role}, id)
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
	httpx.Data(w, http.StatusOK, map[string]any{"extracted_text": text, "extract_status": "ready", "indexed": indexed})
}
