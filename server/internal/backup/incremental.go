// Package backup 提供实例备份归档、增量差异包生成、完整性校验、调度及单空间合并导入能力。
// 本文件实现增量备份包生成、只读归档完整性校验、每日自动校验调度及对应 HTTP 处理器。
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/version"
)

// sha256BytesHex 计算字节切片的 SHA-256 摘要并返回小写十六进制字符串。
func sha256BytesHex(data []byte) string {
	// 计算输入数据的 32 字节 SHA-256 摘要。
	sum := sha256.Sum256(data)
	// 将摘要字节数组编码为十六进制字符串返回。
	return hex.EncodeToString(sum[:])
}

// incrementalTables 定义增量备份需要按时间戳筛选导出的业务表清单。
var incrementalTables = []string{
	"documents",          // 文档表，按 updated_at 增量筛选
	"roadmaps",           // 路线图表，按 updated_at 增量筛选
	"roadmap_stages",     // 路线图阶段表，按 created_at 增量筛选
	"roadmap_nodes",      // 路线图节点表，按 created_at 增量筛选
	"document_revisions", // 文档历史修订表，按 created_at 增量筛选
	"code_snippets",      // 代码片段表，按 updated_at 增量筛选
	"document_templates", // 文档模板表，按 created_at 增量筛选
	"doc_requests",       // 文档需求单表，按 updated_at 增量筛选
	"inbox_items",        // 收件箱条目表，按 created_at 增量筛选
}

// CreateIncremental 生成自上次就绪全量或增量备份以来变更记录的轻量差异包（.sw-backup.tar.gz），并写入备份记录表。
func (s *Service) CreateIncremental(ctx context.Context, createdBy *uuid.UUID) (BackupRecord, error) {
	// 保存基准备份记录 ID 与增量起始时间戳。
	var (
		baseID  *uuid.UUID // 最近一次 ready 状态的全量或增量备份 ID，无基准时为 nil
		sinceAt time.Time  // 增量筛选起始时间，取基准记录的 completed_at，为空时回退 created_at
	)
	// 查询最近一次就绪的全量或增量备份作为增量基准；无记录或查询失败时忽略错误，后续全量导出目标表。
	_ = s.rt.Pool().QueryRow(ctx, `
		SELECT id, COALESCE(completed_at, created_at)
		FROM backup_records
		WHERE status = 'ready' AND backup_type IN ('full', 'incremental')
		ORDER BY created_at DESC LIMIT 1
	`).Scan(&baseID, &sinceAt)

	// 读取当前数据库 schema 版本号写入清单和备份记录。
	ver, _ := s.currentSchemaVersion(ctx)
	// 生成包含 UTC 时间戳与 6 位随机 UUID 前缀的增量备份文件名。
	filename := fmt.Sprintf("synapwiki-inc-%s-%s%s", time.Now().UTC().Format("20060102-150405"), uuid.NewString()[:6], BackupFileSuffix)
	// 拼接本地备份目录下的目标归档文件路径。
	destPath := filepath.Join(s.backupDir, filename)

	// 以仅属主可读写权限（0600）创建或截断目标归档文件。
	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	// 打开或创建文件失败时直接返回错误。
	if err != nil {
		return BackupRecord{}, err
	}
	// 在底层文件之上包装 gzip 压缩写入器。
	gzw := gzip.NewWriter(f)
	// 在 gzip 写入器之上包装 tar 归档写入器。
	tw := tar.NewWriter(gzw)

	// 初始化清单中的文件元数据列表与各表导出行数统计映射。
	filesMeta := []FileEntry{}
	rowCounts := map[string]int64{}
	// 逐表查询变更记录并打包为 data/<table>.ndjson。
	for _, tbl := range incrementalTables {
		// 保存当前表的查询 SQL 与绑定参数。
		var sqlText string
		var args []any
		// 存在有效基准时间时按表的时间字段过滤变更记录。
		if !sinceAt.IsZero() {
			// 默认使用 created_at 作为增量过滤列。
			tsCol := "created_at"
			// 支持更新语义的四张表改用 updated_at 以捕获修改记录。
			if tbl == "documents" || tbl == "roadmaps" || tbl == "code_snippets" || tbl == "doc_requests" {
				tsCol = "updated_at"
			}
			// 构造将每行转为 JSON 文本的增量筛选 SQL。
			sqlText = fmt.Sprintf(`SELECT row_to_json(t)::text FROM %s t WHERE %s >= $1`, tbl, tsCol)
			// 绑定增量起始时间参数。
			args = []any{sinceAt}
		} else {
			// 无基准备份时导出该表全部行作为 JSON 文本。
			sqlText = fmt.Sprintf(`SELECT row_to_json(t)::text FROM %s t`, tbl)
		}
		// 执行查询获取当前表待导出的行游标。
		rows, qErr := s.rt.Pool().Query(ctx, sqlText, args...)
		// 单表查询失败时跳过该表并继续处理其余表。
		if qErr != nil {
			continue
		}
		// 初始化当前表的 NDJSON 字节缓冲与行数计数器。
		var buf []byte
		var cnt int64
		// 逐行读取查询结果并拼接为换行分隔的 JSON。
		for rows.Next() {
			// 接收单行 JSON 文本。
			var line string
			// 仅在扫描成功时写入缓冲并递增导出计数。
			if rows.Scan(&line) == nil {
				buf = append(buf, line...)
				buf = append(buf, '\n')
				cnt++
			}
		}
		// 及时关闭行游标以释放数据库连接资源。
		rows.Close()
		// 无变更记录的表不生成空 NDJSON 文件。
		if cnt == 0 {
			continue
		}
		// 记录当前表成功导出的行数。
		rowCounts[tbl] = cnt
		// 构造归档包内的相对路径。
		rel := "data/" + tbl + ".ndjson"
		// 构造对应 NDJSON 文件的 tar 文件头。
		hdr := &tar.Header{Name: rel, Mode: 0o600, Size: int64(len(buf)), ModTime: time.Now().UTC()}
		// 写入 tar 文件头；失败时关闭所有写入器并清理半成品归档文件。
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			_ = f.Close()
			_ = os.Remove(destPath)
			return BackupRecord{}, err
		}
		// 写入 NDJSON 文件内容；失败时关闭所有写入器并清理半成品归档文件。
		if _, err := tw.Write(buf); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			_ = f.Close()
			_ = os.Remove(destPath)
			return BackupRecord{}, err
		}
		// 将该文件的路径、字节大小与 SHA-256 校验和记入清单元数据。
		filesMeta = append(filesMeta, FileEntry{Path: rel, Size: int64(len(buf)), SHA256: sha256BytesHex(buf)})
	}

	// 组装增量备份清单 manifest 对象。
	manifest := Manifest{
		Format:         ManifestFormat,
		FormatVersion:  ManifestVersion,
		BackupType:     "incremental",
		SchemaVersion:  ver,
		AppVersion:     version.Current,
		IncludeVectors: false,
		ReadableMD:     false,
		CreatedAt:      time.Now().UTC(),
		RowCounts:      rowCounts,
		Files:          filesMeta,
	}
	// 将清单序列化为带两空格缩进的 JSON 字节流。
	mRaw, _ := json.MarshalIndent(manifest, "", "  ")
	// 写入 manifest.json 的 tar 文件头并忽略返回值。
	_ = tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(mRaw)), ModTime: time.Now().UTC()})
	// 写入 manifest.json 内容并忽略返回值。
	_, _ = tw.Write(mRaw)
	// 按 tar -> gzip -> file 顺序刷新并关闭写入器。
	_ = tw.Close()
	_ = gzw.Close()
	_ = f.Close()

	// 计算最终归档文件的 SHA-256 摘要与字节大小。
	checksum, size, err := ComputeFileSHA256(destPath)
	// 计算校验和或读取文件大小失败时直接返回错误。
	if err != nil {
		return BackupRecord{}, err
	}
	// 序列化本次增量备份的行数统计、基准备份 ID 与起始时间作为 stats 字段。
	statsRaw, _ := json.Marshal(map[string]any{"row_counts": rowCounts, "base_backup_id": baseID, "since_at": sinceAt})

	// 接收插入后返回的完整备份记录。
	var rec BackupRecord
	// 将增量备份元数据写入 backup_records 表并返回完整记录。
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO backup_records (
			backup_type, trigger_mode, status, include_vectors, is_encrypted,
			schema_version, storage_target, storage_key, size_bytes, sha256_checksum,
			stats, created_by, completed_at
		)
		VALUES ('incremental', 'manual', 'ready', false, false, $1, 'local', $2, $3, $4, $5, $6, now())
		RETURNING id, backup_type, scope_space_id, trigger_mode, status, include_vectors, is_encrypted,
		          schema_version, storage_key, size_bytes, sha256_checksum, stats, error_message, created_at, completed_at
	`, ver, filename, size, checksum, statsRaw, createdBy).Scan(
		&rec.ID, &rec.BackupType, &rec.ScopeSpaceID, &rec.TriggerMode, &rec.Status, &rec.IncludeVectors, &rec.IsEncrypted,
		&rec.SchemaVersion, &rec.StorageKey, &rec.SizeBytes, &rec.SHA256Checksum, &rec.Stats, &rec.ErrorMessage, &rec.CreatedAt, &rec.CompletedAt,
	)
	// 返回新建的备份记录与可能的数据库错误。
	return rec, err
}

// VerifyRecordIntegrity 只读校验指定备份归档 manifest.json 与逐文件 SHA-256（不覆盖线上库），并将校验结果回写至 stats 字段。
func (s *Service) VerifyRecordIntegrity(ctx context.Context, backupID uuid.UUID) (ManifestPreview, error) {
	// 保存查询出的本地存储文件名。
	var storageKey *string
	// 查询指定备份记录的 storage_key；查无记录、键为空或查询出错时返回 ErrNotFound。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT storage_key FROM backup_records WHERE id = $1`, backupID).Scan(&storageKey); err != nil || storageKey == nil || *storageKey == "" {
		return ManifestPreview{}, ErrNotFound
	}
	// 校验本地备份文件名以防路径穿越。
	cleanName, err := ValidateLocalBackupName(*storageKey)
	// 文件名不合法时返回 ErrInvalidArchive。
	if err != nil {
		return ManifestPreview{}, ErrInvalidArchive
	}
	// 拼接归档文件在本地备份目录中的完整路径。
	archivePath := filepath.Join(s.backupDir, cleanName)
	// 读取当前备份策略以获取可能的解密口令。
	policy := s.LoadPolicy()
	// 调用只读预校验方法解密（如需）、解包并核对清单及逐文件 SHA-256。
	preview, err := s.PreviewArchiveWithPassphrase(ctx, archivePath, policy.EncryptPass)
	// 校验失败时将失败标记与时间戳合并写入 stats JSONB 后返回原错误。
	if err != nil {
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET stats = COALESCE(stats, '{}'::jsonb) || $2::jsonb WHERE id = $1`,
			backupID, fmt.Sprintf(`{"last_verify_ok":false,"last_verify_at":%q}`, time.Now().UTC().Format(time.RFC3339)))
		return ManifestPreview{}, err
	}
	// 校验通过时将成功标记与时间戳合并写入 stats JSONB。
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET stats = COALESCE(stats, '{}'::jsonb) || $2::jsonb WHERE id = $1`,
		backupID, fmt.Sprintf(`{"last_verify_ok":true,"last_verify_at":%q}`, time.Now().UTC().Format(time.RFC3339)))
	// 返回归档清单预校验结果。
	return preview, nil
}

// StartVerifyScheduler 启动后台定时协程，每日自动只读校验最近一份 ready 备份归档的完整性。
func (s *Service) StartVerifyScheduler(ctx context.Context) {
	// 启动独立后台 goroutine 执行校验调度循环。
	go func() {
		// 启动后延迟 10 分钟执行首次校验，避免拖慢服务启动阶段。
		select {
		case <-ctx.Done():
			// 上下文已取消时直接退出协程。
			return
		case <-time.After(10 * time.Minute):
			// 等待结束，进入首次校验。
		}
		// 执行首次最新备份完整性校验。
		s.verifyLatest(ctx)
		// 创建每 24 小时触发一次的定时器。
		ticker := time.NewTicker(24 * time.Hour)
		// 协程退出前停止定时器以防资源泄漏。
		defer ticker.Stop()
		// 持续监听取消信号与每日定时触发信号。
		for {
			select {
			case <-ctx.Done():
				// 收到上下文取消信号时结束调度循环。
				return
			case <-ticker.C:
				// 定时到达后校验最近一份就绪备份。
				s.verifyLatest(ctx)
			}
		}
	}()
}

// verifyLatest 查询最近一份就绪且存在存储键的备份记录并执行完整性校验。
func (s *Service) verifyLatest(ctx context.Context) {
	// 运行时未初始化、未就绪或连接池为空时直接跳过本轮校验。
	if s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	// 接收待校验的最新备份记录 ID。
	var id uuid.UUID
	// 查询最新一条 ready 且 storage_key 非空的备份记录；无可用记录或查询失败时静默返回。
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT id FROM backup_records WHERE status = 'ready' AND storage_key IS NOT NULL ORDER BY created_at DESC LIMIT 1
	`).Scan(&id); err != nil {
		return
	}
	// 执行只读完整性校验并根据结果输出告警或信息日志。
	if _, err := s.VerifyRecordIntegrity(ctx, id); err != nil {
		// 失败日志对错误做脱敏处理。
		slog.Warn("scheduled backup integrity verify failed", "backup_id", id, "err", sanitizeBackupErr(err))
	} else {
		// 校验通过时记录信息日志。
		slog.Info("scheduled backup integrity verify ok", "backup_id", id)
	}
}

// CreateIncrementalHandler 处理 HTTP 请求并触发一次手动增量备份。
func (h *Handler) CreateIncrementalHandler(w http.ResponseWriter, r *http.Request) {
	// 从请求上下文中获取当前登录用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 准备可选的创建者用户 ID 指针。
	var uid *uuid.UUID
	// 存在有效用户 ID 时拷贝值并取地址传给服务层。
	if user.ID != uuid.Nil {
		idCopy := user.ID
		uid = &idCopy
	}
	// 调用服务层创建增量备份归档与记录。
	rec, err := h.svc.CreateIncremental(r.Context(), uid)
	// 创建失败时记录错误日志并返回 500 响应。
	if err != nil {
		slog.Error("incremental backup failed", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "增量备份失败")
		return
	}
	// 写入增量备份成功的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.incremental",
		ResourceType: "backup",
		ResourceID:   rec.ID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "创建增量备份",
	})
	// 返回 201 Created 及新建的备份记录。
	httpx.Data(w, http.StatusCreated, rec)
}

// VerifyHandler 处理 HTTP 请求并手动校验指定备份归档的 SHA-256 完整性。
func (h *Handler) VerifyHandler(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的备份记录 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "备份标识无效")
		return
	}
	// 调用服务层只读校验指定归档完整性。
	preview, err := h.svc.VerifyRecordIntegrity(r.Context(), id)
	// 校验失败时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "VERIFY_FAILED", "备份完整性校验失败")
		return
	}
	// 写入校验通过的审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.verify",
		ResourceType: "backup",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "校验备份归档完整性通过",
	})
	// 返回 200 OK 及清单预校验结果。
	httpx.Data(w, http.StatusOK, preview)
}
