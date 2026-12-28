// Package media 提供基于默认 VLM 视觉模型的附件图片 OCR 提取、结果持久化与分块索引能力。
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

// 媒体 OCR 模块哨兵错误定义。
var (
	// ErrNoVLM 表示系统尚未配置可用的默认 VLM 视觉模型。
	ErrNoVLM = errors.New("no vlm model configured")
	// ErrNotFound 表示目标附件不存在、无权访问或底层存储对象缺失。
	ErrNotFound = errors.New("asset not found")
	// ErrNotImage 表示目标附件不是图片，不能送入视觉模型做 OCR。
	ErrNotImage = errors.New("ocr only supports image assets")
)

// Service 提供基于默认 VLM 模型（OpenAI 兼容 Vision 接口）的图片 OCR 与白板描述提取适配器。
type Service struct {
	// rt 提供数据库连接池与 sqlc 查询入口。
	rt *runtime.Runtime
	// spaces 用于校验当前操作者对附件所属空间的访问权限。
	spaces *space.Service
	// store 用于从对象或本地存储读取附件原始字节流。
	store storage.Store
	// models 用于读取默认 VLM 与默认 Embedding 模型配置。
	models *modelcfg.Service
	// httpCli 用于调用外部或本地 OpenAI 兼容 Vision HTTP 接口。
	httpCli *http.Client
}

// NewService 创建多模态 OCR 服务。
func NewService(rt *runtime.Runtime, spaces *space.Service, store storage.Store, models *modelcfg.Service) *Service {
	// 组装依赖并初始化 60 秒超时的 HTTP 客户端。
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
	// 查询附件元数据记录，不存在时按未找到返回。
	item, err := s.rt.Queries().GetAttachmentByID(ctx, assetID)
	if err != nil {
		return "", false, ErrNotFound
	}
	// 校验调用者对附件所属空间是否具备访问权限，无权时统一返回 ErrNotFound 避免暴露存在性。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, item.SpaceID); err != nil {
		return "", false, ErrNotFound
	}
	// OCR 仅接受图片附件，避免把 PDF/Word 等大文档 Base64 传给视觉模型。
	if !storage.IsImageMIME(item.ContentType) {
		return "", false, ErrNotImage
	}
	// 获取当前系统配置的默认 VLM 视觉模型。
	vlmModel, ok, err := s.models.DefaultVLM(ctx)
	if err != nil || !ok {
		return "", false, ErrNoVLM
	}
	// 根据存储键打开附件内容读取流。
	rc, ct, err := s.store.Open(item.StorageKey)
	if err != nil {
		return "", false, ErrNotFound
	}
	// 函数退出时确保关闭读取流。
	defer rc.Close()
	// 读取附件字节内容，上限设为 8 MiB 防止超大文件耗尽内存。
	data, err := io.ReadAll(io.LimitReader(rc, 8<<20))
	if err != nil {
		return "", false, err
	}
	// 优先采用数据库记录的 ContentType 作为图片 MIME 类型。
	mimeType := item.ContentType
	// 数据库未记录时回退使用存储层探测到的 MIME 类型。
	if mimeType == "" {
		mimeType = ct
	}
	// 仍为空时兜底使用 image/png。
	if mimeType == "" {
		mimeType = "image/png"
	}

	// 调用 Vision 模型提取图片中的文字与结构描述。
	text, err := s.callVision(ctx, vlmModel.Endpoint, mimeType, data)
	if err != nil {
		// 提取失败时向 media_assets 写入或更新 failed 状态，忽略辅助状态落库错误。
		_, _ = s.rt.Pool().Exec(ctx, `
			INSERT INTO media_assets (space_id, uploader_id, storage_key, mime_type, size_bytes, extract_status)
			VALUES ($1, $2, $3, $4, $5, 'failed')
			ON CONFLICT (storage_key) DO UPDATE SET extract_status = 'failed'
		`, item.SpaceID, actor.ID, item.StorageKey, mimeType, item.SizeBytes)
		// 向上返回原始视觉模型调用错误。
		return "", false, err
	}
	// 提取成功时向 media_assets 写入或覆盖提取文本并将状态标记为 ready，忽略辅助落库错误。
	_, _ = s.rt.Pool().Exec(ctx, `
		INSERT INTO media_assets (space_id, uploader_id, storage_key, mime_type, size_bytes, extracted_text, extract_status)
		VALUES ($1, $2, $3, $4, $5, $6, 'ready')
		ON CONFLICT (storage_key) DO UPDATE SET extracted_text = EXCLUDED.extracted_text, extract_status = 'ready'
	`, item.SpaceID, actor.ID, item.StorageKey, mimeType, item.SizeBytes, text)

	// 标记本次 OCR 文本是否已成功写入向量检索分块。
	indexed := false
	// 仅当附件已关联文档且提取文本非空白时才尝试建立 OCR 检索分块。
	if item.DocumentID.Valid && strings.TrimSpace(text) != "" {
		// 写入 ocr_image 分块成功则标记 indexed 为 true；失败仅记录告警日志，不阻断 OCR 主流程返回。
		if idxErr := s.indexOCRChunk(ctx, uuid.UUID(item.DocumentID.Bytes), item.Filename, text); idxErr == nil {
			indexed = true
		} else {
			slog.Warn("ocr chunk indexing skipped", "asset_id", assetID, "err", idxErr)
		}
	}
	// 返回提取文本与分块索引状态。
	return text, indexed, nil
}

// indexOCRChunk 将附件图片 OCR 提取结果向量化并替换对应文档的 ocr_image 分块记录。
func (s *Service) indexOCRChunk(ctx context.Context, docID uuid.UUID, filename, text string) error {
	// 获取当前默认 Embedding 模型配置，未配置时直接返回错误跳过索引。
	embedModel, ok, err := s.models.DefaultEmbedding(ctx)
	if err != nil || !ok {
		return fmt.Errorf("no embedding model")
	}
	// 声明文档与所属空间的元数据字段，用于生成分块权限与筛选列。
	var (
		// spaceID 表示文档所属空间 ID。
		spaceID uuid.UUID
		// spaceType 表示空间类型（如个人或团队）。
		spaceType string
		// spaceVis 表示空间级可见性。
		spaceVis string
		// docVis 表示文档级覆盖可见性，空值表示继承空间配置。
		docVis *string
		// ownerID 表示文档所有者 ID。
		ownerID uuid.UUID
		// docType 表示文档类型。
		docType string
		// docStatus 表示文档生命周期状态。
		docStatus string
		// nextReviewAt 表示下次评审时间，空值表示未设置。
		nextReviewAt *time.Time
		// title 表示文档标题。
		title string
		// excludeFromAI 表示是否禁止将该文档纳入 AI 检索。
		excludeFromAI bool
	)
	// 查询未删除且非文件夹的文档及其空间信息。
	err = s.rt.Pool().QueryRow(ctx, `
		SELECT d.space_id, sp.space_type, sp.visibility, d.visibility, d.owner_id,
		       d.doc_type, d.status, d.next_review_at, d.title, d.exclude_from_ai
		FROM documents d
		JOIN spaces sp ON sp.id = d.space_id
		WHERE d.id = $1 AND d.deleted_at IS NULL AND d.is_folder = false
	`, docID).Scan(&spaceID, &spaceType, &spaceVis, &docVis, &ownerID, &docType, &docStatus, &nextReviewAt, &title, &excludeFromAI)
	// 文档不存在、已删除、为文件夹或明确排除 AI 索引时直接终止。
	if err != nil || excludeFromAI {
		return fmt.Errorf("doc unavailable or excluded")
	}
	// 构造图片 OCR 分块的标题路径，用于检索展示与幂等覆盖匹配。
	heading := "图片 OCR: " + filename
	// 拼接包含文档标题与 OCR 标题路径的分块正文，便于增强检索语义。
	chunkContent := fmt.Sprintf("[%s > %s]\n%s", title, heading, text)
	// 使用 45 秒超时的 LLM 客户端调用 Embedding 接口生成分块向量。
	vectors, err := llm.NewClient(45*time.Second).Embed(ctx, embedModel.Endpoint, []string{chunkContent})
	if err != nil || len(vectors) == 0 || len(vectors[0]) == 0 {
		return fmt.Errorf("embed ocr chunk failed")
	}
	// 计算文档在检索侧的实际生效可见性。
	effVis := ragworker.EffectiveVisibility(spaceType, spaceVis, docVis)
	// 按字符数折半粗略估算 token 数量，并保证最小值为 1。
	tokenCount := len([]rune(chunkContent)) / 2
	if tokenCount < 1 {
		tokenCount = 1
	}
	// 开启事务以原子性地删除旧 OCR 分块并写入新分块。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	// 若未提交则自动回滚事务，避免残留脏状态。
	defer tx.Rollback(ctx)
	// 删除同文档下相同标题路径的旧 ocr_image 分块，实现重跑幂等更新。
	if _, err := tx.Exec(ctx, `
		DELETE FROM document_chunks
		WHERE document_id = $1 AND chunk_kind = 'ocr_image' AND heading_path = $2
	`, docID, heading); err != nil {
		return err
	}
	// 计算下一个 OCR 分块序号，尚无 OCR 分块时从 9000 起递增以避免与正文分块冲突。
	var nextIdx int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(chunk_index), 8999) + 1 FROM document_chunks WHERE document_id = $1 AND chunk_kind = 'ocr_image'`, docID).Scan(&nextIdx)
	// 插入新的 ocr_image 分块记录及其向量表示。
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
	// 提交事务完成分块替换。
	return tx.Commit(ctx)
}

// callVision 调用 OpenAI 兼容的 /chat/completions Vision 接口提取图片文字与结构描述。
func (s *Service) callVision(ctx context.Context, ep llm.Endpoint, mimeType string, imgBytes []byte) (string, error) {
	// 将图片字节编码为 Base64 data URI 供视觉模型直接内联读取。
	dataURI := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(imgBytes)
	// 规范化模型服务基础地址。
	base := llm.NormalizeBaseURL(ep.BaseURL)
	// 若基础地址未以 /v1 结尾，则自动补全兼容路径前缀。
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	// 构造 OpenAI 兼容多模态聊天请求体，限定最大输出 1024 tokens。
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
	// 将请求载荷序列化为 JSON 字节。
	body, _ := json.Marshal(payload)
	// 构造带上下文取消控制的 POST 请求。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	// 设置 JSON 请求头。
	req.Header.Set("Content-Type", "application/json")
	// 配置了 API Key 时附加 Bearer 鉴权请求头。
	if ep.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+ep.APIKey)
	}
	// 发送 HTTP 请求至视觉模型服务。
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return "", err
	}
	// 确保函数返回前关闭响应体。
	defer resp.Body.Close()
	// HTTP 状态码达到 300 及以上时视为调用失败。
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("vlm provider status %d", resp.StatusCode)
	}
	// 定义精简响应结构用于反序列化模型输出文本。
	var out struct {
		// Choices 表示模型返回的候选结果列表。
		Choices []struct {
			// Message 表示单条候选消息对象。
			Message struct {
				// Content 表示视觉模型提取的文本内容。
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	// 流式解码响应 JSON 体。
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	// 候选列表为空时返回空响应错误。
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("empty vlm response")
	}
	// 去除首尾空白后返回首条候选消息正文。
	return strings.TrimSpace(out.Choices[0].Message.Content), nil
}

// Handler 暴露 POST /api/v1/assets/{id}/ocr。
type Handler struct {
	// svc 指向多模态 OCR 业务服务实例。
	svc *Service
}

// NewHandler 创建处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// ExtractOCR 处理 POST /api/v1/assets/{id}/ocr 请求并触发指定附件的 VLM OCR 提取。
func (h *Handler) ExtractOCR(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的附件 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识格式非法时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "附件标识无效")
		return
	}
	// 从请求上下文读取当前已认证用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 构造操作者信息并执行附件 OCR 提取与可选向量索引。
	text, indexed, err := h.svc.ExtractAssetOCR(r.Context(), space.Actor{ID: user.ID, GlobalRole: user.Role}, id)
	if err != nil {
		// 根据错误类别映射对应的 HTTP 状态码与业务错误码。
		switch {
		case errors.Is(err, ErrNoVLM):
			// 未配置默认视觉模型时返回 503 服务不可用。
			httpx.Error(w, r, http.StatusServiceUnavailable, "NO_VLM_MODEL", "请先在系统设置中配置默认 VLM 视觉模型")
		case errors.Is(err, ErrNotFound):
			// 附件不存在或无权限访问时返回 404。
			httpx.Error(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "附件不存在或无权访问")
		case errors.Is(err, ErrNotImage):
			httpx.Error(w, r, http.StatusBadRequest, "OCR_IMAGE_ONLY", "仅支持对图片附件执行 OCR")
		default:
			// 其他视觉模型调用异常记录错误日志并返回 502 网关错误。
			slog.Error("vlm ocr error", "request_id", httpx.RequestIDFrom(r), "err", err)
			httpx.Error(w, r, http.StatusBadGateway, "VLM_FAILED", "视觉模型提取失败")
		}
		return
	}
	// 提取成功时返回提取文本、就绪状态与是否已完成分块索引标志。
	httpx.Data(w, http.StatusOK, map[string]any{"extracted_text": text, "extract_status": "ready", "indexed": indexed})
}
