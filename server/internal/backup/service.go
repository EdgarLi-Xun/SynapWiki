// Package backup 提供系统流式备份归档、异步备份任务、加密上传与未初始化实例一键恢复能力。
package backup

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	ragworker "github.com/synapwiki/synapwiki/server/internal/rag/worker"
	"github.com/synapwiki/synapwiki/server/internal/version"
)

// AppVersion 保留包级导出变量，默认跟随 version.Current。
var AppVersion = version.Current

// 归档恢复与行扫描的安全上限常量，用于防止超大解压或单行内存溢出。
const (
	// maxRestoreFiles 限制单个备份归档允许解压的最大文件条目数。
	maxRestoreFiles     = 20000
	// maxRestoreTotalSize 限制单个备份归档允许解压的最大总字节数（2 GiB）。
	maxRestoreTotalSize = int64(2) << 30 // 2 GiB
	// maxNDJSONLineBytes 限制恢复 NDJSON 数据表时单行允许的最大字节数（32 MiB）。
	maxNDJSONLineBytes  = 32 << 20       // 32 MiB
)

// 备份服务返回的哨兵错误。
var (
	// ErrNotFound 表示备份记录不存在、尚未就绪或本地备份文件缺失。
	ErrNotFound           = errors.New("backup not found")
	// ErrAlreadyInitialized 表示实例中已存在用户，拒绝执行覆盖恢复。
	ErrAlreadyInitialized = errors.New("instance already initialized")
	// ErrInvalidArchive 表示备份归档结构、格式、版本或校验和非法。
	ErrInvalidArchive     = errors.New("invalid backup archive")
)

// BackupRecord 对外返回备份任务与文件元数据。
type BackupRecord struct {
	// ID 备份记录主键 UUID。
	ID             uuid.UUID       `json:"id"`
	// BackupType 备份范围类型：full（全量）、space（单空间）或 pre_restore_snapshot（恢复前快照）。
	BackupType     string          `json:"backup_type"`
	// ScopeSpaceID 单空间备份对应的空间 ID；全量或快照备份时为 nil。
	ScopeSpaceID   *uuid.UUID      `json:"scope_space_id,omitempty"`
	// TriggerMode 触发方式：manual（手动）或 scheduled（定时）。
	TriggerMode    string          `json:"trigger_mode"`
	// Status 任务状态：pending（等待）、running（执行中）、ready（已就绪）或 failed（失败）。
	Status         string          `json:"status"`
	// IncludeVectors 是否包含 document_chunks 向量分块数据。
	IncludeVectors bool            `json:"include_vectors"`
	// IsEncrypted 备份文件是否采用 SWENC1 口令加密。
	IsEncrypted    bool            `json:"is_encrypted"`
	// SchemaVersion 创建备份时的 goose 数据库迁移版本号。
	SchemaVersion  int64           `json:"schema_version"`
	// StorageKey 本地备份文件名；任务未完成或失败时为 nil。
	StorageKey     *string         `json:"storage_key"`
	// SizeBytes 最终备份文件字节大小。
	SizeBytes      int64           `json:"size_bytes"`
	// SHA256Checksum 最终备份文件的十六进制 SHA-256 校验和；未完成时为 nil。
	SHA256Checksum *string         `json:"sha256_checksum"`
	// Stats 各导出数据表的行数统计 JSON 对象。
	Stats          json.RawMessage `json:"stats"`
	// ErrorMessage 失败原因或远端推送告警信息；无错误/告警时为 nil。
	ErrorMessage   *string         `json:"error_message"`
	// CreatedAt 备份记录创建时间。
	CreatedAt      time.Time       `json:"created_at"`
	// CompletedAt 备份完成时间；未完成或失败时为 nil。
	CompletedAt    *time.Time      `json:"completed_at"`
}

// CreateOptions 控制单次全量、单空间或恢复前快照备份选项。
type CreateOptions struct {
	// BackupType 备份范围类型，可选 full | space | pre_restore_snapshot；为空时按 ScopeSpaceID 自动推断。
	BackupType        string     `json:"backup_type,omitempty"` // full | space | pre_restore_snapshot
	// ScopeSpaceID 指定要备份的空间 ID；仅在 BackupType 为 space 或需自动推断为 space 时使用。
	ScopeSpaceID      *uuid.UUID `json:"scope_space_id,omitempty"`
	// IncludeVectors 是否一并导出向量分块表 document_chunks。
	IncludeVectors    bool       `json:"include_vectors"`
	// IncludeReadableMD 是否在归档中额外生成可读的 Markdown 文档副本。
	IncludeReadableMD bool       `json:"include_readable_md"`
}

// RestoreSummary 返回恢复后的校验与导入统计。
type RestoreSummary struct {
	// SchemaVersion 备份归档记录的数据库迁移版本号。
	SchemaVersion  int64            `json:"schema_version"`
	// AppVersion 创建该备份归档的应用版本号。
	AppVersion     string           `json:"app_version"`
	// RowCounts 各数据表实际导入的记录行数映射。
	RowCounts      map[string]int64 `json:"row_counts"`
	// AssetsRestored 还原到附件目录的文件数量。
	AssetsRestored int              `json:"assets_restored"`
	// ReindexQueued 恢复后因未含向量而入队重建索引的文档数量。
	ReindexQueued  int              `json:"reindex_queued"`
}

// BackupArgs 是 River 异步备份任务参数。
type BackupArgs struct {
	// BackupID 对应 backup_records 表中的备份记录 ID。
	BackupID          uuid.UUID  `json:"backup_id"`
	// BackupType 归一化后的备份范围类型：full | space | pre_restore_snapshot。
	BackupType        string     `json:"backup_type,omitempty"`
	// ScopeSpaceID 单空间备份目标空间 ID；非单空间备份时为 nil。
	ScopeSpaceID      *uuid.UUID `json:"scope_space_id,omitempty"`
	// IncludeVectors 是否在归档中包含 document_chunks 向量表。
	IncludeVectors    bool       `json:"include_vectors"`
	// IncludeReadableMD 是否额外导出 readable_md/ 可读文档目录。
	IncludeReadableMD bool       `json:"include_readable_md"`
}

// Kind 返回 River 任务类型名称。
func (BackupArgs) Kind() string { return "system_backup" }

// InsertOpts 返回异步备份任务的默认入队选项。
func (BackupArgs) InsertOpts() river.InsertOpts {
	// 最多尝试执行 2 次，允许瞬时故障自动重试一次。
	return river.InsertOpts{MaxAttempts: 2}
}

// Service 提供流式全量备份与未初始化一键恢复。
type Service struct {
	// rt 应用运行时依赖，提供数据库连接池与 River 客户端。
	rt         *runtime.Runtime
	// cfg 系统配置，提供数据目录等基础参数。
	cfg        config.Config
	// backupDir 本地备份归档存储目录绝对路径（DataDir/backups）。
	backupDir  string
	// assetsDir 本地附件存储目录绝对路径（DataDir/assets）。
	assetsDir  string
}

// NewService 创建备份服务并确保本地目录存在。
func NewService(rt *runtime.Runtime, cfg config.Config) (*Service, error) {
	// 拼接本地备份与附件子目录路径。
	backupDir := filepath.Join(cfg.DataDir, "backups")
	assetsDir := filepath.Join(cfg.DataDir, "assets")
	// 确保备份目录存在并仅对当前进程属主开放权限（0700）。
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return nil, err
	}
	// 确保附件目录存在并仅对当前进程属主开放权限（0700）。
	if err := os.MkdirAll(assetsDir, 0o700); err != nil {
		return nil, err
	}
	// 组装并返回备份服务实例。
	return &Service{rt: rt, cfg: cfg, backupDir: backupDir, assetsDir: assetsDir}, nil
}

// BackupDir 返回备份目录路径。
func (s *Service) BackupDir() string { return s.backupDir }

// RegisterWorker 向 River 注册异步备份 Worker。
func (s *Service) RegisterWorker(workers *river.Workers) error {
	// 安全注册绑定当前 Service 实例的 backupWorker。
	return river.AddWorkerSafely(workers, &backupWorker{svc: s})
}

// backupWorker 实现 River 异步备份任务消费者。
type backupWorker struct {
	// WorkerDefaults 提供 River Worker 的默认方法实现。
	river.WorkerDefaults[BackupArgs]
	// svc 实际执行备份归档流程的业务服务。
	svc *Service
}

// Work 执行单次 River 异步备份任务。
func (w *backupWorker) Work(ctx context.Context, job *river.Job[BackupArgs]) error {
	// 委派给 Service.runBackupJob 执行完整备份流水线。
	return w.svc.runBackupJob(ctx, job.Args)
}

// List 返回最近 50 条备份记录。
func (s *Service) List(ctx context.Context) ([]BackupRecord, error) {
	// 按创建时间倒序查询最近 50 条备份任务元数据。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, backup_type, scope_space_id, trigger_mode, status, include_vectors, is_encrypted,
		       schema_version, storage_key, size_bytes, sha256_checksum, stats,
		       error_message, created_at, completed_at
		FROM backup_records
		ORDER BY created_at DESC
		LIMIT 50
	`)
	// 查询失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 确保返回前关闭结果集释放连接。
	defer rows.Close()

	// 初始化非 nil 空切片，保证 JSON 序列化输出为 [] 而非 null。
	out := []BackupRecord{}
	// 逐行扫描并收集备份记录。
	for rows.Next() {
		// 声明当前行对应的记录结构体。
		var r BackupRecord
		// 将查询列按 SELECT 顺序扫描到结构体字段。
		if err := rows.Scan(
			&r.ID, &r.BackupType, &r.ScopeSpaceID, &r.TriggerMode, &r.Status, &r.IncludeVectors, &r.IsEncrypted,
			&r.SchemaVersion, &r.StorageKey, &r.SizeBytes, &r.SHA256Checksum, &r.Stats,
			&r.ErrorMessage, &r.CreatedAt, &r.CompletedAt,
		); err != nil {
			// 单行扫描失败立即中断并返回错误。
			return nil, err
		}
		// 追加到输出列表。
		out = append(out, r)
	}
	// 返回结果集及迭代期间可能出现的错误。
	return out, rows.Err()
}

// Enqueue 创建手动 backup_records 记录并在同一事务入队 River 异步打包任务。
func (s *Service) Enqueue(ctx context.Context, createdBy uuid.UUID, opts CreateOptions) (BackupRecord, error) {
	// 以 manual 触发模式记录创建人并入队。
	return s.enqueue(ctx, &createdBy, "manual", opts)
}

// EnqueueScheduled 创建定时 backup_records 记录并在同一事务入队 River 异步打包任务。
func (s *Service) EnqueueScheduled(ctx context.Context, opts CreateOptions) (BackupRecord, error) {
	// 定时任务无操作用户，以 scheduled 触发模式入队。
	return s.enqueue(ctx, nil, "scheduled", opts)
}

// normalizeBackupType 校验并归一化备份类型及关联的空间范围 ID。
func normalizeBackupType(opts CreateOptions) (string, *uuid.UUID, error) {
	// 去除备份类型字符串首尾空白。
	bt := strings.TrimSpace(opts.BackupType)
	// 未显式指定类型时，根据是否传入 ScopeSpaceID 自动推断。
	if bt == "" {
		// 指定了空间 ID 时推断为单空间备份。
		if opts.ScopeSpaceID != nil {
			bt = "space"
		} else {
			// 否则默认执行全量备份。
			bt = "full"
		}
	}
	// 按允许的备份类型枚举做合法性校验。
	switch bt {
	case "full", "pre_restore_snapshot":
		// 全量备份与恢复前快照不绑定单一空间，返回 nil 空间 ID。
		return bt, nil, nil
	case "space":
		// 单空间备份必须提供有效的非零空间 UUID。
		if opts.ScopeSpaceID == nil || *opts.ScopeSpaceID == uuid.Nil {
			return "", nil, fmt.Errorf("scope_space_id required for space backup")
		}
		// 返回单空间类型及目标空间 ID。
		return bt, opts.ScopeSpaceID, nil
	default:
		// 其他未知类型一律拒绝。
		return "", nil, fmt.Errorf("invalid backup_type %q", bt)
	}
}

// enqueue 在单个数据库事务内写入 pending 状态备份记录并入队对应的 River 异步任务。
func (s *Service) enqueue(ctx context.Context, createdBy *uuid.UUID, triggerMode string, opts CreateOptions) (BackupRecord, error) {
	// 先校验并归一化备份范围参数。
	backupType, scopeSpaceID, err := normalizeBackupType(opts)
	if err != nil {
		return BackupRecord{}, err
	}
	// 读取当前数据库迁移版本写入记录元数据；查询失败时保持零值降级。
	schemaVer, _ := s.currentSchemaVersion(ctx)
	// 开启事务以保证备份记录创建与 River 任务入队的原子性。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return BackupRecord{}, err
	}
	// 事务未显式提交时自动回滚释放资源。
	defer tx.Rollback(ctx)

	// 插入初始状态为 pending 的备份记录并返回完整行。
	var r BackupRecord
	err = tx.QueryRow(ctx, `
		INSERT INTO backup_records (
			backup_type, scope_space_id, trigger_mode, status, include_vectors, is_encrypted,
			schema_version, storage_target, created_by
		)
		VALUES ($1, $2, $3, 'pending', $4, false, $5, 'local', $6)
		RETURNING id, backup_type, scope_space_id, trigger_mode, status, include_vectors, is_encrypted,
		          schema_version, storage_key, size_bytes, sha256_checksum, stats,
		          error_message, created_at, completed_at
	`, backupType, scopeSpaceID, triggerMode, opts.IncludeVectors, schemaVer, createdBy).Scan(
		&r.ID, &r.BackupType, &r.ScopeSpaceID, &r.TriggerMode, &r.Status, &r.IncludeVectors, &r.IsEncrypted,
		&r.SchemaVersion, &r.StorageKey, &r.SizeBytes, &r.SHA256Checksum, &r.Stats,
		&r.ErrorMessage, &r.CreatedAt, &r.CompletedAt,
	)
	// 插入或扫描失败时返回空记录及错误。
	if err != nil {
		return BackupRecord{}, err
	}
	// 当 River 客户端已初始化时，在同一事务中插入异步备份任务。
	if riverCli := s.rt.River(); riverCli != nil {
		// 将备份 ID 与选项写入 River 任务队列。
		if _, err := riverCli.InsertTx(ctx, tx, BackupArgs{
			BackupID:          r.ID,
			BackupType:        backupType,
			ScopeSpaceID:      scopeSpaceID,
			IncludeVectors:    opts.IncludeVectors,
			IncludeReadableMD: opts.IncludeReadableMD,
		}, nil); err != nil {
			// 入队失败返回错误，由 defer 触发事务回滚。
			return BackupRecord{}, err
		}
	}
	// 提交事务，使记录与异步任务同时生效。
	if err := tx.Commit(ctx); err != nil {
		return BackupRecord{}, err
	}
	// 返回新建的 pending 备份记录。
	return r, nil
}

// ResolveDownload 返回可下载的备份文件绝对路径与文件名。
func (s *Service) ResolveDownload(ctx context.Context, id uuid.UUID) (fullPath, downloadName string, err error) {
	// 查询备份记录的当前状态与存储文件名。
	var status string
	var key *string
	err = s.rt.Pool().QueryRow(ctx, `
		SELECT status, storage_key FROM backup_records WHERE id = $1
	`, id).Scan(&status, &key)
	// 记录不存在时映射为哨兵错误 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	// 其他数据库错误原样上抛。
	if err != nil {
		return "", "", err
	}
	// 仅允许下载状态为 ready 且存储键非空的备份记录。
	if status != "ready" || key == nil || *key == "" {
		return "", "", ErrNotFound
	}
	// 校验文件名合法性，防止路径穿越攻击。
	name, err := ValidateLocalBackupName(*key)
	if err != nil {
		return "", "", ErrNotFound
	}
	// 拼接本地备份目录下的绝对路径并检查文件是否存在。
	full := filepath.Join(s.backupDir, name)
	if _, err := os.Stat(full); err != nil {
		return "", "", ErrNotFound
	}
	// 返回可安全下载的文件绝对路径与规范文件名。
	return full, name, nil
}

// runBackupJob 执行完整备份流水线：打包归档、原子落盘、可选加密、远端推送、本地轮转与回写记录状态。
func (s *Service) runBackupJob(ctx context.Context, args BackupArgs) error {
	// 记录任务开始时间用于统计耗时。
	start := time.Now()
	// 输出任务启动结构化日志。
	slog.Info("backup job started", "backup_id", args.BackupID, "backup_type", args.BackupType, "include_vectors", args.IncludeVectors)
	// 将记录状态置为 running 并清空上次可能残留的错误信息。
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET status = 'running', error_message = NULL WHERE id = $1`, args.BackupID)
	// 生成包含 UTC 时间戳与记录 ID 前 8 位的规范备份文件名。
	filename := fmt.Sprintf("synapwiki-%s-%s%s", time.Now().UTC().Format("20060102-150405"), args.BackupID.String()[:8], BackupFileSuffix)
	// 构造目标文件绝对路径。
	destPath := filepath.Join(s.backupDir, filename)
	// 先写入临时文件，完成后再原子重命名以避免产生半成品归档。
	tmpPath := destPath + ".tmp"

	// 流式导出数据表、可选 Markdown 与附件到临时 tar.gz 归档文件。
	manifest, err := s.writeArchive(ctx, tmpPath, args)
	if err != nil {
		// 写入失败时尽力清理临时文件。
		_ = os.Remove(tmpPath)
		// 截取最多 300 字节的错误描述以免字段过长。
		msg := err.Error()
		if len(msg) > 300 {
			msg = msg[:300]
		}
		// 对错误信息脱敏后记录错误日志。
		slog.Error("backup archive write failed", "backup_id", args.BackupID, "err", sanitizeBackupErr(err))
		// 将任务状态更新为 failed 并保存错误信息。
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET status = 'failed', error_message = $2 WHERE id = $1`, args.BackupID, msg)
		return err
	}
	// 将临时归档原子重命名为正式目标文件。
	if err := os.Rename(tmpPath, destPath); err != nil {
		// 重命名失败时清理临时文件并回写失败状态。
		_ = os.Remove(tmpPath)
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET status = 'failed', error_message = '保存备份文件失败' WHERE id = $1`, args.BackupID)
		return err
	}
	// 读取当前生效的备份策略（加密口令、远端存储与本地保留份数）。
	policy := s.LoadPolicy()
	// 初始化最终输出文件元信息（默认未加密、指向明文归档）。
	isEncrypted := false
	finalName := filename
	finalPath := destPath
	// 若策略配置了加密口令，则流式加密归档文件并删除明文副本。
	if policy.EncryptPass != "" {
		// 加密文件在原归档名后追加 encSuffix 后缀。
		encPath := destPath + encSuffix
		// 使用口令流式加密备份文件。
		if eErr := EncryptBackupFileStream(destPath, encPath, policy.EncryptPass); eErr != nil {
			// 加密失败时移除未加密文件并脱敏记录失败原因。
			_ = os.Remove(destPath)
			msg := "加密备份失败: " + sanitizeBackupErr(eErr, policy.EncryptPass)
			_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET status = 'failed', error_message = $2 WHERE id = $1`, args.BackupID, msg)
			return eErr
		}
		// 加密成功后删除明文归档。
		_ = os.Remove(destPath)
		// 将最终产物路径与名称切换为加密文件并标记已加密。
		finalPath = encPath
		finalName = filename + encSuffix
		isEncrypted = true
	}

	// 若配置了远端存储，尝试推送；远端失败仅记录告警不使本地备份失败。
	var warnMsg *string
	if policy.RemoteType == "webdav" && policy.RemoteEndpoint != "" {
		// 读取最终归档文件内容用于 WebDAV 上传。
		data, rErr := os.ReadFile(finalPath)
		if rErr != nil {
			// 读取失败时对敏感密钥脱敏并记录告警消息与日志。
			w := "本地备份已完成，但读取文件推送 WebDAV 失败: " + sanitizeBackupErr(rErr, policy.RemoteSecretKey, policy.EncryptPass)
			warnMsg = &w
			slog.Warn("backup webdav read failed", "backup_id", args.BackupID, "err", sanitizeBackupErr(rErr, policy.RemoteSecretKey, policy.EncryptPass))
		} else if uErr := UploadWebDAV(ctx, policy.RemoteEndpoint, policy.RemoteAccessKey, policy.RemoteSecretKey, finalName, data); uErr != nil {
			// WebDAV 上传失败时对敏感密钥脱敏并记录告警。
			w := "本地备份已完成，但 WebDAV 推送失败: " + sanitizeBackupErr(uErr, policy.RemoteSecretKey, policy.EncryptPass)
			warnMsg = &w
			slog.Warn("backup webdav upload failed", "backup_id", args.BackupID, "err", sanitizeBackupErr(uErr, policy.RemoteSecretKey, policy.EncryptPass))
		}
	} else if policy.RemoteType == "s3" && policy.RemoteEndpoint != "" && policy.RemoteBucket != "" {
		// 读取最终归档文件内容用于 S3 SigV4 上传。
		data, rErr := os.ReadFile(finalPath)
		if rErr != nil {
			// 读取失败时对敏感密钥脱敏并记录告警消息与日志。
			w := "本地备份已完成，但读取文件推送 S3 失败: " + sanitizeBackupErr(rErr, policy.RemoteSecretKey, policy.EncryptPass)
			warnMsg = &w
			slog.Warn("backup s3 read failed", "backup_id", args.BackupID, "err", sanitizeBackupErr(rErr, policy.RemoteSecretKey, policy.EncryptPass))
		} else if uErr := UploadS3SigV4(ctx, policy.RemoteEndpoint, policy.RemoteBucket, policy.RemoteRegion, policy.RemoteAccessKey, policy.RemoteSecretKey, finalName, data); uErr != nil {
			// S3 上传失败时对敏感密钥脱敏并记录告警。
			w := "本地备份已完成，但 S3 推送失败: " + sanitizeBackupErr(uErr, policy.RemoteSecretKey, policy.EncryptPass)
			warnMsg = &w
			slog.Warn("backup s3 upload failed", "backup_id", args.BackupID, "err", sanitizeBackupErr(uErr, policy.RemoteSecretKey, policy.EncryptPass))
		}
	}
	// 按策略配置的保留份数清理过期的本地备份文件。
	s.RotateLocalBackups(policy.RetentionCount)

	// 计算最终落盘文件的 SHA-256 校验和与字节大小。
	checksum, size, err := ComputeFileSHA256(finalPath)
	if err != nil {
		return err
	}
	// 将各表行数统计序列化为 JSON。
	statsJSON, _ := json.Marshal(manifest.RowCounts)
	// 将备份记录更新为 ready 状态并写入校验和、大小、统计与可选告警信息。
	_, err = s.rt.Pool().Exec(ctx, `
		UPDATE backup_records
		SET status = 'ready', storage_key = $2, size_bytes = $3, sha256_checksum = $4,
		    stats = $5, is_encrypted = $6, completed_at = now(), error_message = $7
		WHERE id = $1
	`, args.BackupID, finalName, size, checksum, statsJSON, isEncrypted, warnMsg)
	if err != nil {
		// 元数据落库失败时记录错误日志并返回。
		slog.Error("backup record finalize failed", "backup_id", args.BackupID, "err", err)
		return err
	}
	// 输出任务完成日志，包含文件信息、加密标志、告警标记及总耗时。
	slog.Info("backup job completed",
		"backup_id", args.BackupID,
		"backup_type", args.BackupType,
		"filename", finalName,
		"size_bytes", size,
		"encrypted", isEncrypted,
		"remote_warning", warnMsg != nil,
		"duration_ms", time.Since(start).Milliseconds(),
	)
	return nil
}

// writeArchive 创建 tar.gz 备份归档，依次写入各数据表 NDJSON、可选可读 Markdown、附件及 manifest.json。
func (s *Service) writeArchive(ctx context.Context, tmpPath string, args BackupArgs) (Manifest, error) {
	// 以创建/只写/截断模式及 0600 权限打开临时输出文件。
	outFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return Manifest{}, err
	}
	// 确保函数退出时关闭底层文件句柄。
	defer outFile.Close()

	// 在输出文件上套叠 gzip 压缩流与 tar 归档写入器。
	gz := gzip.NewWriter(outFile)
	tw := tar.NewWriter(gz)

	// 读取当前数据库迁移版本；读取失败时使用零值。
	schemaVer, _ := s.currentSchemaVersion(ctx)
	// 若未指定备份类型则默认视为 full。
	bt := args.BackupType
	if bt == "" {
		bt = "full"
	}
	// 将单空间备份范围 UUID 转为字符串写入清单。
	scopeStr := ""
	if args.ScopeSpaceID != nil {
		scopeStr = args.ScopeSpaceID.String()
	}
	// 初始化备份清单结构，后续逐步追加行数统计与文件条目。
	manifest := Manifest{
		Format:         ManifestFormat,
		FormatVersion:  ManifestVersion,
		AppVersion:     version.Current,
		BackupType:     bt,
		ScopeSpaceID:   scopeStr,
		SchemaVersion:  schemaVer,
		IncludeVectors: args.IncludeVectors,
		ReadableMD:     args.IncludeReadableMD,
		CreatedAt:      time.Now().UTC(),
		RowCounts:      map[string]int64{},
		Files:          []FileEntry{},
	}

	// 复制导出表列表避免修改包级切片 ExportTables。
	tables := append([]string(nil), ExportTables...)
	// 若启用向量备份则追加 document_chunks 表。
	if args.IncludeVectors {
		tables = append(tables, "document_chunks")
	}

	// 遍历导出表并按全量或单空间过滤条件流式写入 NDJSON 文件。
	for _, tbl := range tables {
		// 获取单空间模式下的 WHERE 子句或判断是否跳过该全局表。
		whereClause, skip := spaceTableQuery(tbl, args.ScopeSpaceID)
		if skip {
			continue
		}
		// 构造表数据在归档包内的相对路径。
		arcPath := "data/" + tbl + ".ndjson"
		var (
			// entry 保存归档文件元信息（路径、大小与 SHA-256）。
			entry FileEntry
			// count 记录该表实际导出的行数。
			count int64
		)
		// 按是否存在单空间过滤条件决定是否携带空间 ID 参数。
		if whereClause != "" && args.ScopeSpaceID != nil {
			entry, count, err = s.writeTableNDJSON(ctx, tw, tbl, arcPath, whereClause, *args.ScopeSpaceID)
		} else {
			entry, count, err = s.writeTableNDJSON(ctx, tw, tbl, arcPath, "")
		}
		// 导出单表失败时关闭 tar 与 gzip 写入器并返回带表名上下文的错误。
		if err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return Manifest{}, fmt.Errorf("export table %s: %w", tbl, err)
		}
		// 记录表导出行数及清单文件条目。
		manifest.RowCounts[tbl] = count
		manifest.Files = append(manifest.Files, entry)
	}

	// 若选项开启，则额外导出一份人类可读的 Markdown 文件树。
	if args.IncludeReadableMD {
		mdEntries, err := s.writeReadableMD(ctx, tw, args.ScopeSpaceID)
		if err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return Manifest{}, err
		}
		manifest.Files = append(manifest.Files, mdEntries...)
	}

	// 导出本地附件文件并追加到清单。
	assetEntries, err := s.writeAssets(ctx, tw, args.ScopeSpaceID)
	if err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return Manifest{}, err
	}
	manifest.Files = append(manifest.Files, assetEntries...)

	// 将清单序列化为带缩进 JSON。
	mBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return Manifest{}, err
	}
	// 将 manifest.json 写入归档根目录。
	if err := writeTarBytes(tw, "manifest.json", mBytes); err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return Manifest{}, err
	}
	// 先关闭 tar 写入器刷出归档尾块，再关闭 gzip。
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return Manifest{}, err
	}
	// 关闭 gzip 写入器以完成压缩流尾部校验与刷盘。
	if err := gz.Close(); err != nil {
		return Manifest{}, err
	}
	// 返回已完整写入归档的清单对象。
	return manifest, nil
}

// spaceTableQuery 返回单空间备份模式下指定数据表的过滤 SQL 片段，以及是否应跳过该表。
func spaceTableQuery(table string, scopeSpaceID *uuid.UUID) (whereClause string, skip bool) {
	// 全量或快照备份不过滤任何表。
	if scopeSpaceID == nil {
		return "", false
	}
	// 根据表与空间之间的关联关系返回对应 WHERE 条件。
	switch table {
	case "spaces":
		// 空间表按主键 ID 精确筛选。
		return " WHERE t.id = $1", false
	case "space_members", "documents", "attachments", "roadmaps", "document_chunks":
		// 直接包含 space_id 列的表按 space_id 过滤。
		return " WHERE t.space_id = $1", false
	case "roadmap_stages", "roadmap_nodes", "roadmap_node_quizzes", "roadmap_notes":
		// 路线图子表通过 roadmap_id 归属筛选。
		return " WHERE t.roadmap_id IN (SELECT id FROM roadmaps WHERE space_id = $1)", false
	case "roadmap_note_syncs":
		// 笔记同步表限定文档目标空间及所属笔记均在目标空间内。
		return " WHERE t.target_kind = 'document' AND t.target_space_id = $1 AND t.note_id IN (SELECT rn.id FROM roadmap_notes rn JOIN roadmaps r ON r.id = rn.roadmap_id WHERE r.space_id = $1)", false
	case "team_sync_links":
		// 团队同步链接按目标空间过滤。
		return " WHERE t.target_space_id = $1", false
	case "team_sync_assets":
		// 团队同步附件限定目标空间及源附件均属于目标空间。
		return " WHERE t.target_space_id = $1 AND t.source_asset_id IN (SELECT id FROM attachments WHERE space_id = $1)", false
	case "user_node_progress":
		// 节点学习进度通过 node_id 关联路线图节点所属空间筛选。
		return " WHERE t.node_id IN (SELECT rn.id FROM roadmap_nodes rn JOIN roadmaps r ON r.id = rn.roadmap_id WHERE r.space_id = $1)", false
	case "learning_checkins":
		// 学习打卡表通过 roadmap_id 所属空间筛选。
		return " WHERE t.roadmap_id IN (SELECT id FROM roadmaps WHERE space_id = $1)", false
	case "users":
		// 用户表仅导出该空间的所有者与成员。
		return " WHERE t.id IN (SELECT owner_id FROM spaces WHERE id = $1 UNION SELECT user_id FROM space_members WHERE space_id = $1)", false
	default:
		// 跳过全局级表（api_tokens/user_invites/ai_models/qa_*/share_links）
		return "", true
	}
}

// writeTableNDJSON 将指定数据表的非生成列按行序列化为 NDJSON，经临时文件计算大小与 SHA-256 后写入 tar 归档。
func (s *Service) writeTableNDJSON(ctx context.Context, tw *tar.Writer, table, arcPath, whereClause string, queryArgs ...any) (FileEntry, int64, error) {
	// 查询目标表的所有非生成列，避免导入时与 GENERATED 列冲突。
	cols, err := s.nonGeneratedColumns(ctx, table)
	if err != nil {
		return FileEntry{}, 0, err
	}
	// 无可导出列时直接报错。
	if len(cols) == 0 {
		return FileEntry{}, 0, fmt.Errorf("no columns found")
	}

	// 流式游标写入临时文件以计算精确 Size 与 SHA-256，避免将大表全部加载进内存（适配 256MB 容器）。
	tmp, err := os.CreateTemp("", "sw-tbl-*.ndjson")
	if err != nil {
		return FileEntry{}, 0, err
	}
	// 保存临时文件路径并在退出时清理。
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	// 构造 jsonb_build_object(key, t.col, ...) 的键值对参数列表。
	exprParts := make([]string, 0, len(cols)*2)
	for _, c := range cols {
		// 对列名执行 PostgreSQL 标识符安全转义。
		q := pgx.Identifier{c}.Sanitize()
		// 对 JSON 键名中的单引号做 SQL 字面量转义，并与表别名 t 拼接。
		exprParts = append(exprParts, fmt.Sprintf("'%s'", strings.ReplaceAll(c, "'", "''")), "t."+q)
	}
	// 为有外键/层级依赖的表指定稳定导出顺序，保证恢复时父记录先于子记录插入。
	orderClause := ""
	switch table {
	case "documents":
		// 文档按 tree_path 层级由浅到深、创建时间与主键排序，满足父子引用顺序。
		orderClause = " ORDER BY nlevel(t.tree_path), t.created_at, t.id"
	case "roadmaps":
		// 路线图按创建时间与主键稳定排序。
		orderClause = " ORDER BY t.created_at, t.id"
	}
	// 拼装单表全量或带条件 JSONB 导出查询 SQL。
	sql := fmt.Sprintf("SELECT jsonb_build_object(%s)::text FROM %s t%s%s", strings.Join(exprParts, ", "), pgx.Identifier{table}.Sanitize(), whereClause, orderClause)
	// 执行流式查询游标。
	rows, err := s.rt.Pool().Query(ctx, sql, queryArgs...)
	if err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	// 同步向临时文件与 SHA-256 哈希器写入缓冲输出（64 KiB 缓冲）。
	h := sha256.New()
	bw := bufio.NewWriterSize(io.MultiWriter(tmp, h), 64*1024)
	// count 统计实际导出行数。
	var count int64
	// 逐行读取 JSON 文本并追加换行符写入 NDJSON 流。
	for rows.Next() {
		var line string
		// 扫描当前行的 JSONB 文本表示。
		if err := rows.Scan(&line); err != nil {
			rows.Close()
			_ = tmp.Close()
			return FileEntry{}, 0, err
		}
		// 写入单行 JSON 内容与 NDJSON 行分隔符。
		_, _ = bw.WriteString(line)
		_ = bw.WriteByte('\n')
		// 递增导出行数计数。
		count++
	}
	// 显式关闭结果集并检查游标迭代错误。
	rows.Close()
	if err := rows.Err(); err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	// 刷新缓冲区，确保所有数据均已落入临时文件并参与哈希计算。
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	// 读取临时文件统计信息以获取精确字节大小供 tar 头使用。
	stat, err := tmp.Stat()
	if err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	// 将临时文件游标重置到开头准备拷入 tar 归档。
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	// 写入 tar 文件头（0600 权限与精确 Size）。
	hdr := &tar.Header{
		Name:    arcPath,
		Mode:    0o600,
		Size:    stat.Size(),
		ModTime: time.Now().UTC(),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	// 将临时 NDJSON 文件内容流式拷贝到 tar 归档中。
	if _, err := io.Copy(tw, tmp); err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	// 关闭临时文件（随后由 defer 删除）。
	_ = tmp.Close()
	// 返回归档文件清单条目（路径、字节数、十六进制 SHA-256）及行数。
	return FileEntry{Path: arcPath, Size: stat.Size(), SHA256: hex.EncodeToString(h.Sum(nil))}, count, nil
}

// writeReadableMD 将未删除的非目录文档导出为 readable_md/<space>/<doc>.md 可读副本。
func (s *Service) writeReadableMD(ctx context.Context, tw *tar.Writer, scopeSpaceID *uuid.UUID) ([]FileEntry, error) {
	// 默认查询全部空间的未删除正文文档。
	query := `
		SELECT sp.slug, d.slug, d.title, d.content_md
		FROM documents d
		JOIN spaces sp ON sp.id = d.space_id
		WHERE d.deleted_at IS NULL AND d.is_folder = false
		ORDER BY sp.slug, d.slug
	`
	// 若限定单空间范围，则追加 d.space_id 过滤条件及参数。
	var args []any
	if scopeSpaceID != nil {
		query = `
			SELECT sp.slug, d.slug, d.title, d.content_md
			FROM documents d
			JOIN spaces sp ON sp.id = d.space_id
			WHERE d.deleted_at IS NULL AND d.is_folder = false AND d.space_id = $1
			ORDER BY sp.slug, d.slug
		`
		args = []any{*scopeSpaceID}
	}
	// 执行文档导出查询。
	rows, err := s.rt.Pool().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	// 确保退出前关闭结果集。
	defer rows.Close()

	// 收集所有成功写入归档的 Markdown 文件清单条目。
	entries := []FileEntry{}
	// 逐篇写入可读 Markdown 文件。
	for rows.Next() {
		var spSlug, docSlug, title, md string
		// 扫描空间 slug、文档 slug、标题与正文。
		if err := rows.Scan(&spSlug, &docSlug, &title, &md); err != nil {
			return nil, err
		}
		// 正文为空时回退为包含一级标题的占位内容。
		if md == "" {
			md = "# " + title + "\n"
		}
		// 清理 slug 中的特殊字符后生成归档内安全路径。
		arcPath := path.Join("readable_md", safeName(spSlug), safeName(docSlug)+".md")
		data := []byte(md)
		// 将 Markdown 字节写入 tar 归档。
		if err := writeTarBytes(tw, arcPath, data); err != nil {
			return nil, err
		}
		// 计算文件 SHA-256 并登记清单条目。
		sum := sha256.Sum256(data)
		entries = append(entries, FileEntry{Path: arcPath, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])})
	}
	// 返回条目列表及游标迭代错误。
	return entries, rows.Err()
}

// writeAssets 扫描本地附件目录，将符合范围要求且非符号链接的普通文件写入归档的 assets/ 目录。
func (s *Service) writeAssets(ctx context.Context, tw *tar.Writer, scopeSpaceID *uuid.UUID) ([]FileEntry, error) {
	// 单空间模式下先查出该空间允许打包的附件文件名集合。
	var allowed map[string]bool
	if scopeSpaceID != nil {
		allowed = map[string]bool{}
		// 查询目标空间下所有附件的 storage_key。
		rows, err := s.rt.Pool().Query(ctx, `SELECT storage_key FROM attachments WHERE space_id = $1`, *scopeSpaceID)
		if err != nil {
			return nil, err
		}
		// 提取基础文件名加入白名单集合。
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err == nil {
				allowed[filepath.Base(k)] = true
			}
		}
		// 及时关闭结果集。
		rows.Close()
	}
	// 读取本地附件目录内容；目录尚不存在时视为空附件列表返回。
	dirEntries, err := os.ReadDir(s.assetsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	// 逐个校验并打包附件文件。
	entries := []FileEntry{}
	for _, de := range dirEntries {
		// 跳过子目录和符号链接，防止越界打包。
		if de.IsDir() || de.Type()&os.ModeSymlink != 0 {
			continue
		}
		// 拒绝包含路径穿越或目录分隔符的异常文件名。
		name := de.Name()
		if strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
			continue
		}
		// 单空间模式下仅保留白名单中的附件。
		if allowed != nil && !allowed[name] {
			continue
		}
		// 拼接完整路径并计算 SHA-256 与文件大小。
		full := filepath.Join(s.assetsDir, name)
		sum, size, err := ComputeFileSHA256(full)
		if err != nil {
			return nil, err
		}
		// 打开本地附件源文件。
		f, err := os.Open(full)
		if err != nil {
			return nil, err
		}
		// 写入归档内 assets/<name> 文件头。
		arcPath := "assets/" + name
		hdr := &tar.Header{Name: arcPath, Mode: 0o600, Size: size, ModTime: time.Now().UTC()}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = f.Close()
			return nil, err
		}
		// 流式复制附件内容进 tar 归档。
		if _, err := io.Copy(tw, f); err != nil {
			_ = f.Close()
			return nil, err
		}
		// 关闭当前附件文件句柄并记录清单条目。
		_ = f.Close()
		entries = append(entries, FileEntry{Path: arcPath, Size: size, SHA256: sum})
	}
	// 返回所有已打包附件的清单条目。
	return entries, nil
}

// RestoreFromArchive 仅在未初始化（users 表为空）状态下校验并恢复 .sw-backup.tar.gz。
func (s *Service) RestoreFromArchive(ctx context.Context, archivePath string) (RestoreSummary, error) {
	// 以空口令委派给支持加密归档的通用恢复方法。
	return s.RestoreFromArchiveWithPassphrase(ctx, archivePath, "")
}

// RestoreFromArchiveWithPassphrase 支持恢复明文 .sw-backup.tar.gz 或 SWENC1 加密 .enc 备份包。
func (s *Service) RestoreFromArchiveWithPassphrase(ctx context.Context, archivePath, passphrase string) (RestoreSummary, error) {
	// 前置检查：仅允许在 users 表为空的未初始化实例上执行恢复。
	var userCount int64
	if err := s.rt.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		return RestoreSummary{}, err
	}
	if userCount > 0 {
		return RestoreSummary{}, ErrAlreadyInitialized
	}

	// 若归档为 SWENC1 加密文件则先用口令解密到临时明文文件。
	plainPath, cleanupPlain, err := DecryptBackupFileIfNeeded(archivePath, passphrase)
	if err != nil {
		return RestoreSummary{}, err
	}
	// 若生成了临时解密文件，确保退出前删除。
	if cleanupPlain {
		defer os.Remove(plainPath)
	}

	// 创建隔离的临时解压目录并在函数返回时整体清理。
	extractDir, err := os.MkdirTemp("", "sw-restore-*")
	if err != nil {
		return RestoreSummary{}, err
	}
	defer os.RemoveAll(extractDir)

	// 按文件数量、总大小与路径白名单安全解压 tar.gz 归档。
	if err := extractArchiveSafely(plainPath, extractDir); err != nil {
		return RestoreSummary{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}

	// 读取并解析归档根目录的 manifest.json 清单。
	manifestBytes, err := os.ReadFile(filepath.Join(extractDir, "manifest.json"))
	if err != nil {
		return RestoreSummary{}, fmt.Errorf("%w: missing manifest.json", ErrInvalidArchive)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return RestoreSummary{}, fmt.Errorf("%w: bad manifest.json", ErrInvalidArchive)
	}
	// 校验归档格式标识是否匹配当前系统定义。
	if manifest.Format != ManifestFormat {
		return RestoreSummary{}, fmt.Errorf("%w: unexpected format %q", ErrInvalidArchive, manifest.Format)
	}
	// 校验备份的数据库迁移版本不得高于当前服务端版本。
	currentVer, _ := s.currentSchemaVersion(ctx)
	if manifest.SchemaVersion > currentVer && currentVer > 0 {
		return RestoreSummary{}, fmt.Errorf("%w: backup schema %d newer than server %d", ErrInvalidArchive, manifest.SchemaVersion, currentVer)
	}

	// 逐个校验清单中登记文件的路径安全性与 SHA-256 校验和，并建立索引集合。
	fileSet := map[string]FileEntry{}
	for _, fe := range manifest.Files {
		cleanPath, err := ValidateArchivePath(fe.Path)
		if err != nil {
			return RestoreSummary{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		// 计算解压文件的实际哈希并与清单值比对，防止归档损坏或篡改。
		full := filepath.Join(extractDir, filepath.FromSlash(cleanPath))
		if err := VerifyFileSHA256(full, fe.SHA256); err != nil {
			return RestoreSummary{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		fileSet[cleanPath] = fe
	}

	// 开启单一数据库事务，确保全部数据表原子恢复。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return RestoreSummary{}, err
	}
	// 未提交时自动回滚，避免留下部分导入状态。
	defer tx.Rollback(ctx)

	// 在事务内二次确认 users 表仍为空，防止并发初始化竞态。
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		return RestoreSummary{}, err
	}
	if userCount > 0 {
		return RestoreSummary{}, ErrAlreadyInitialized
	}

	// 按依赖顺序组装待恢复表清单；若备份含向量则追加 document_chunks。
	counts := map[string]int64{}
	tables := append([]string(nil), ExportTables...)
	if manifest.IncludeVectors {
		tables = append(tables, "document_chunks")
	}
	// 逐表批量导入 NDJSON 数据并累计导入行数。
	for _, tbl := range tables {
		arcPath := "data/" + tbl + ".ndjson"
		// 跳过归档中未包含的可选或单空间被裁剪的表。
		if _, exists := fileSet[arcPath]; !exists {
			continue
		}
		// 调用批量导入方法写入当前事务。
		n, err := s.restoreTableNDJSON(ctx, tx, tbl, filepath.Join(extractDir, filepath.FromSlash(arcPath)))
		if err != nil {
			return RestoreSummary{}, fmt.Errorf("restore table %s: %w", tbl, err)
		}
		// 记录表导入行数。
		counts[tbl] = n
	}

	// 提交数据表恢复事务。
	if err := tx.Commit(ctx); err != nil {
		return RestoreSummary{}, err
	}

	// 事务提交后再还原附件文件。
	assetsRestored := 0
	for p := range fileSet {
		// 仅处理 assets/ 前缀下的归档条目。
		if !strings.HasPrefix(p, "assets/") {
			continue
		}
		// 再次校验基础文件名不含路径穿越或分隔符。
		name := path.Base(p)
		if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
			continue
		}
		// 将解压出的附件以 0600 权限拷贝至本地附件目录。
		src := filepath.Join(extractDir, filepath.FromSlash(p))
		dst := filepath.Join(s.assetsDir, name)
		if err := copyFile(src, dst, 0o600); err != nil {
			return RestoreSummary{}, err
		}
		// 累加成功还原的附件计数。
		assetsRestored++
	}

	// 若未携带向量，自动批量入队 River 异步重建索引。
	queued := 0
	if !manifest.IncludeVectors && s.rt.River() != nil {
		queued = s.enqueueReindexAll(ctx)
	}

	// 汇总并返回本次恢复的版本、行数、附件数与重建索引任务数。
	return RestoreSummary{
		SchemaVersion:  manifest.SchemaVersion,
		AppVersion:     manifest.AppVersion,
		RowCounts:      counts,
		AssetsRestored: assetsRestored,
		ReindexQueued:  queued,
	}, nil
}

// restoreTableNDJSON 逐行读取 NDJSON 文件并使用 pgx.Batch 批量导入到指定数据表（事务内执行）。
func (s *Service) restoreTableNDJSON(ctx context.Context, tx pgx.Tx, table, filePath string) (int64, error) {
	// 查询目标表当前存在的所有非生成列。
	cols, err := s.nonGeneratedColumns(ctx, table)
	if err != nil {
		return 0, err
	}
	// 对全部列名做 PostgreSQL 标识符安全转义。
	quotedCols := make([]string, len(cols))
	for i, c := range cols {
		quotedCols[i] = pgx.Identifier{c}.Sanitize()
	}
	// 拼接列名列表与转义后的表名，构造 jsonb_populate_record 批量插入 SQL。
	colList := strings.Join(quotedCols, ", ")
	tblIdent := pgx.Identifier{table}.Sanitize()
	sql := fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM jsonb_populate_record(NULL::%s, $1::jsonb)", tblIdent, colList, colList, tblIdent)

	// 打开解压后的 NDJSON 数据文件。
	f, err := os.Open(filePath)
	if err != nil {
		return 0, err
	}
	// 确保函数返回前关闭文件句柄。
	defer f.Close()

	// 配置行扫描器：初始缓冲 64 KiB，单行上限 maxNDJSONLineBytes（32 MiB）。
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), maxNDJSONLineBytes)
	// count 统计实际导入的记录行数。
	var count int64
	// 构造批量请求对象，每攒够 batchLimit 条提交一次以减少网络往返。
	batch := &pgx.Batch{}
	const batchLimit = 200
	// flush 将当前批队列中的 INSERT 语句发往数据库并逐条校验执行结果。
	flush := func() error {
		// 空批次直接跳过。
		if batch.Len() == 0 {
			return nil
		}
		// 在当前事务上发送批量命令。
		br := tx.SendBatch(ctx, batch)
		// 顺序消费每条 SQL 的执行状态，遇错立即关闭并返回。
		for i := 0; i < batch.Len(); i++ {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return err
			}
		}
		// 重置批次并关闭 BatchResults。
		batch = &pgx.Batch{}
		return br.Close()
	}
	// 逐行解析并入批写入。
	for scanner.Scan() {
		// 去除行首尾空白并跳过空行。
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		// 对 ai_models 表兼容旧版单值 model_type/is_default 字段结构。
		if table == "ai_models" {
			normalized, err := normalizeLegacyAIModelRow(line)
			if err != nil {
				return 0, err
			}
			line = normalized
		}
		// 将 JSON 行加入批量插入队列并递增计数。
		batch.Queue(sql, string(line))
		count++
		// 达到批次上限时立即刷盘提交到事务。
		if batch.Len() >= batchLimit {
			if err := flush(); err != nil {
				return 0, err
			}
		}
	}
	// 检查文件扫描过程中是否发生 I/O 或超长行错误。
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	// 刷新最后一批剩余待执行语句。
	if err := flush(); err != nil {
		return 0, err
	}
	// 返回该表实际导入的总行数。
	return count, nil
}

// normalizeLegacyAIModelRow 将旧版备份中的单值 model_type/is_default 转换为 model_types/default_for。
func normalizeLegacyAIModelRow(raw []byte) ([]byte, error) {
	// 将单行 JSON 反序列化为通用键值映射。
	var row map[string]any
	if err := json.Unmarshal(raw, &row); err != nil {
		return nil, err
	}
	// 若已存在新版 model_types 字段，仅在缺失或为 null 时补齐 default_for 空数组。
	if existing, ok := row["model_types"]; ok && existing != nil {
		if _, hasDefaultFor := row["default_for"]; !hasDefaultFor || row["default_for"] == nil {
			row["default_for"] = []string{}
			return json.Marshal(row)
		}
		// 新格式完整，原样返回避免多余重编码。
		return raw, nil
	}
	// 读取旧版单值 model_type，缺失或为空时默认归为 chat。
	mt, _ := row["model_type"].(string)
	mt = strings.TrimSpace(mt)
	if mt == "" {
		mt = "chat"
	}
	// 读取旧版 is_default 标志，转换为 model_types 与 default_for 数组。
	isDefault, _ := row["is_default"].(bool)
	row["model_types"] = []string{mt}
	if isDefault {
		row["default_for"] = []string{mt}
	} else {
		row["default_for"] = []string{}
	}
	// 移除旧版字段避免 jsonb_populate_record 混淆，并重新序列化。
	delete(row, "model_type")
	delete(row, "is_default")
	return json.Marshal(row)
}

// enqueueReindexAll 在恢复未含向量的备份后，为所有未删除且允许 AI 索引的文档批量入队重建索引任务。
func (s *Service) enqueueReindexAll(ctx context.Context) int {
	// 若未配置 River 客户端则跳过重建索引入队。
	riverCli := s.rt.River()
	if riverCli == nil {
		return 0
	}
	// 查询所有需要重建向量索引的正文文档 ID。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id FROM documents WHERE deleted_at IS NULL AND is_folder = false AND exclude_from_ai = false
	`)
	if err != nil {
		return 0
	}
	// 确保退出前关闭结果集。
	defer rows.Close()
	// 先将全部文档 ID 收集到内存切片，避免持游标并发插入任务。
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	// 逐个文档插入强制重建索引任务并统计成功入队数。
	queued := 0
	for _, id := range ids {
		if _, err := riverCli.Insert(ctx, ragworker.IndexDocArgs{DocumentID: id, Force: true}, nil); err == nil {
			queued++
		}
	}
	// 返回成功入队的文档索引任务总数。
	return queued
}

// nonGeneratedColumns 按列顺序查询 public schema 下指定表的非生成列名列表。
func (s *Service) nonGeneratedColumns(ctx context.Context, table string) ([]string, error) {
	// 通过 information_schema.columns 过滤掉生成列（is_generated = 'NEVER'）。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT column_name
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = $1 AND is_generated = 'NEVER'
		ORDER BY ordinal_position
	`, table)
	if err != nil {
		return nil, err
	}
	// 确保退出前关闭结果集。
	defer rows.Close()
	// 收集全部非生成列名。
	cols := []string{}
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			return nil, err
		}
		cols = append(cols, col)
	}
	// 返回列名切片及迭代错误。
	return cols, rows.Err()
}

// currentSchemaVersion 查询当前数据库已应用的最新 goose 迁移版本号。
func (s *Service) currentSchemaVersion(ctx context.Context) (int64, error) {
	// 查询已应用迁移的最大 version_id；表为空时 COALESCE 返回 0。
	var ver int64
	err := s.rt.Pool().QueryRow(ctx, `SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied = true`).Scan(&ver)
	return ver, err
}

// extractArchiveSafely 在文件数、解压总字节数与路径合法性三重限制下安全解压 tar.gz 备份归档。
func extractArchiveSafely(archivePath, destDir string) error {
	// 打开归档文件。
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	// 初始化 gzip 解压流。
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	// 在解压流上构建 tar 读取器。
	tr := tar.NewReader(gz)

	// total 累计已解压字节数，count 累计已处理常规文件数。
	var total int64
	count := 0
	// 循环遍历归档中的每个 tar 条目。
	for {
		hdr, err := tr.Next()
		// 到达归档末尾则正常结束解压。
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		// 跳过显式目录条目，目录会在写入文件时按需创建。
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		// 仅允许常规文件，拒绝符号链接、硬链接及设备节点等特殊条目。
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("unsupported archive entry type: %v", hdr.Name)
		}
		// 校验文件条目数量不超过安全上限。
		count++
		if count > maxRestoreFiles {
			return fmt.Errorf("too many files in backup archive")
		}
		// 校验并规范化归档相对路径，防范路径穿越（Zip Slip）。
		cleanPath, err := ValidateArchivePath(hdr.Name)
		if err != nil {
			return err
		}
		// 拼接目标绝对路径并确保父目录存在（0700）。
		dst := filepath.Join(destDir, filepath.FromSlash(cleanPath))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		// 以 0600 权限创建目标文件。
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		// 计算剩余允许解压的字节额度，防止 gzip 炸弹耗尽磁盘。
		remaining := maxRestoreTotalSize - total
		if remaining <= 0 {
			_ = out.Close()
			return fmt.Errorf("backup archive exceeds max extracted size")
		}
		// 最多读取 remaining+1 字节以精确探测是否突破总大小上限。
		written, err := io.Copy(out, io.LimitReader(tr, remaining+1))
		_ = out.Close()
		if err != nil {
			return err
		}
		// 累加实际写入字节数并再次检查是否超限。
		total += written
		if total > maxRestoreTotalSize {
			return fmt.Errorf("backup archive exceeds max extracted size")
		}
	}
}

// writeTarBytes 将内存中的字节切片以 0600 权限写入 tar 归档的指定相对路径。
func writeTarBytes(tw *tar.Writer, arcPath string, data []byte) error {
	// 构造 tar 条目头信息。
	hdr := &tar.Header{
		Name:    arcPath,
		Mode:    0o600,
		Size:    int64(len(data)),
		ModTime: time.Now().UTC(),
	}
	// 先写入文件头再写入完整数据内容。
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

// copyFile 将源文件完整拷贝到目标路径并设置目标文件权限模式。
func copyFile(src, dst string, mode os.FileMode) error {
	// 打开源文件只读句柄。
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// 创建或覆盖目标文件并应用指定权限。
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	// 流式拷贝文件内容。
	_, err = io.Copy(out, in)
	return err
}

// safeName 将任意字符串中除字母、数字、连字符和下划线以外的字符替换为下划线，用于构造安全文件名。
func safeName(s string) string {
	// 逐个 Unicode 符文映射，保留 ASCII 安全字符集。
	cleaned := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
	// 若过滤结果为空则回退为默认占位名 item。
	if cleaned == "" {
		return "item"
	}
	return cleaned
}
