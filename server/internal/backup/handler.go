package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
)

// Handler 暴露管理员备份接口与未初始化恢复接口。
type Handler struct {
	svc   *Service
	audit *audit.Service
}

// NewHandler 创建备份处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	h.audit = svc
}

// List 返回备份历史列表（仅管理员）。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.List(r.Context())
	if err != nil {
		slog.Error("list backups error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取备份记录失败")
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// Create 触发异步全量、单空间或恢复前快照备份（仅管理员）。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var opts CreateOptions
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&opts)
	}
	if _, _, err := normalizeBackupType(opts); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_BACKUP_TYPE", "备份类型参数无效（单空间备份必须指定 scope_space_id）")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	rec, err := h.svc.Enqueue(r.Context(), user.ID, opts)
	if err != nil {
		slog.Error("enqueue backup error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "BACKUP_FAILED", "创建备份任务失败")
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.create",
		ResourceType: "backup",
		ResourceID:   rec.ID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "触发手动备份任务",
		Details:      map[string]any{"backup_type": rec.BackupType, "include_vectors": rec.IncludeVectors},
	})
	httpx.Data(w, http.StatusAccepted, rec)
}

// Download 下载指定已完成备份包（仅管理员）。
func (h *Handler) Download(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "备份标识无效")
		return
	}
	fullPath, name, err := h.svc.ResolveDownload(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "BACKUP_NOT_FOUND", "备份文件不存在或尚未完成")
			return
		}
		slog.Error("download backup error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取备份文件失败")
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.download",
		ResourceType: "backup",
		ResourceID:   id.String(),
		ResourceName: name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "下载备份文件 " + name,
	})
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	http.ServeFile(w, r, fullPath)
}

func (h *Handler) resolveArchiveFromRequest(w http.ResponseWriter, r *http.Request) (archivePath, passphrase string, cleanup bool, ok bool) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/") {
		r.Body = http.MaxBytesReader(w, r.Body, maxRestoreTotalSize)
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "备份包上传解析失败或超过上限")
			return "", "", false, false
		}
		passphrase = r.FormValue("passphrase")
		file, header, err := r.FormFile("file")
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "MISSING_FILE", "请上传 .sw-backup.tar.gz 或 .enc 备份文件")
			return "", "", false, false
		}
		defer file.Close()
		suffix := BackupFileSuffix
		if header != nil && strings.HasSuffix(strings.ToLower(header.Filename), encSuffix) {
			suffix = BackupFileSuffix + encSuffix
		}
		tmp, err := os.CreateTemp("", "sw-upload-*"+suffix)
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法创建临时文件")
			return "", "", false, false
		}
		archivePath = tmp.Name()
		if _, err := io.Copy(tmp, file); err != nil {
			_ = tmp.Close()
			_ = os.Remove(archivePath)
			httpx.Error(w, r, http.StatusBadRequest, "UPLOAD_FAILED", "读取上传文件失败")
			return "", "", false, false
		}
		_ = tmp.Close()
		return archivePath, passphrase, true, true
	}
	var in struct {
		LocalPath  string `json:"local_path"`
		Passphrase string `json:"passphrase"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return "", "", false, false
	}
	name, err := ValidateLocalBackupName(in.LocalPath)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_PATH", "仅支持指定 DATA_DIR/backups/ 目录下的 .sw-backup.tar.gz(.enc) 文件名")
		return "", "", false, false
	}
	archivePath = filepath.Join(h.svc.BackupDir(), name)
	if _, err := os.Stat(archivePath); err != nil {
		httpx.Error(w, r, http.StatusNotFound, "BACKUP_NOT_FOUND", "服务器备份目录下未找到该文件")
		return "", "", false, false
	}
	return archivePath, in.Passphrase, false, true
}

func writeArchiveErr(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, ErrAlreadyInitialized):
		httpx.Error(w, r, http.StatusConflict, "ALREADY_INITIALIZED", "系统已初始化，恢复入口已锁定")
	case errors.Is(err, ErrPassphraseRequired):
		httpx.Error(w, r, http.StatusBadRequest, "PASSPHRASE_REQUIRED", "该备份包已加密，请输入解密口令")
	case errors.Is(err, ErrDecryptFailed):
		httpx.Error(w, r, http.StatusBadRequest, "DECRYPT_FAILED", "备份包解密失败，请核对解密口令或文件完整性")
	case errors.Is(err, ErrNotSpaceBackup):
		httpx.Error(w, r, http.StatusBadRequest, "NOT_SPACE_BACKUP", "该备份包不是有效的单空间迁移包")
	case errors.Is(err, ErrInvalidArchive):
		slog.Warn("invalid backup archive", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ARCHIVE", "备份包校验失败（清单、版本或 SHA-256 不匹配）")
	default:
		slog.Error(logMsg, "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "RESTORE_FAILED", "恢复或导入备份失败")
	}
}

// SetupRestorePreview 仅在未初始化状态开放，校验 manifest 与 SHA-256 并返回预览摘要（不落库）。
func (h *Handler) SetupRestorePreview(w http.ResponseWriter, r *http.Request) {
	archivePath, passphrase, cleanup, ok := h.resolveArchiveFromRequest(w, r)
	if !ok {
		return
	}
	if cleanup {
		defer os.Remove(archivePath)
	}
	preview, err := h.svc.PreviewIfUninitialized(r.Context(), archivePath, passphrase)
	if err != nil {
		writeArchiveErr(w, r, err, "preview backup error")
		return
	}
	httpx.Data(w, http.StatusOK, preview)
}

// SetupRestore 仅在未初始化状态（users 表为空）开放的备份包恢复接口。
// 支持 multipart 上传文件（字段名 file）或 JSON 指定 DATA_DIR/backups/ 内的文件名（local_path）。
func (h *Handler) SetupRestore(w http.ResponseWriter, r *http.Request) {
	archivePath, passphrase, cleanup, ok := h.resolveArchiveFromRequest(w, r)
	if !ok {
		return
	}
	if cleanup {
		defer os.Remove(archivePath)
	}
	summary, err := h.svc.RestoreFromArchiveWithPassphrase(r.Context(), archivePath, passphrase)
	if err != nil {
		h.audit.RecordFromRequest(r, audit.Entry{
			Category:     "backup",
			Action:       "backup.restore",
			ResourceType: "backup",
			Outcome:      audit.OutcomeFailure,
			Summary:      "初始化备份恢复失败",
		})
		writeArchiveErr(w, r, err, "restore backup error")
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.restore",
		ResourceType: "backup",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "完成初始化备份恢复",
	})
	httpx.Data(w, http.StatusOK, summary)
}

// ImportSpaceBackup 允许管理员向已运行实例合并导入单空间迁移包（UUID 全部重映射）。
func (h *Handler) ImportSpaceBackup(w http.ResponseWriter, r *http.Request) {
	archivePath, passphrase, cleanup, ok := h.resolveArchiveFromRequest(w, r)
	if !ok {
		return
	}
	if cleanup {
		defer os.Remove(archivePath)
	}
	user, _ := middleware.UserFrom(r.Context())
	summary, err := h.svc.MergeSpaceFromArchive(r.Context(), user.ID, archivePath, passphrase)
	if err != nil {
		h.audit.RecordFromRequest(r, audit.Entry{
			Category:     "backup",
			Action:       "backup.import_space",
			ResourceType: "backup",
			Outcome:      audit.OutcomeFailure,
			Summary:      "导入单空间备份包失败",
		})
		writeArchiveErr(w, r, err, "import space backup error")
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.import_space",
		ResourceType: "backup",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "合并导入单空间备份包",
	})
	httpx.Data(w, http.StatusOK, summary)
}
