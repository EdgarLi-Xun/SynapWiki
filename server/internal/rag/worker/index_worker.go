// Package worker 实现 RAG 文档异步分块、批量向量化与索引重建的 River 后台任务及入队适配器。
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pgvector/pgvector-go"
	"github.com/riverqueue/river"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/chunker"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
)

// IndexDocArgs 是文档异步分块与向量化的 River 任务参数。
type IndexDocArgs struct {
	// DocumentID 为待执行索引的文档主键 ID。
	DocumentID uuid.UUID `json:"document_id"`
	// Force 为 true 时忽略内容哈希比对，强制重建向量分块。
	Force bool `json:"force,omitempty"`
}

// Kind 返回 River 任务类型标识。
func (IndexDocArgs) Kind() string { return "rag_index_doc" }

// InsertOpts 限制最大重试次数，避免异常模型反复打爆日志或额度。
func (IndexDocArgs) InsertOpts() river.InsertOpts {
	// 最多允许 River 重试执行 3 次。
	return river.InsertOpts{MaxAttempts: 3}
}

// Indexer 供 doc 服务在业务事务内入队或清理旧分块。
type Indexer struct {
	// rt 为应用运行时句柄，用于访问数据库连接池与 River 队列客户端。
	rt *runtime.Runtime
}

// NewIndexer 创建索引入队适配器。
func NewIndexer(rt *runtime.Runtime) *Indexer {
	// 绑定运行时句柄并返回适配器实例。
	return &Indexer{rt: rt}
}

// EnqueueTx 在当前数据库事务内写入异步向量化任务。
func (i *Indexer) EnqueueTx(ctx context.Context, tx pgx.Tx, docID uuid.UUID, force bool) error {
	// 适配器或运行时未初始化时安全跳过。
	if i == nil || i.rt == nil {
		return nil
	}
	// 获取 River 队列客户端。
	client := i.rt.River()
	// 队列未启用时跳过入队。
	if client == nil {
		return nil
	}
	// 随业务事务原子写入索引任务，保证事务回滚时不产生脏任务。
	_, err := client.InsertTx(ctx, tx, IndexDocArgs{DocumentID: docID, Force: force}, nil)
	return err
}

// ClearChunksTx 在当前事务内删除某文档全部检索分块。
func (i *Indexer) ClearChunksTx(ctx context.Context, tx pgx.Tx, docID uuid.UUID) error {
	// 在传入事务中物理删除目标文档的所有分块记录。
	_, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE document_id = $1`, docID)
	return err
}

// ReindexAllActive 批量为所有未删除、非目录且未排除 AI 的文档入队强制重建向量任务（用于切换默认 Embedding 模型后）。
func (i *Indexer) ReindexAllActive(ctx context.Context) (int, error) {
	// 任一依赖缺失时直接返回 0，避免空指针。
	if i == nil || i.rt == nil || i.rt.Pool() == nil || i.rt.River() == nil {
		return 0, nil
	}
	// 按更新时间倒序查询所有需要参与 AI 检索的有效文档 ID。
	rows, err := i.rt.Pool().Query(ctx, `
		SELECT id FROM documents
		WHERE deleted_at IS NULL AND is_folder = false AND exclude_from_ai = false
		ORDER BY updated_at DESC
	`)
	if err != nil {
		// 查询失败直接返回错误。
		return 0, err
	}
	// 函数退出前关闭游标释放连接。
	defer rows.Close()
	// 收集待入队的全部文档 ID。
	ids := []uuid.UUID{}
	for rows.Next() {
		// 扫描单行文档 ID。
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			// 扫描失败提前中止并返回错误。
			return 0, err
		}
		// 追加到待入队列表。
		ids = append(ids, id)
	}
	// 检查结果集遍历期间是否出现错误。
	if err := rows.Err(); err != nil {
		return 0, err
	}
	// 统计成功入队的文档数量。
	queued := 0
	// 逐篇入队强制重建任务。
	for _, id := range ids {
		// 向 River 插入 Force=true 的索引任务。
		if _, err := i.rt.River().Insert(ctx, IndexDocArgs{DocumentID: id, Force: true}, nil); err != nil {
			// 单篇入队失败仅记录警告并继续处理后续文档。
			slog.Warn("enqueue reindex doc failed", "doc_id", id, "err", err)
			continue
		}
		// 入队成功后将文档索引状态重置为 pending 并清空历史错误。
		_, _ = i.rt.Pool().Exec(ctx, `UPDATE documents SET index_status = 'pending', index_error = NULL WHERE id = $1`, id)
		// 累加成功入队计数。
		queued++
	}
	// 返回本次成功入队的文档总数。
	return queued, nil
}

// IndexDocWorker 执行文档 AST 分块、批量向量化与原子替换。
type IndexDocWorker struct {
	// WorkerDefaults 提供 River Worker 接口的默认方法实现。
	river.WorkerDefaults[IndexDocArgs]
	// rt 为应用运行时句柄，用于访问数据库连接池。
	rt *runtime.Runtime
	// models 为模型配置服务，用于读取默认 Embedding 模型配置。
	models *modelcfg.Service
	// llmCli 为调用上游向量接口的 HTTP 客户端。
	llmCli *llm.Client
}

// NewIndexDocWorker 创建向量化 Worker。
func NewIndexDocWorker(rt *runtime.Runtime, models *modelcfg.Service) *IndexDocWorker {
	// 构造 Worker 并为向量请求设置 45 秒超时客户端。
	return &IndexDocWorker{
		rt:     rt,
		models: models,
		llmCli: llm.NewClient(45 * time.Second),
	}
}

// Register 向 River Workers 注册 IndexDocWorker。
func (w *IndexDocWorker) Register(workers *river.Workers) error {
	// 使用类型安全辅助函数将 Worker 注册进 River 执行器集合。
	return river.AddWorkerSafely(workers, w)
}

// docRow 保存索引任务执行所需的文档及所属空间联查字段。
type docRow struct {
	// id 为文档主键 ID。
	id uuid.UUID
	// spaceID 为文档所属空间 ID。
	spaceID uuid.UUID
	// spaceName 为所属空间名称，用于注入分块上下文。
	spaceName string
	// spaceType 为所属空间类型（如 personal、team）。
	spaceType string
	// spaceVis 为所属空间默认可见性。
	spaceVis string
	// docVis 为文档级可见性覆盖值，为空表示继承空间可见性。
	docVis *string
	// docOwnerID 为文档所有者用户 ID。
	docOwnerID uuid.UUID
	// docType 为文档类型标识。
	docType string
	// docStatus 为文档生命周期状态。
	docStatus string
	// nextReviewAt 为文档下次复核时间，可为空。
	nextReviewAt *time.Time
	// dirPath 为文档祖先目录标题按层级拼接的可读路径。
	dirPath string
	// title 为文档标题。
	title string
	// contentMd 为文档 Markdown 正文内容。
	contentMd string
	// excludeFromAI 标识是否将文档排除在 AI 检索与索引之外。
	excludeFromAI bool
	// indexStatus 为当前索引状态（pending、indexing、ready、failed、excluded）。
	indexStatus string
	// contentHash 为上次成功索引时的正文 SHA-256 哈希，可为空。
	contentHash *string
	// isFolder 标识该节点是否为目录。
	isFolder bool
	// deleted 标识文档是否已被软删除（由 deleted_at 非空推导）。
	deleted bool
}

// EffectiveVisibility 计算文档最终生效可见性，供检索层反范式冗余过滤。
func EffectiveVisibility(spaceType, spaceVis string, docVis *string) string {
	// 个人空间下的文档始终视为私有。
	if spaceType == "personal" {
		return "private"
	}
	// 文档显式设置了非空可见性时优先生效。
	if docVis != nil && strings.TrimSpace(*docVis) != "" {
		return strings.TrimSpace(*docVis)
	}
	// 否则继承空间级非空可见性。
	if strings.TrimSpace(spaceVis) != "" {
		return strings.TrimSpace(spaceVis)
	}
	// 缺失配置时按最保守策略回退为私有。
	return "private"
}

// ShouldSkipIndex 判断是否可依据 SHA-256 哈希跳过重复向量化。
func ShouldSkipIndex(force bool, indexStatus string, prevHash *string, nextHash string, chunkCount int) bool {
	// 强制重建、尚无分块、状态非 ready 或缺失历史哈希时不可跳过。
	if force || chunkCount <= 0 || indexStatus != "ready" || prevHash == nil {
		return false
	}
	// 仅在正文哈希完全一致时跳过。
	return *prevHash == nextHash
}

// Work 执行单篇文档索引任务。
func (w *IndexDocWorker) Work(ctx context.Context, job *river.Job[IndexDocArgs]) error {
	// 记录任务开始时间以统计总耗时。
	start := time.Now()
	// 获取数据库连接池。
	pool := w.rt.Pool()
	if pool == nil {
		// 连接池不可用时返回错误交由 River 重试。
		return fmt.Errorf("runtime pool unavailable")
	}
	// 提取任务参数中的文档 ID。
	docID := job.Args.DocumentID

	// 联查文档元数据、正文及所属空间配置。
	row, err := w.loadDoc(ctx, docID)
	// 文档已不存在时视为幂等跳过，不再重试。
	if errors.Is(err, pgx.ErrNoRows) {
		slog.Debug("rag index skipped: document missing", "doc_id", docID, "job_id", job.ID)
		return nil
	}
	if err != nil {
		// 数据库查询失败记录错误日志并返回以便重试。
		slog.Error("rag index load document failed", "doc_id", docID, "attempt", job.Attempt, "err", err)
		return err
	}
	// 已删除、目录节点或排除 AI 的文档需清理历史分块并标记为 excluded。
	if row.deleted || row.isFolder || row.excludeFromAI {
		// 开启事务原子执行清理与状态更新。
		tx, txErr := pool.Begin(ctx)
		if txErr != nil {
			return txErr
		}
		// 确保异常退出时回滚事务。
		defer tx.Rollback(ctx)
		// 删除该文档下全部检索分块（包含 OCR 分块）。
		if _, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE document_id = $1`, docID); err != nil {
			return err
		}
		// 更新文档索引状态为 excluded 并清空错误信息。
		if _, err := tx.Exec(ctx, `UPDATE documents SET index_status = 'excluded', index_error = NULL, updated_at = now() WHERE id = $1`, docID); err != nil {
			return err
		}
		// 提交清理事务。
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		// 输出调试日志记录排除原因。
		slog.Debug("rag index excluded", "doc_id", docID, "deleted", row.deleted, "is_folder", row.isFolder, "exclude_from_ai", row.excludeFromAI)
		return nil
	}

	// 计算当前 Markdown 正文的 SHA-256 哈希。
	nextHash := crypto.SHA256Hex(row.contentMd)
	// 查询当前文档已存在的分块数量，忽略统计失败以保守触发重建。
	var chunkCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM document_chunks WHERE document_id = $1`, docID).Scan(&chunkCount)
	// 非强制且内容未变化时跳过重复向量化。
	if ShouldSkipIndex(job.Args.Force, row.indexStatus, row.contentHash, nextHash, chunkCount) {
		slog.Debug("rag index skipped: hash unchanged", "doc_id", docID, "chunk_count", chunkCount)
		return nil
	}

	// 读取系统配置的默认 Embedding 模型端点。
	embedModel, ok, err := w.models.DefaultEmbedding(ctx)
	if err != nil {
		// 读取配置失败时标记文档为 failed 并返回错误。
		slog.Error("rag index load embedding model failed", "doc_id", docID, "attempt", job.Attempt, "err", err)
		w.markFailed(ctx, docID, "读取默认 Embedding 模型失败")
		return err
	}
	// 尚未配置默认 Embedding 模型时挂起为 pending，不触发无意义重试。
	if !ok {
		slog.Warn("rag index deferred: no default embedding model configured", "doc_id", docID)
		_, _ = pool.Exec(ctx, `UPDATE documents SET index_status = 'pending', index_error = '未配置默认 Embedding 模型，配置后可重试索引' WHERE id = $1`, docID)
		return nil
	}

	// 标记文档进入 indexing 状态并清除旧错误信息。
	_, _ = pool.Exec(ctx, `UPDATE documents SET index_status = 'indexing', index_error = NULL WHERE id = $1`, docID)

	// 携带空间名与可读目录路径上下文执行 Markdown AST 分块。
	parsed := chunker.ChunkMarkdown(chunker.Options{
		SpaceName: row.spaceName,
		DirPath:   row.dirPath,
	}, row.contentMd)

	// 将 frontmatter 序列化为 JSON，空结果兜底为空对象。
	fmBytes, _ := json.Marshal(parsed.Frontmatter)
	if len(fmBytes) == 0 {
		fmBytes = []byte(`{}`)
	}

	// 正文未切分出任何分块时，清理非 OCR 旧分块并直接将文档标记为 ready。
	if len(parsed.Chunks) == 0 {
		// 开启事务原子更新分块与文档元数据。
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		// 确保异常退出时回滚事务。
		defer tx.Rollback(ctx)
		// 仅删除正文分块，保留独立维护的 ocr_image 分块。
		if _, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE document_id = $1 AND chunk_kind <> 'ocr_image'`, docID); err != nil {
			return err
		}
		// 回写 frontmatter、标签、正文哈希并置状态为 ready。
		if _, err := tx.Exec(ctx, `
			UPDATE documents
			SET frontmatter = $2, tags = $3, content_hash = $4, index_status = 'ready', index_error = NULL
			WHERE id = $1
		`, docID, fmBytes, parsed.Tags, nextHash); err != nil {
			return err
		}
		// 提交事务并返回结果。
		return tx.Commit(ctx)
	}

	// 提取所有分块文本用于批量向量化请求。
	texts := make([]string, len(parsed.Chunks))
	for i, ch := range parsed.Chunks {
		texts[i] = ch.Content
	}
	// 调用上游 Embedding 模型批量生成向量。
	vectors, err := w.llmCli.Embed(ctx, embedModel.Endpoint, texts)
	if err != nil {
		// 截断错误信息后记录日志、落库 failed 状态并返回错误。
		msg := truncateErr(err.Error())
		slog.Error("rag index embed failed", "doc_id", docID, "model", embedModel.Endpoint.ModelIdentifier, "chunk_count", len(texts), "attempt", job.Attempt, "err", msg)
		w.markFailed(ctx, docID, msg)
		return err
	}
	// 校验返回向量数量与分块数一致且向量维度非空。
	if len(vectors) != len(parsed.Chunks) || len(vectors[0]) == 0 {
		msg := "Embedding 返回数量或维度异常"
		slog.Error("rag index invalid embedding result", "doc_id", docID, "expected", len(parsed.Chunks), "got", len(vectors))
		w.markFailed(ctx, docID, msg)
		return fmt.Errorf("%s", msg)
	}
	// 记录本次生成向量的维度。
	dim := len(vectors[0])
	// 计算文档最终生效可见性，冗余写入分块表以加速权限过滤。
	effVis := EffectiveVisibility(row.spaceType, row.spaceVis, row.docVis)

	// 开启数据库事务原子替换旧分块并更新文档元数据。
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	// 确保异常退出时回滚事务。
	defer tx.Rollback(ctx)

	// 删除历史正文分块，保留独立生成的 ocr_image 分块。
	if _, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE document_id = $1 AND chunk_kind <> 'ocr_image'`, docID); err != nil {
		return err
	}
	// 逐个写入新分块及其向量记录。
	for i, ch := range parsed.Chunks {
		// 代码块语言非空时转为指针写入可空列。
		var codeLang *string
		if ch.CodeLang != "" {
			v := ch.CodeLang
			codeLang = &v
		}
		// 封装为 pgvector 驱动支持的向量类型。
		vec := pgvector.NewVector(vectors[i])
		// 插入单条文档分块及冗余检索元数据。
		if _, err := tx.Exec(ctx, `
			INSERT INTO document_chunks (
				document_id, space_id, space_type, doc_owner_id, effective_vis,
				doc_type, doc_status, doc_next_review_at,
				chunk_index, heading_path, content, chunk_kind, code_lang, token_count,
				embedding_model_id, embedding_dim, embedding
			)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
		`,
			docID, row.spaceID, row.spaceType, row.docOwnerID, effVis,
			row.docType, row.docStatus, row.nextReviewAt,
			ch.Index, ch.HeadingPath, ch.Content, ch.ChunkKind, codeLang, ch.TokenCount,
			embedModel.ID, dim, vec,
		); err != nil {
			// 写入分块失败时落库 failed 状态并返回错误触发回滚。
			w.markFailed(ctx, docID, "写入向量分块失败")
			return err
		}
	}
	// 更新文档 frontmatter、标签、正文哈希，并置索引状态为 ready。
	if _, err := tx.Exec(ctx, `
		UPDATE documents
		SET frontmatter = $2, tags = $3, content_hash = $4, index_status = 'ready', index_error = NULL
		WHERE id = $1
	`, docID, fmBytes, parsed.Tags, nextHash); err != nil {
		return err
	}
	// 提交分块替换事务。
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// 记录索引完成指标日志。
	slog.Info("rag index completed",
		"doc_id", docID,
		"space_id", row.spaceID,
		"chunk_count", len(parsed.Chunks),
		"embedding_dim", dim,
		"model", embedModel.Endpoint.ModelIdentifier,
		"duration_ms", time.Since(start).Milliseconds(),
	)
	return nil
}

// loadDoc 联查文档及其所属空间的索引所需字段。
func (w *IndexDocWorker) loadDoc(ctx context.Context, docID uuid.UUID) (docRow, error) {
	// 接收查询结果的结构体与可空软删时间。
	var r docRow
	var deletedAt *time.Time
	// 联表查询 documents 与 spaces，并将 ltree 祖先节点标题聚合为可读目录路径。
	err := w.rt.Pool().QueryRow(ctx, `
		SELECT d.id, d.space_id, s.name, s.space_type, s.visibility,
		       d.visibility, d.owner_id, d.doc_type, d.status, d.next_review_at,
		       COALESCE((
		           SELECT string_agg(btrim(a.title), ' > ' ORDER BY nlevel(a.tree_path))
		           FROM documents a
		           WHERE a.space_id = d.space_id
		             AND a.tree_path @> d.tree_path
		             AND a.id <> d.id
		             AND a.deleted_at IS NULL
		             AND btrim(a.title) <> ''
		       ), ''),
		       d.title, d.content_md, d.exclude_from_ai,
		       d.index_status, d.content_hash, d.is_folder, d.deleted_at
		FROM documents d
		JOIN spaces s ON s.id = d.space_id
		WHERE d.id = $1
	`, docID).Scan(
		&r.id, &r.spaceID, &r.spaceName, &r.spaceType, &r.spaceVis,
		&r.docVis, &r.docOwnerID, &r.docType, &r.docStatus, &r.nextReviewAt,
		&r.dirPath, &r.title, &r.contentMd, &r.excludeFromAI,
		&r.indexStatus, &r.contentHash, &r.isFolder, &deletedAt,
	)
	// 根据 deleted_at 是否为空推导软删除布尔标记。
	r.deleted = deletedAt != nil
	// 返回扫描结果与可能的查询错误。
	return r, err
}

// markFailed 将指定文档的索引状态更新为 failed 并记录截断后的错误信息。
func (w *IndexDocWorker) markFailed(ctx context.Context, docID uuid.UUID, msg string) {
	// 连接池可用时执行状态回写，忽略更新错误以保留原始故障。
	if pool := w.rt.Pool(); pool != nil {
		_, _ = pool.Exec(ctx, `UPDATE documents SET index_status = 'failed', index_error = $2 WHERE id = $1`, docID, truncateErr(msg))
	}
}

// truncateErr 去除首尾空白并将错误信息截断至 300 字节以内。
func truncateErr(raw string) string {
	// 去除首尾空白字符。
	s := strings.TrimSpace(raw)
	// 超过 300 字节时执行截断。
	if len(s) > 300 {
		return s[:300]
	}
	// 返回处理后的错误文本。
	return s
}
