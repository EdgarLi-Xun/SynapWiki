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

const (
	maxRestoreFiles     = 20000
	maxRestoreTotalSize = int64(2) << 30 // 2 GiB
	maxNDJSONLineBytes  = 32 << 20       // 32 MiB
)

var (
	ErrNotFound           = errors.New("backup not found")
	ErrAlreadyInitialized = errors.New("instance already initialized")
	ErrInvalidArchive     = errors.New("invalid backup archive")
)

// BackupRecord 对外返回备份任务与文件元数据。
type BackupRecord struct {
	ID             uuid.UUID       `json:"id"`
	BackupType     string          `json:"backup_type"`
	ScopeSpaceID   *uuid.UUID      `json:"scope_space_id,omitempty"`
	TriggerMode    string          `json:"trigger_mode"`
	Status         string          `json:"status"`
	IncludeVectors bool            `json:"include_vectors"`
	IsEncrypted    bool            `json:"is_encrypted"`
	SchemaVersion  int64           `json:"schema_version"`
	StorageKey     *string         `json:"storage_key"`
	SizeBytes      int64           `json:"size_bytes"`
	SHA256Checksum *string         `json:"sha256_checksum"`
	Stats          json.RawMessage `json:"stats"`
	ErrorMessage   *string         `json:"error_message"`
	CreatedAt      time.Time       `json:"created_at"`
	CompletedAt    *time.Time      `json:"completed_at"`
}

// CreateOptions 控制单次全量、单空间或恢复前快照备份选项。
type CreateOptions struct {
	BackupType        string     `json:"backup_type,omitempty"` // full | space | pre_restore_snapshot
	ScopeSpaceID      *uuid.UUID `json:"scope_space_id,omitempty"`
	IncludeVectors    bool       `json:"include_vectors"`
	IncludeReadableMD bool       `json:"include_readable_md"`
}

// RestoreSummary 返回恢复后的校验与导入统计。
type RestoreSummary struct {
	SchemaVersion  int64            `json:"schema_version"`
	AppVersion     string           `json:"app_version"`
	RowCounts      map[string]int64 `json:"row_counts"`
	AssetsRestored int              `json:"assets_restored"`
	ReindexQueued  int              `json:"reindex_queued"`
}

// BackupArgs 是 River 异步备份任务参数。
type BackupArgs struct {
	BackupID          uuid.UUID  `json:"backup_id"`
	BackupType        string     `json:"backup_type,omitempty"`
	ScopeSpaceID      *uuid.UUID `json:"scope_space_id,omitempty"`
	IncludeVectors    bool       `json:"include_vectors"`
	IncludeReadableMD bool       `json:"include_readable_md"`
}

func (BackupArgs) Kind() string { return "system_backup" }

func (BackupArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 2}
}

// Service 提供流式全量备份与未初始化一键恢复。
type Service struct {
	rt         *runtime.Runtime
	cfg        config.Config
	backupDir  string
	assetsDir  string
}

// NewService 创建备份服务并确保本地目录存在。
func NewService(rt *runtime.Runtime, cfg config.Config) (*Service, error) {
	backupDir := filepath.Join(cfg.DataDir, "backups")
	assetsDir := filepath.Join(cfg.DataDir, "assets")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(assetsDir, 0o700); err != nil {
		return nil, err
	}
	return &Service{rt: rt, cfg: cfg, backupDir: backupDir, assetsDir: assetsDir}, nil
}

// BackupDir 返回备份目录路径。
func (s *Service) BackupDir() string { return s.backupDir }

// RegisterWorker 向 River 注册异步备份 Worker。
func (s *Service) RegisterWorker(workers *river.Workers) error {
	return river.AddWorkerSafely(workers, &backupWorker{svc: s})
}

type backupWorker struct {
	river.WorkerDefaults[BackupArgs]
	svc *Service
}

func (w *backupWorker) Work(ctx context.Context, job *river.Job[BackupArgs]) error {
	return w.svc.runBackupJob(ctx, job.Args)
}

// List 返回最近 50 条备份记录。
func (s *Service) List(ctx context.Context) ([]BackupRecord, error) {
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, backup_type, scope_space_id, trigger_mode, status, include_vectors, is_encrypted,
		       schema_version, storage_key, size_bytes, sha256_checksum, stats,
		       error_message, created_at, completed_at
		FROM backup_records
		ORDER BY created_at DESC
		LIMIT 50
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []BackupRecord{}
	for rows.Next() {
		var r BackupRecord
		if err := rows.Scan(
			&r.ID, &r.BackupType, &r.ScopeSpaceID, &r.TriggerMode, &r.Status, &r.IncludeVectors, &r.IsEncrypted,
			&r.SchemaVersion, &r.StorageKey, &r.SizeBytes, &r.SHA256Checksum, &r.Stats,
			&r.ErrorMessage, &r.CreatedAt, &r.CompletedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Enqueue 创建手动 backup_records 记录并在同一事务入队 River 异步打包任务。
func (s *Service) Enqueue(ctx context.Context, createdBy uuid.UUID, opts CreateOptions) (BackupRecord, error) {
	return s.enqueue(ctx, &createdBy, "manual", opts)
}

// EnqueueScheduled 创建定时 backup_records 记录并在同一事务入队 River 异步打包任务。
func (s *Service) EnqueueScheduled(ctx context.Context, opts CreateOptions) (BackupRecord, error) {
	return s.enqueue(ctx, nil, "scheduled", opts)
}

func normalizeBackupType(opts CreateOptions) (string, *uuid.UUID, error) {
	bt := strings.TrimSpace(opts.BackupType)
	if bt == "" {
		if opts.ScopeSpaceID != nil {
			bt = "space"
		} else {
			bt = "full"
		}
	}
	switch bt {
	case "full", "pre_restore_snapshot":
		return bt, nil, nil
	case "space":
		if opts.ScopeSpaceID == nil || *opts.ScopeSpaceID == uuid.Nil {
			return "", nil, fmt.Errorf("scope_space_id required for space backup")
		}
		return bt, opts.ScopeSpaceID, nil
	default:
		return "", nil, fmt.Errorf("invalid backup_type %q", bt)
	}
}

func (s *Service) enqueue(ctx context.Context, createdBy *uuid.UUID, triggerMode string, opts CreateOptions) (BackupRecord, error) {
	backupType, scopeSpaceID, err := normalizeBackupType(opts)
	if err != nil {
		return BackupRecord{}, err
	}
	schemaVer, _ := s.currentSchemaVersion(ctx)
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return BackupRecord{}, err
	}
	defer tx.Rollback(ctx)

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
	if err != nil {
		return BackupRecord{}, err
	}
	if riverCli := s.rt.River(); riverCli != nil {
		if _, err := riverCli.InsertTx(ctx, tx, BackupArgs{
			BackupID:          r.ID,
			BackupType:        backupType,
			ScopeSpaceID:      scopeSpaceID,
			IncludeVectors:    opts.IncludeVectors,
			IncludeReadableMD: opts.IncludeReadableMD,
		}, nil); err != nil {
			return BackupRecord{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return BackupRecord{}, err
	}
	return r, nil
}

// ResolveDownload 返回可下载的备份文件绝对路径与文件名。
func (s *Service) ResolveDownload(ctx context.Context, id uuid.UUID) (fullPath, downloadName string, err error) {
	var status string
	var key *string
	err = s.rt.Pool().QueryRow(ctx, `
		SELECT status, storage_key FROM backup_records WHERE id = $1
	`, id).Scan(&status, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	if status != "ready" || key == nil || *key == "" {
		return "", "", ErrNotFound
	}
	name, err := ValidateLocalBackupName(*key)
	if err != nil {
		return "", "", ErrNotFound
	}
	full := filepath.Join(s.backupDir, name)
	if _, err := os.Stat(full); err != nil {
		return "", "", ErrNotFound
	}
	return full, name, nil
}

func (s *Service) runBackupJob(ctx context.Context, args BackupArgs) error {
	start := time.Now()
	slog.Info("backup job started", "backup_id", args.BackupID, "backup_type", args.BackupType, "include_vectors", args.IncludeVectors)
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET status = 'running', error_message = NULL WHERE id = $1`, args.BackupID)
	filename := fmt.Sprintf("synapwiki-%s-%s%s", time.Now().UTC().Format("20060102-150405"), args.BackupID.String()[:8], BackupFileSuffix)
	destPath := filepath.Join(s.backupDir, filename)
	tmpPath := destPath + ".tmp"

	manifest, err := s.writeArchive(ctx, tmpPath, args)
	if err != nil {
		_ = os.Remove(tmpPath)
		msg := err.Error()
		if len(msg) > 300 {
			msg = msg[:300]
		}
		slog.Error("backup archive write failed", "backup_id", args.BackupID, "err", sanitizeBackupErr(err))
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET status = 'failed', error_message = $2 WHERE id = $1`, args.BackupID, msg)
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET status = 'failed', error_message = '保存备份文件失败' WHERE id = $1`, args.BackupID)
		return err
	}
	policy := s.LoadPolicy()
	isEncrypted := false
	finalName := filename
	finalPath := destPath
	if policy.EncryptPass != "" {
		raw, rErr := os.ReadFile(destPath)
		if rErr != nil {
			_ = os.Remove(destPath)
			msg := "读取备份包以加密失败: " + sanitizeBackupErr(rErr, policy.EncryptPass)
			_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET status = 'failed', error_message = $2 WHERE id = $1`, args.BackupID, msg)
			return rErr
		}
		enc, eErr := EncryptBackupBytes(raw, policy.EncryptPass)
		if eErr != nil {
			_ = os.Remove(destPath)
			msg := "加密备份失败: " + sanitizeBackupErr(eErr, policy.EncryptPass)
			_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET status = 'failed', error_message = $2 WHERE id = $1`, args.BackupID, msg)
			return eErr
		}
		encPath := destPath + encSuffix
		if wErr := os.WriteFile(encPath, enc, 0o600); wErr != nil {
			_ = os.Remove(destPath)
			msg := "写入加密备份失败: " + sanitizeBackupErr(wErr, policy.EncryptPass)
			_, _ = s.rt.Pool().Exec(ctx, `UPDATE backup_records SET status = 'failed', error_message = $2 WHERE id = $1`, args.BackupID, msg)
			return wErr
		}
		_ = os.Remove(destPath)
		finalPath = encPath
		finalName = filename + encSuffix
		isEncrypted = true
	}

	var warnMsg *string
	if policy.RemoteType == "webdav" && policy.RemoteEndpoint != "" {
		data, rErr := os.ReadFile(finalPath)
		if rErr != nil {
			w := "本地备份已完成，但读取文件推送 WebDAV 失败: " + sanitizeBackupErr(rErr, policy.RemoteSecretKey, policy.EncryptPass)
			warnMsg = &w
			slog.Warn("backup webdav read failed", "backup_id", args.BackupID, "err", sanitizeBackupErr(rErr, policy.RemoteSecretKey, policy.EncryptPass))
		} else if uErr := UploadWebDAV(ctx, policy.RemoteEndpoint, policy.RemoteAccessKey, policy.RemoteSecretKey, finalName, data); uErr != nil {
			w := "本地备份已完成，但 WebDAV 推送失败: " + sanitizeBackupErr(uErr, policy.RemoteSecretKey, policy.EncryptPass)
			warnMsg = &w
			slog.Warn("backup webdav upload failed", "backup_id", args.BackupID, "err", sanitizeBackupErr(uErr, policy.RemoteSecretKey, policy.EncryptPass))
		}
	} else if policy.RemoteType == "s3" && policy.RemoteEndpoint != "" && policy.RemoteBucket != "" {
		data, rErr := os.ReadFile(finalPath)
		if rErr != nil {
			w := "本地备份已完成，但读取文件推送 S3 失败: " + sanitizeBackupErr(rErr, policy.RemoteSecretKey, policy.EncryptPass)
			warnMsg = &w
			slog.Warn("backup s3 read failed", "backup_id", args.BackupID, "err", sanitizeBackupErr(rErr, policy.RemoteSecretKey, policy.EncryptPass))
		} else if uErr := UploadS3SigV4(ctx, policy.RemoteEndpoint, policy.RemoteBucket, policy.RemoteRegion, policy.RemoteAccessKey, policy.RemoteSecretKey, finalName, data); uErr != nil {
			w := "本地备份已完成，但 S3 推送失败: " + sanitizeBackupErr(uErr, policy.RemoteSecretKey, policy.EncryptPass)
			warnMsg = &w
			slog.Warn("backup s3 upload failed", "backup_id", args.BackupID, "err", sanitizeBackupErr(uErr, policy.RemoteSecretKey, policy.EncryptPass))
		}
	}
	s.RotateLocalBackups(policy.RetentionCount)

	checksum, size, err := ComputeFileSHA256(finalPath)
	if err != nil {
		return err
	}
	statsJSON, _ := json.Marshal(manifest.RowCounts)
	_, err = s.rt.Pool().Exec(ctx, `
		UPDATE backup_records
		SET status = 'ready', storage_key = $2, size_bytes = $3, sha256_checksum = $4,
		    stats = $5, is_encrypted = $6, completed_at = now(), error_message = $7
		WHERE id = $1
	`, args.BackupID, finalName, size, checksum, statsJSON, isEncrypted, warnMsg)
	if err != nil {
		slog.Error("backup record finalize failed", "backup_id", args.BackupID, "err", err)
		return err
	}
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

func (s *Service) writeArchive(ctx context.Context, tmpPath string, args BackupArgs) (Manifest, error) {
	outFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return Manifest{}, err
	}
	defer outFile.Close()

	gz := gzip.NewWriter(outFile)
	tw := tar.NewWriter(gz)

	schemaVer, _ := s.currentSchemaVersion(ctx)
	bt := args.BackupType
	if bt == "" {
		bt = "full"
	}
	scopeStr := ""
	if args.ScopeSpaceID != nil {
		scopeStr = args.ScopeSpaceID.String()
	}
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

	tables := append([]string(nil), ExportTables...)
	if args.IncludeVectors {
		tables = append(tables, "document_chunks")
	}

	for _, tbl := range tables {
		whereClause, skip := spaceTableQuery(tbl, args.ScopeSpaceID)
		if skip {
			continue
		}
		arcPath := "data/" + tbl + ".ndjson"
		var (
			entry FileEntry
			count int64
		)
		if whereClause != "" && args.ScopeSpaceID != nil {
			entry, count, err = s.writeTableNDJSON(ctx, tw, tbl, arcPath, whereClause, *args.ScopeSpaceID)
		} else {
			entry, count, err = s.writeTableNDJSON(ctx, tw, tbl, arcPath, "")
		}
		if err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return Manifest{}, fmt.Errorf("export table %s: %w", tbl, err)
		}
		manifest.RowCounts[tbl] = count
		manifest.Files = append(manifest.Files, entry)
	}

	if args.IncludeReadableMD {
		mdEntries, err := s.writeReadableMD(ctx, tw, args.ScopeSpaceID)
		if err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return Manifest{}, err
		}
		manifest.Files = append(manifest.Files, mdEntries...)
	}

	assetEntries, err := s.writeAssets(ctx, tw, args.ScopeSpaceID)
	if err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return Manifest{}, err
	}
	manifest.Files = append(manifest.Files, assetEntries...)

	mBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return Manifest{}, err
	}
	if err := writeTarBytes(tw, "manifest.json", mBytes); err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return Manifest{}, err
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return Manifest{}, err
	}
	if err := gz.Close(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func spaceTableQuery(table string, scopeSpaceID *uuid.UUID) (whereClause string, skip bool) {
	if scopeSpaceID == nil {
		return "", false
	}
	switch table {
	case "spaces":
		return " WHERE t.id = $1", false
	case "space_members", "documents", "attachments", "roadmaps", "document_chunks":
		return " WHERE t.space_id = $1", false
	case "roadmap_stages", "roadmap_nodes", "roadmap_node_quizzes", "roadmap_notes":
		return " WHERE t.roadmap_id IN (SELECT id FROM roadmaps WHERE space_id = $1)", false
	case "roadmap_note_syncs":
		return " WHERE t.target_kind = 'document' AND t.target_space_id = $1 AND t.note_id IN (SELECT rn.id FROM roadmap_notes rn JOIN roadmaps r ON r.id = rn.roadmap_id WHERE r.space_id = $1)", false
	case "team_sync_links":
		return " WHERE t.target_space_id = $1", false
	case "team_sync_assets":
		return " WHERE t.target_space_id = $1 AND t.source_asset_id IN (SELECT id FROM attachments WHERE space_id = $1)", false
	case "user_node_progress":
		return " WHERE t.node_id IN (SELECT rn.id FROM roadmap_nodes rn JOIN roadmaps r ON r.id = rn.roadmap_id WHERE r.space_id = $1)", false
	case "learning_checkins":
		return " WHERE t.roadmap_id IN (SELECT id FROM roadmaps WHERE space_id = $1)", false
	case "users":
		return " WHERE t.id IN (SELECT owner_id FROM spaces WHERE id = $1 UNION SELECT user_id FROM space_members WHERE space_id = $1)", false
	default:
		// 跳过全局级表（api_tokens/user_invites/ai_models/qa_*/share_links）
		return "", true
	}
}

func (s *Service) writeTableNDJSON(ctx context.Context, tw *tar.Writer, table, arcPath, whereClause string, queryArgs ...any) (FileEntry, int64, error) {
	cols, err := s.nonGeneratedColumns(ctx, table)
	if err != nil {
		return FileEntry{}, 0, err
	}
	if len(cols) == 0 {
		return FileEntry{}, 0, fmt.Errorf("no columns found")
	}

	// 流式游标写入临时文件以计算精确 Size 与 SHA-256，避免将大表全部加载进内存（适配 256MB 容器）。
	tmp, err := os.CreateTemp("", "sw-tbl-*.ndjson")
	if err != nil {
		return FileEntry{}, 0, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	exprParts := make([]string, 0, len(cols)*2)
	for _, c := range cols {
		q := pgx.Identifier{c}.Sanitize()
		exprParts = append(exprParts, fmt.Sprintf("'%s'", strings.ReplaceAll(c, "'", "''")), "t."+q)
	}
	orderClause := ""
	switch table {
	case "documents":
		orderClause = " ORDER BY nlevel(t.tree_path), t.created_at, t.id"
	case "roadmaps":
		orderClause = " ORDER BY t.created_at, t.id"
	}
	sql := fmt.Sprintf("SELECT jsonb_build_object(%s)::text FROM %s t%s%s", strings.Join(exprParts, ", "), pgx.Identifier{table}.Sanitize(), whereClause, orderClause)
	rows, err := s.rt.Pool().Query(ctx, sql, queryArgs...)
	if err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	h := sha256.New()
	bw := bufio.NewWriterSize(io.MultiWriter(tmp, h), 64*1024)
	var count int64
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			rows.Close()
			_ = tmp.Close()
			return FileEntry{}, 0, err
		}
		_, _ = bw.WriteString(line)
		_ = bw.WriteByte('\n')
		count++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	stat, err := tmp.Stat()
	if err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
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
	if _, err := io.Copy(tw, tmp); err != nil {
		_ = tmp.Close()
		return FileEntry{}, 0, err
	}
	_ = tmp.Close()
	return FileEntry{Path: arcPath, Size: stat.Size(), SHA256: hex.EncodeToString(h.Sum(nil))}, count, nil
}

func (s *Service) writeReadableMD(ctx context.Context, tw *tar.Writer, scopeSpaceID *uuid.UUID) ([]FileEntry, error) {
	query := `
		SELECT sp.slug, d.slug, d.title, d.content_md
		FROM documents d
		JOIN spaces sp ON sp.id = d.space_id
		WHERE d.deleted_at IS NULL AND d.is_folder = false
		ORDER BY sp.slug, d.slug
	`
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
	rows, err := s.rt.Pool().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []FileEntry{}
	for rows.Next() {
		var spSlug, docSlug, title, md string
		if err := rows.Scan(&spSlug, &docSlug, &title, &md); err != nil {
			return nil, err
		}
		if md == "" {
			md = "# " + title + "\n"
		}
		arcPath := path.Join("readable_md", safeName(spSlug), safeName(docSlug)+".md")
		data := []byte(md)
		if err := writeTarBytes(tw, arcPath, data); err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		entries = append(entries, FileEntry{Path: arcPath, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])})
	}
	return entries, rows.Err()
}

func (s *Service) writeAssets(ctx context.Context, tw *tar.Writer, scopeSpaceID *uuid.UUID) ([]FileEntry, error) {
	var allowed map[string]bool
	if scopeSpaceID != nil {
		allowed = map[string]bool{}
		rows, err := s.rt.Pool().Query(ctx, `SELECT storage_key FROM attachments WHERE space_id = $1`, *scopeSpaceID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err == nil {
				allowed[filepath.Base(k)] = true
			}
		}
		rows.Close()
	}
	dirEntries, err := os.ReadDir(s.assetsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	entries := []FileEntry{}
	for _, de := range dirEntries {
		if de.IsDir() || de.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := de.Name()
		if strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
			continue
		}
		if allowed != nil && !allowed[name] {
			continue
		}
		full := filepath.Join(s.assetsDir, name)
		sum, size, err := ComputeFileSHA256(full)
		if err != nil {
			return nil, err
		}
		f, err := os.Open(full)
		if err != nil {
			return nil, err
		}
		arcPath := "assets/" + name
		hdr := &tar.Header{Name: arcPath, Mode: 0o600, Size: size, ModTime: time.Now().UTC()}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = f.Close()
			return nil, err
		}
		if _, err := io.Copy(tw, f); err != nil {
			_ = f.Close()
			return nil, err
		}
		_ = f.Close()
		entries = append(entries, FileEntry{Path: arcPath, Size: size, SHA256: sum})
	}
	return entries, nil
}

// RestoreFromArchive 仅在未初始化（users 表为空）状态下校验并恢复 .sw-backup.tar.gz。
func (s *Service) RestoreFromArchive(ctx context.Context, archivePath string) (RestoreSummary, error) {
	return s.RestoreFromArchiveWithPassphrase(ctx, archivePath, "")
}

// RestoreFromArchiveWithPassphrase 支持恢复明文 .sw-backup.tar.gz 或 SWENC1 加密 .enc 备份包。
func (s *Service) RestoreFromArchiveWithPassphrase(ctx context.Context, archivePath, passphrase string) (RestoreSummary, error) {
	var userCount int64
	if err := s.rt.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		return RestoreSummary{}, err
	}
	if userCount > 0 {
		return RestoreSummary{}, ErrAlreadyInitialized
	}

	plainPath, cleanupPlain, err := DecryptBackupFileIfNeeded(archivePath, passphrase)
	if err != nil {
		return RestoreSummary{}, err
	}
	if cleanupPlain {
		defer os.Remove(plainPath)
	}

	extractDir, err := os.MkdirTemp("", "sw-restore-*")
	if err != nil {
		return RestoreSummary{}, err
	}
	defer os.RemoveAll(extractDir)

	if err := extractArchiveSafely(plainPath, extractDir); err != nil {
		return RestoreSummary{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}

	manifestBytes, err := os.ReadFile(filepath.Join(extractDir, "manifest.json"))
	if err != nil {
		return RestoreSummary{}, fmt.Errorf("%w: missing manifest.json", ErrInvalidArchive)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return RestoreSummary{}, fmt.Errorf("%w: bad manifest.json", ErrInvalidArchive)
	}
	if manifest.Format != ManifestFormat {
		return RestoreSummary{}, fmt.Errorf("%w: unexpected format %q", ErrInvalidArchive, manifest.Format)
	}
	currentVer, _ := s.currentSchemaVersion(ctx)
	if manifest.SchemaVersion > currentVer && currentVer > 0 {
		return RestoreSummary{}, fmt.Errorf("%w: backup schema %d newer than server %d", ErrInvalidArchive, manifest.SchemaVersion, currentVer)
	}

	fileSet := map[string]FileEntry{}
	for _, fe := range manifest.Files {
		cleanPath, err := ValidateArchivePath(fe.Path)
		if err != nil {
			return RestoreSummary{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		full := filepath.Join(extractDir, filepath.FromSlash(cleanPath))
		if err := VerifyFileSHA256(full, fe.SHA256); err != nil {
			return RestoreSummary{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		fileSet[cleanPath] = fe
	}

	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return RestoreSummary{}, err
	}
	defer tx.Rollback(ctx)

	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		return RestoreSummary{}, err
	}
	if userCount > 0 {
		return RestoreSummary{}, ErrAlreadyInitialized
	}

	counts := map[string]int64{}
	tables := append([]string(nil), ExportTables...)
	if manifest.IncludeVectors {
		tables = append(tables, "document_chunks")
	}
	for _, tbl := range tables {
		arcPath := "data/" + tbl + ".ndjson"
		if _, exists := fileSet[arcPath]; !exists {
			continue
		}
		n, err := s.restoreTableNDJSON(ctx, tx, tbl, filepath.Join(extractDir, filepath.FromSlash(arcPath)))
		if err != nil {
			return RestoreSummary{}, fmt.Errorf("restore table %s: %w", tbl, err)
		}
		counts[tbl] = n
	}

	if err := tx.Commit(ctx); err != nil {
		return RestoreSummary{}, err
	}

	// 事务提交后再还原附件文件。
	assetsRestored := 0
	for p := range fileSet {
		if !strings.HasPrefix(p, "assets/") {
			continue
		}
		name := path.Base(p)
		if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
			continue
		}
		src := filepath.Join(extractDir, filepath.FromSlash(p))
		dst := filepath.Join(s.assetsDir, name)
		if err := copyFile(src, dst, 0o600); err != nil {
			return RestoreSummary{}, err
		}
		assetsRestored++
	}

	// 若未携带向量，自动批量入队 River 异步重建索引。
	queued := 0
	if !manifest.IncludeVectors && s.rt.River() != nil {
		queued = s.enqueueReindexAll(ctx)
	}

	return RestoreSummary{
		SchemaVersion:  manifest.SchemaVersion,
		AppVersion:     manifest.AppVersion,
		RowCounts:      counts,
		AssetsRestored: assetsRestored,
		ReindexQueued:  queued,
	}, nil
}

func (s *Service) restoreTableNDJSON(ctx context.Context, tx pgx.Tx, table, filePath string) (int64, error) {
	cols, err := s.nonGeneratedColumns(ctx, table)
	if err != nil {
		return 0, err
	}
	quotedCols := make([]string, len(cols))
	for i, c := range cols {
		quotedCols[i] = pgx.Identifier{c}.Sanitize()
	}
	colList := strings.Join(quotedCols, ", ")
	tblIdent := pgx.Identifier{table}.Sanitize()
	sql := fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM jsonb_populate_record(NULL::%s, $1::jsonb)", tblIdent, colList, colList, tblIdent)

	f, err := os.Open(filePath)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), maxNDJSONLineBytes)
	var count int64
	batch := &pgx.Batch{}
	const batchLimit = 200
	flush := func() error {
		if batch.Len() == 0 {
			return nil
		}
		br := tx.SendBatch(ctx, batch)
		for i := 0; i < batch.Len(); i++ {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return err
			}
		}
		batch = &pgx.Batch{}
		return br.Close()
	}
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		if table == "ai_models" {
			normalized, err := normalizeLegacyAIModelRow(line)
			if err != nil {
				return 0, err
			}
			line = normalized
		}
		batch.Queue(sql, string(line))
		count++
		if batch.Len() >= batchLimit {
			if err := flush(); err != nil {
				return 0, err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	if err := flush(); err != nil {
		return 0, err
	}
	return count, nil
}

// normalizeLegacyAIModelRow 将旧版备份中的单值 model_type/is_default 转换为 model_types/default_for。
func normalizeLegacyAIModelRow(raw []byte) ([]byte, error) {
	var row map[string]any
	if err := json.Unmarshal(raw, &row); err != nil {
		return nil, err
	}
	if existing, ok := row["model_types"]; ok && existing != nil {
		if _, hasDefaultFor := row["default_for"]; !hasDefaultFor || row["default_for"] == nil {
			row["default_for"] = []string{}
			return json.Marshal(row)
		}
		return raw, nil
	}
	mt, _ := row["model_type"].(string)
	mt = strings.TrimSpace(mt)
	if mt == "" {
		mt = "chat"
	}
	isDefault, _ := row["is_default"].(bool)
	row["model_types"] = []string{mt}
	if isDefault {
		row["default_for"] = []string{mt}
	} else {
		row["default_for"] = []string{}
	}
	delete(row, "model_type")
	delete(row, "is_default")
	return json.Marshal(row)
}

func (s *Service) enqueueReindexAll(ctx context.Context) int {
	riverCli := s.rt.River()
	if riverCli == nil {
		return 0
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id FROM documents WHERE deleted_at IS NULL AND is_folder = false AND exclude_from_ai = false
	`)
	if err != nil {
		return 0
	}
	defer rows.Close()
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	queued := 0
	for _, id := range ids {
		if _, err := riverCli.Insert(ctx, ragworker.IndexDocArgs{DocumentID: id, Force: true}, nil); err == nil {
			queued++
		}
	}
	return queued
}

func (s *Service) nonGeneratedColumns(ctx context.Context, table string) ([]string, error) {
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT column_name
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = $1 AND is_generated = 'NEVER'
		ORDER BY ordinal_position
	`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := []string{}
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			return nil, err
		}
		cols = append(cols, col)
	}
	return cols, rows.Err()
}

func (s *Service) currentSchemaVersion(ctx context.Context) (int64, error) {
	var ver int64
	err := s.rt.Pool().QueryRow(ctx, `SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied = true`).Scan(&ver)
	return ver, err
}

func extractArchiveSafely(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	var total int64
	count := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("unsupported archive entry type: %v", hdr.Name)
		}
		count++
		if count > maxRestoreFiles {
			return fmt.Errorf("too many files in backup archive")
		}
		cleanPath, err := ValidateArchivePath(hdr.Name)
		if err != nil {
			return err
		}
		dst := filepath.Join(destDir, filepath.FromSlash(cleanPath))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		remaining := maxRestoreTotalSize - total
		if remaining <= 0 {
			_ = out.Close()
			return fmt.Errorf("backup archive exceeds max extracted size")
		}
		written, err := io.Copy(out, io.LimitReader(tr, remaining+1))
		_ = out.Close()
		if err != nil {
			return err
		}
		total += written
		if total > maxRestoreTotalSize {
			return fmt.Errorf("backup archive exceeds max extracted size")
		}
	}
}

func writeTarBytes(tw *tar.Writer, arcPath string, data []byte) error {
	hdr := &tar.Header{
		Name:    arcPath,
		Mode:    0o600,
		Size:    int64(len(data)),
		ModTime: time.Now().UTC(),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func safeName(s string) string {
	cleaned := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
	if cleaned == "" {
		return "item"
	}
	return cleaned
}
