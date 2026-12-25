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
	DocumentID uuid.UUID `json:"document_id"`
	Force      bool      `json:"force,omitempty"`
}

// Kind 返回 River 任务类型标识。
func (IndexDocArgs) Kind() string { return "rag_index_doc" }

// InsertOpts 限制最大重试次数，避免异常模型反复打爆日志或额度。
func (IndexDocArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3}
}

// Indexer 供 doc 服务在业务事务内入队或清理旧分块。
type Indexer struct {
	rt *runtime.Runtime
}

// NewIndexer 创建索引入队适配器。
func NewIndexer(rt *runtime.Runtime) *Indexer {
	return &Indexer{rt: rt}
}

// EnqueueTx 在当前数据库事务内写入异步向量化任务。
func (i *Indexer) EnqueueTx(ctx context.Context, tx pgx.Tx, docID uuid.UUID, force bool) error {
	if i == nil || i.rt == nil {
		return nil
	}
	client := i.rt.River()
	if client == nil {
		return nil
	}
	_, err := client.InsertTx(ctx, tx, IndexDocArgs{DocumentID: docID, Force: force}, nil)
	return err
}

// ClearChunksTx 在当前事务内删除某文档全部检索分块。
func (i *Indexer) ClearChunksTx(ctx context.Context, tx pgx.Tx, docID uuid.UUID) error {
	_, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE document_id = $1`, docID)
	return err
}

// IndexDocWorker 执行文档 AST 分块、批量向量化与原子替换。
type IndexDocWorker struct {
	river.WorkerDefaults[IndexDocArgs]
	rt       *runtime.Runtime
	models   *modelcfg.Service
	llmCli   *llm.Client
}

// NewIndexDocWorker 创建向量化 Worker。
func NewIndexDocWorker(rt *runtime.Runtime, models *modelcfg.Service) *IndexDocWorker {
	return &IndexDocWorker{
		rt:     rt,
		models: models,
		llmCli: llm.NewClient(45 * time.Second),
	}
}

// Register 向 River Workers 注册 IndexDocWorker。
func (w *IndexDocWorker) Register(workers *river.Workers) error {
	return river.AddWorkerSafely(workers, w)
}

type docRow struct {
	id            uuid.UUID
	spaceID       uuid.UUID
	spaceName     string
	spaceType     string
	spaceVis      string
	docVis        *string
	docOwnerID    uuid.UUID
	docType       string
	docStatus     string
	nextReviewAt  *time.Time
	treePath      string
	title         string
	contentMd     string
	excludeFromAI bool
	indexStatus   string
	contentHash   *string
	isFolder      bool
	deleted       bool
}

// EffectiveVisibility 计算文档最终生效可见性，供检索层反范式冗余过滤。
func EffectiveVisibility(spaceType, spaceVis string, docVis *string) string {
	if spaceType == "personal" {
		return "private"
	}
	if docVis != nil && strings.TrimSpace(*docVis) != "" {
		return strings.TrimSpace(*docVis)
	}
	if strings.TrimSpace(spaceVis) != "" {
		return strings.TrimSpace(spaceVis)
	}
	return "private"
}

// ShouldSkipIndex 判断是否可依据 SHA-256 哈希跳过重复向量化。
func ShouldSkipIndex(force bool, indexStatus string, prevHash *string, nextHash string, chunkCount int) bool {
	if force || chunkCount <= 0 || indexStatus != "ready" || prevHash == nil {
		return false
	}
	return *prevHash == nextHash
}

// Work 执行单篇文档索引任务。
func (w *IndexDocWorker) Work(ctx context.Context, job *river.Job[IndexDocArgs]) error {
	start := time.Now()
	pool := w.rt.Pool()
	if pool == nil {
		return fmt.Errorf("runtime pool unavailable")
	}
	docID := job.Args.DocumentID

	row, err := w.loadDoc(ctx, docID)
	if errors.Is(err, pgx.ErrNoRows) {
		slog.Debug("rag index skipped: document missing", "doc_id", docID, "job_id", job.ID)
		return nil
	}
	if err != nil {
		slog.Error("rag index load document failed", "doc_id", docID, "attempt", job.Attempt, "err", err)
		return err
	}
	if row.deleted || row.isFolder || row.excludeFromAI {
		tx, txErr := pool.Begin(ctx)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE document_id = $1`, docID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE documents SET index_status = 'excluded', index_error = NULL, updated_at = now() WHERE id = $1`, docID); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		slog.Debug("rag index excluded", "doc_id", docID, "deleted", row.deleted, "is_folder", row.isFolder, "exclude_from_ai", row.excludeFromAI)
		return nil
	}

	nextHash := crypto.SHA256Hex(row.contentMd)
	var chunkCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM document_chunks WHERE document_id = $1`, docID).Scan(&chunkCount)
	if ShouldSkipIndex(job.Args.Force, row.indexStatus, row.contentHash, nextHash, chunkCount) {
		slog.Debug("rag index skipped: hash unchanged", "doc_id", docID, "chunk_count", chunkCount)
		return nil
	}

	embedModel, ok, err := w.models.DefaultEmbedding(ctx)
	if err != nil {
		slog.Error("rag index load embedding model failed", "doc_id", docID, "attempt", job.Attempt, "err", err)
		w.markFailed(ctx, docID, "读取默认 Embedding 模型失败")
		return err
	}
	if !ok {
		slog.Warn("rag index deferred: no default embedding model configured", "doc_id", docID)
		_, _ = pool.Exec(ctx, `UPDATE documents SET index_status = 'pending', index_error = '未配置默认 Embedding 模型，配置后可重试索引' WHERE id = $1`, docID)
		return nil
	}

	_, _ = pool.Exec(ctx, `UPDATE documents SET index_status = 'indexing', index_error = NULL WHERE id = $1`, docID)

	parsed := chunker.ChunkMarkdown(chunker.Options{
		SpaceName: row.spaceName,
		DirPath:   row.treePath,
	}, row.contentMd)

	fmBytes, _ := json.Marshal(parsed.Frontmatter)
	if len(fmBytes) == 0 {
		fmBytes = []byte(`{}`)
	}

	if len(parsed.Chunks) == 0 {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE document_id = $1 AND chunk_kind <> 'ocr_image'`, docID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE documents
			SET frontmatter = $2, tags = $3, content_hash = $4, index_status = 'ready', index_error = NULL
			WHERE id = $1
		`, docID, fmBytes, parsed.Tags, nextHash); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}

	texts := make([]string, len(parsed.Chunks))
	for i, ch := range parsed.Chunks {
		texts[i] = ch.Content
	}
	vectors, err := w.llmCli.Embed(ctx, embedModel.Endpoint, texts)
	if err != nil {
		msg := truncateErr(err.Error())
		slog.Error("rag index embed failed", "doc_id", docID, "model", embedModel.Endpoint.ModelIdentifier, "chunk_count", len(texts), "attempt", job.Attempt, "err", msg)
		w.markFailed(ctx, docID, msg)
		return err
	}
	if len(vectors) != len(parsed.Chunks) || len(vectors[0]) == 0 {
		msg := "Embedding 返回数量或维度异常"
		slog.Error("rag index invalid embedding result", "doc_id", docID, "expected", len(parsed.Chunks), "got", len(vectors))
		w.markFailed(ctx, docID, msg)
		return fmt.Errorf("%s", msg)
	}
	dim := len(vectors[0])
	effVis := EffectiveVisibility(row.spaceType, row.spaceVis, row.docVis)

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE document_id = $1 AND chunk_kind <> 'ocr_image'`, docID); err != nil {
		return err
	}
	for i, ch := range parsed.Chunks {
		var codeLang *string
		if ch.CodeLang != "" {
			v := ch.CodeLang
			codeLang = &v
		}
		vec := pgvector.NewVector(vectors[i])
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
			w.markFailed(ctx, docID, "写入向量分块失败")
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE documents
		SET frontmatter = $2, tags = $3, content_hash = $4, index_status = 'ready', index_error = NULL
		WHERE id = $1
	`, docID, fmBytes, parsed.Tags, nextHash); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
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

func (w *IndexDocWorker) loadDoc(ctx context.Context, docID uuid.UUID) (docRow, error) {
	var r docRow
	var deletedAt *time.Time
	err := w.rt.Pool().QueryRow(ctx, `
		SELECT d.id, d.space_id, s.name, s.space_type, s.visibility,
		       d.visibility, d.owner_id, d.doc_type, d.status, d.next_review_at,
		       d.tree_path::text, d.title, d.content_md, d.exclude_from_ai,
		       d.index_status, d.content_hash, d.is_folder, d.deleted_at
		FROM documents d
		JOIN spaces s ON s.id = d.space_id
		WHERE d.id = $1
	`, docID).Scan(
		&r.id, &r.spaceID, &r.spaceName, &r.spaceType, &r.spaceVis,
		&r.docVis, &r.docOwnerID, &r.docType, &r.docStatus, &r.nextReviewAt,
		&r.treePath, &r.title, &r.contentMd, &r.excludeFromAI,
		&r.indexStatus, &r.contentHash, &r.isFolder, &deletedAt,
	)
	r.deleted = deletedAt != nil
	return r, err
}

func (w *IndexDocWorker) markFailed(ctx context.Context, docID uuid.UUID, msg string) {
	if pool := w.rt.Pool(); pool != nil {
		_, _ = pool.Exec(ctx, `UPDATE documents SET index_status = 'failed', index_error = $2 WHERE id = $1`, docID, truncateErr(msg))
	}
}

func truncateErr(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) > 300 {
		return s[:300]
	}
	return s
}
