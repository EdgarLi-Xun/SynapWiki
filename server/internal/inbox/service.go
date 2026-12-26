// Package inbox 提供个人闪念收集箱的增删改查、多条归档聚类及对应 HTTP 接口。
package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 闪念模块哨兵错误定义。
var (
	// ErrNotFound 表示目标闪念不存在或不属于当前用户。
	ErrNotFound = errors.New("inbox item not found")
	// ErrInvalid 表示闪念正文为空或归档参数无效。
	ErrInvalid = errors.New("invalid inbox item")
)

// Item 表示一条闪念记录。
type Item struct {
	// ID 表示闪念记录唯一标识。
	ID uuid.UUID `json:"id"`
	// ContentMd 表示闪念 Markdown 正文。
	ContentMd string `json:"content_md"`
	// Tags 表示去重并去除 # 前缀后的标签列表，空值在扫描时归一化为 []。
	Tags []string `json:"tags"`
	// Attachments 表示附件元数据 JSON 数组，空值在扫描时归一化为 []。
	Attachments json.RawMessage `json:"attachments"`
	// OCRText 表示可选的 OCR 识别文本；为 nil 表示无 OCR 文本。
	OCRText *string `json:"ocr_text"`
	// ArchivedDocID 表示归档后生成的目标文档 ID；为 nil 表示尚未归档。
	ArchivedDocID *uuid.UUID `json:"archived_doc_id"`
	// ArchivedAt 表示归档时间戳；为 nil 表示未归档。
	ArchivedAt *time.Time `json:"archived_at"`
	// CreatedAt 表示闪念创建时间。
	CreatedAt time.Time `json:"created_at"`
}

// Service 管理个人闪念收集箱（严格按 user_id 隔离）。
type Service struct {
	// rt 提供数据库连接池等运行时依赖。
	rt *runtime.Runtime
	// docs 用于在归档聚类时创建目标空间文档草稿。
	docs *doc.Service
	// models 用于读取默认 Chat 模型配置。
	models *modelcfg.Service
	// llmCli 用于调用 Chat 流式接口进行闪念内容整理。
	llmCli *llm.Client
}

// NewService 创建闪念服务。
func NewService(rt *runtime.Runtime, docs *doc.Service, models *modelcfg.Service) *Service {
	// 组装依赖并初始化 45 秒超时的 LLM 客户端。
	return &Service{rt: rt, docs: docs, models: models, llmCli: llm.NewClient(45 * time.Second)}
}

// List 查询当前用户闪念。
func (s *Service) List(ctx context.Context, userID uuid.UUID, tag string, includeArchived bool) ([]Item, error) {
	// 初始化按 user_id 隔离的基础查询语句。
	query := `
		SELECT id, content_md, tags, attachments, ocr_text, archived_doc_id, archived_at, created_at
		FROM inbox_items
		WHERE user_id = $1
	`
	// 初始化 SQL 位置参数列表，首参为当前用户 ID。
	args := []any{userID}
	// 默认排除已归档的闪念记录。
	if !includeArchived {
		query += ` AND archived_at IS NULL`
	}
	// 若指定了非空标签筛选条件，则追加 $2 参数并使用 PostgreSQL ANY 匹配 tags 数组。
	if trimmed := strings.TrimSpace(tag); trimmed != "" {
		args = append(args, trimmed)
		query += ` AND $2 = ANY(tags)`
	}
	// 按创建时间倒序返回最多 200 条记录。
	query += ` ORDER BY created_at DESC LIMIT 200`

	// 执行数据库查询获取结果集游标。
	rows, err := s.rt.Pool().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	// 函数退出时确保关闭游标释放连接。
	defer rows.Close()

	// 初始化空切片，确保无记录时 JSON 序列化返回 [] 而非 null。
	out := []Item{}
	// 逐行扫描并收集闪念记录。
	for rows.Next() {
		// 将当前行映射为 Item 结构。
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		// 追加到结果列表。
		out = append(out, it)
	}
	// 返回扫描结果与迭代期间可能出现的游标错误。
	return out, rows.Err()
}

// Create 新增一条闪念。
func (s *Service) Create(ctx context.Context, userID uuid.UUID, contentMd string, tags []string, ocrText string) (Item, error) {
	// 去除正文首尾空白。
	content := strings.TrimSpace(contentMd)
	// 正文为空时视为无效参数。
	if content == "" {
		return Item{}, ErrInvalid
	}
	// 规范化标签列表（去空白、去 # 前缀并保序去重）。
	cleanTags := normalizeTags(tags)
	// 仅当 OCR 文本非空白时才写入非空指针，否则保持 NULL。
	var ocrPtr *string
	if t := strings.TrimSpace(ocrText); t != "" {
		ocrPtr = &t
	}
	// 插入新闪念记录并返回完整字段。
	row := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO inbox_items (user_id, content_md, tags, ocr_text)
		VALUES ($1, $2, $3, $4)
		RETURNING id, content_md, tags, attachments, ocr_text, archived_doc_id, archived_at, created_at
	`, userID, content, cleanTags, ocrPtr)
	// 扫描并返回创建后的闪念对象。
	return scanItem(row)
}

// Update 更新本人闪念正文或标签。
func (s *Service) Update(ctx context.Context, userID, id uuid.UUID, contentMd *string, tags []string) (Item, error) {
	// 声明用于存放现有闪念记录的变量。
	var cur Item
	// 按闪念 ID 与用户 ID 查询当前记录以确认归属并保留未传字段。
	row := s.rt.Pool().QueryRow(ctx, `
		SELECT id, content_md, tags, attachments, ocr_text, archived_doc_id, archived_at, created_at
		FROM inbox_items WHERE id = $1 AND user_id = $2
	`, id, userID)
	// 扫描查询结果。
	cur, err := scanItem(row)
	// 记录不存在或不属于该用户时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	// 传递其他数据库错误。
	if err != nil {
		return Item{}, err
	}
	// 默认沿用原正文内容。
	content := cur.ContentMd
	// 若请求传入了正文指针，则校验非空后更新。
	if contentMd != nil {
		trimmed := strings.TrimSpace(*contentMd)
		// 显式传空正文时拒绝更新。
		if trimmed == "" {
			return Item{}, ErrInvalid
		}
		content = trimmed
	}
	// 默认沿用原标签列表。
	nextTags := cur.Tags
	// 若请求显式传入标签切片（允许空切片清空标签），则执行规范化覆盖。
	if tags != nil {
		nextTags = normalizeTags(tags)
	}
	// 持久化更新后的正文与标签并返回最新记录。
	row2 := s.rt.Pool().QueryRow(ctx, `
		UPDATE inbox_items SET content_md = $3, tags = $4
		WHERE id = $1 AND user_id = $2
		RETURNING id, content_md, tags, attachments, ocr_text, archived_doc_id, archived_at, created_at
	`, id, userID, content, nextTags)
	// 扫描并返回更新后的闪念对象。
	return scanItem(row2)
}

// Delete 删除本人闪念。
func (s *Service) Delete(ctx context.Context, userID, id uuid.UUID) error {
	// 按闪念 ID 与用户 ID 执行物理删除。
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM inbox_items WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	// 未删除任何行表示记录不存在或无权操作。
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// 删除成功返回 nil。
	return nil
}

// ClusterToDoc 将多条本人闪念合并（若配置了默认 Chat 模型则自动聚类整理）并归档为目标空间文档草稿。
func (s *Service) ClusterToDoc(ctx context.Context, actor space.Actor, spaceID uuid.UUID, itemIDs []uuid.UUID, title, docType string, useAI bool) (doc.Document, error) {
	// 至少需要选择一条闪念才能执行归档。
	if len(itemIDs) == 0 {
		return doc.Document{}, ErrInvalid
	}
	// 未指定目标文档类型时默认使用 faq。
	if docType == "" {
		docType = "faq"
	}
	// 按创建时间升序读取属于当前用户且在指定 ID 集合内的闪念记录。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, content_md, tags, attachments, ocr_text, archived_doc_id, archived_at, created_at
		FROM inbox_items
		WHERE user_id = $1 AND id = ANY($2::uuid[])
		ORDER BY created_at ASC
	`, actor.ID, itemIDs)
	if err != nil {
		return doc.Document{}, err
	}
	// 函数退出时确保关闭游标。
	defer rows.Close()

	// 保存实际查到的本人闪念列表。
	selected := []Item{}
	// 收集所选闪念中的标签集合（当前仅保留未进一步写入文档）。
	tagSet := map[string]bool{}
	// 使用 Builder 拼接全部选中闪念的 Markdown 列表文本。
	var merged strings.Builder
	// 遍历查询结果并构造原始汇总内容。
	for rows.Next() {
		// 扫描单条闪念记录。
		it, err := scanItem(rows)
		if err != nil {
			return doc.Document{}, err
		}
		// 追加至已选中切片。
		selected = append(selected, it)
		// 记录该闪念包含的全部标签。
		for _, t := range it.Tags {
			tagSet[t] = true
		}
		// 写入闪念正文列表项。
		merged.WriteString("- " + it.ContentMd + "\n")
		// 若存在 OCR 文本，则作为子列表项一并附带。
		if it.OCRText != nil && *it.OCRText != "" {
			merged.WriteString("  - OCR: " + *it.OCRText + "\n")
		}
	}
	// 未查询到任何本人闪念时返回 ErrNotFound。
	if len(selected) == 0 {
		return doc.Document{}, ErrNotFound
	}
	// 去除自定义标题首尾空白。
	docTitle := strings.TrimSpace(title)
	// 未提供标题时按当前日期生成默认归档标题。
	if docTitle == "" {
		docTitle = "闪念归档 " + time.Now().Format("2006-01-02")
	}

	// 初始化未经 AI 改写的默认汇总正文作为回退内容。
	body := "# " + docTitle + "\n\n## 原始记录汇总\n\n" + merged.String()
	// 当请求启用 AI 整理且模型配置服务可用时，尝试调用默认 Chat 模型聚类润色。
	if useAI && s.models != nil {
		// 获取默认 Chat 模型；未配置或查询失败时静默沿用原始汇总正文。
		if chatModel, ok, mErr := s.models.DefaultChat(ctx); mErr == nil && ok {
			// 构造系统指令与用户原始闪念消息。
			msgs := []llm.Message{
				{Role: "system", Content: "你是技术文档整理助手。请将用户的零散排错闪念整理成结构化 Markdown 文档（背景/现象/排查步骤/结论与待办），保留命令、错误码与链接。"},
				{Role: "user", Content: merged.String()},
			}
			// 非本地模型在发送前对消息内容执行动态敏感信息脱敏。
			if !chatModel.Endpoint.IsLocal {
				msgs, _ = security.RedactMessages(msgs)
			}
			// 使用 Builder 累积流式返回的 Markdown 内容。
			var aiBuf strings.Builder
			// 调用流式对话接口（最大 4096 tokens），仅当调用成功且输出非空白时覆盖默认正文。
			if _, sErr := s.llmCli.ChatStream(ctx, chatModel.Endpoint, msgs, 4096, func(delta string) error {
				aiBuf.WriteString(delta)
				return nil
			}); sErr == nil && strings.TrimSpace(aiBuf.String()) != "" {
				body = aiBuf.String()
			}
		}
	}

	// 在目标空间中创建非文件夹的归档文档草稿。
	created, err := s.docs.Create(ctx, actor, spaceID, doc.CreateInput{
		IsFolder:  false,
		Title:     docTitle,
		DocType:   docType,
		ContentMd: body,
	})
	if err != nil {
		return doc.Document{}, err
	}
	// 提取实际参与归档的闪念 ID 列表。
	ids := make([]uuid.UUID, len(selected))
	for i, it := range selected {
		ids[i] = it.ID
	}
	// 批量回写闪念的归档文档 ID 与归档时间，忽略回写异常以保留已创建文档。
	_, _ = s.rt.Pool().Exec(ctx, `
		UPDATE inbox_items SET archived_doc_id = $3, archived_at = now()
		WHERE user_id = $1 AND id = ANY($2::uuid[])
	`, actor.ID, ids, created.ID)
	// 返回新建的归档文档对象。
	return created, nil
}

// normalizeTags 去除每个标签的 # 前缀与首尾空白，过滤空项并保序去重。
func normalizeTags(raw []string) []string {
	// 维护已出现的标签集合用于去重。
	seen := map[string]bool{}
	// 初始化空切片确保返回非 nil 切片。
	out := []string{}
	// 逐个清洗并去重原始标签。
	for _, t := range raw {
		// 先去前导 # 再去除首尾空白。
		s := strings.TrimSpace(strings.TrimPrefix(t, "#"))
		// 仅保留非空且尚未出现过的标签。
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	// 返回清洗后的标签切片。
	return out
}

// scanner 抽象 pgx.Row 与 pgx.Rows 的公共 Scan 方法以复用单行映射逻辑。
type scanner interface {
	// Scan 将当前行各列值按顺序写入目标指针。
	Scan(dest ...any) error
}

// scanItem 将单行查询结果扫描为 Item 结构并归一化空集合字段。
func scanItem(row scanner) (Item, error) {
	// 声明待填充的闪念对象。
	var it Item
	// 按 SELECT/RETURNING 列顺序读取全部字段。
	err := row.Scan(&it.ID, &it.ContentMd, &it.Tags, &it.Attachments, &it.OCRText, &it.ArchivedDocID, &it.ArchivedAt, &it.CreatedAt)
	if err != nil {
		return Item{}, err
	}
	// 数据库返回 nil 标签数组时归一化为空切片，防止 JSON 序列化为 null。
	if it.Tags == nil {
		it.Tags = []string{}
	}
	// 附件 JSON 为空时归一化为空 JSON 数组 []。
	if len(it.Attachments) == 0 {
		it.Attachments = json.RawMessage(`[]`)
	}
	// 返回归一化后的闪念记录。
	return it, nil
}

// Handler 暴露闪念收集箱 HTTP 接口。
type Handler struct {
	// svc 指向闪念业务服务实例。
	svc *Service
	// autoSync 表示闪念更新后触发的可选自动同步回调，为 nil 时不执行。
	autoSync func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID)
}

// NewHandler 创建处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// SetAutoSync 注入闪念更新后自动推送到已绑定团队目标的回调。
func (h *Handler) SetAutoSync(fn func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID)) {
	// 保存外部注入的自动同步回调函数。
	h.autoSync = fn
}

// actorFrom 从 HTTP 请求上下文中提取当前用户并转换为空间权限操作者结构。
func actorFrom(r *http.Request) space.Actor {
	// 读取鉴权中间件写入的用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 构造并返回 space.Actor。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// List 处理查询当前用户闪念列表的 HTTP 请求。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 读取当前认证用户。
	user, _ := middleware.UserFrom(r.Context())
	// 解析 archived 查询参数，仅值为 "true" 时包含已归档闪念。
	includeArchived := r.URL.Query().Get("archived") == "true"
	// 调用服务层按可选 tag 筛选查询闪念列表。
	items, err := h.svc.List(r.Context(), user.ID, r.URL.Query().Get("tag"), includeArchived)
	if err != nil {
		// 统一映射并输出错误响应。
		writeErr(w, r, err)
		return
	}
	// 返回 200 与闪念列表。
	httpx.Data(w, http.StatusOK, items)
}

// Create 处理新增闪念的 HTTP 请求。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 定义新增闪念请求体结构。
	var in struct {
		// ContentMd 表示闪念 Markdown 正文。
		ContentMd string `json:"content_md"`
		// Tags 表示初始标签列表。
		Tags []string `json:"tags"`
		// OCRText 表示可选的 OCR 文本。
		OCRText string `json:"ocr_text"`
	}
	// 解析 JSON 请求体，失败时返回 400。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 读取当前认证用户。
	user, _ := middleware.UserFrom(r.Context())
	// 调用服务层创建闪念。
	item, err := h.svc.Create(r.Context(), user.ID, in.ContentMd, in.Tags, in.OCRText)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 201 与新建的闪念对象。
	httpx.Data(w, http.StatusCreated, item)
}

// Update 处理更新本人闪念正文或标签的 HTTP 请求。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 解析路由参数中的闪念 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "闪念标识无效")
		return
	}
	// 定义更新闪念请求体结构。
	var in struct {
		// ContentMd 为可选更新正文指针；nil 表示不修改正文。
		ContentMd *string `json:"content_md"`
		// Tags 为可选更新标签切片；nil 表示不修改标签。
		Tags []string `json:"tags"`
	}
	// 解析 JSON 请求体，失败时返回 400。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 读取当前认证用户。
	user, _ := middleware.UserFrom(r.Context())
	// 调用服务层执行更新。
	item, err := h.svc.Update(r.Context(), user.ID, id, in.ContentMd, in.Tags)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 若已注入自动同步回调，则触发该闪念向绑定团队目标的同步推送。
	if h.autoSync != nil {
		h.autoSync(r.Context(), space.Actor{ID: user.ID, GlobalRole: user.Role}, "inbox", item.ID)
	}
	// 返回 200 与更新后的闪念对象。
	httpx.Data(w, http.StatusOK, item)
}

// Delete 处理删除本人闪念的 HTTP 请求。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 解析路由参数中的闪念 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "闪念标识无效")
		return
	}
	// 读取当前认证用户。
	user, _ := middleware.UserFrom(r.Context())
	// 调用服务层删除指定闪念。
	if err := h.svc.Delete(r.Context(), user.ID, id); err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 与删除成功标志。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Cluster 处理将多条闪念聚类归档为目标空间文档的 HTTP 请求。
func (h *Handler) Cluster(w http.ResponseWriter, r *http.Request) {
	// 定义归档聚类请求体结构。
	var in struct {
		// SpaceID 表示目标归档空间 ID。
		SpaceID uuid.UUID `json:"space_id"`
		// ItemIDs 表示待合并归档的闪念 ID 列表。
		ItemIDs []uuid.UUID `json:"item_ids"`
		// Title 表示目标文档自定义标题，为空时按日期自动生成。
		Title string `json:"title"`
		// DocType 表示目标文档类型，为空时默认 faq。
		DocType string `json:"doc_type"`
		// UseAI 表示是否启用默认 Chat 模型整理汇总内容。
		UseAI bool `json:"use_ai"`
	}
	// 解析 JSON 请求体，失败时返回 400。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层执行闪念聚类并创建归档文档草稿。
	d, err := h.svc.ClusterToDoc(r.Context(), actorFrom(r), in.SpaceID, in.ItemIDs, in.Title, in.DocType, in.UseAI)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 201 与新建文档对象。
	httpx.Data(w, http.StatusCreated, d)
}

// writeErr 将闪念模块业务错误映射为统一 HTTP 错误响应并记录未知异常日志。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	// 闪念或关联空间/文档不存在时返回 404。
	case errors.Is(err, ErrNotFound), errors.Is(err, doc.ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "闪念或空间不存在")
	// 请求内容为空或参数非法时返回 400。
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "内容不能为空或参数无效")
	// 无权写入目标空间或文档时返回 403。
	case errors.Is(err, doc.ErrForbidden), errors.Is(err, space.ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权写入目标空间")
	// 未预期内部错误记录结构化日志并返回 500。
	default:
		slog.Error("inbox error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
