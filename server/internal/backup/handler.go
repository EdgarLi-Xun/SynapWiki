// 文件 handler.go 暴露管理员备份管理接口、初始化恢复接口及单空间迁移包导入接口。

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
	// svc 为备份核心业务服务实例。
	svc *Service
	// audit 为可选注入的操作审计日志服务。
	audit *audit.Service
}

// NewHandler 创建备份处理器。
func NewHandler(svc *Service) *Handler {
	// 封装备份服务并返回处理器指针。
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 保存审计服务引用，供后续请求处理记录审计事件。
	h.audit = svc
}

// List 返回备份历史列表（仅管理员）。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 从服务层查询全部备份记录。
	items, err := h.svc.List(r.Context())
	if err != nil {
		// 查询失败时记录带请求 ID 的错误日志并返回 500。
		slog.Error("list backups error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取备份记录失败")
		return
	}
	// 返回 200 及备份历史列表。
	httpx.Data(w, http.StatusOK, items)
}

// Create 触发异步全量、单空间或恢复前快照备份（仅管理员）。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 声明备份创建参数，允许请求体为空并使用默认值。
	var opts CreateOptions
	if r.Body != nil {
		// 宽松解析 JSON 请求体，解析失败时保持零值默认选项。
		_ = json.NewDecoder(r.Body).Decode(&opts)
	}
	// 校验并规范化备份类型参数（单空间备份必须提供 scope_space_id）。
	if _, _, err := normalizeBackupType(opts); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_BACKUP_TYPE", "备份类型参数无效（单空间备份必须指定 scope_space_id）")
		return
	}
	// 从请求上下文获取当前已鉴权的管理员用户。
	user, _ := middleware.UserFrom(r.Context())
	// 将异步备份任务写入队列并创建备份记录。
	rec, err := h.svc.Enqueue(r.Context(), user.ID, opts)
	if err != nil {
		// 入队失败时记录错误日志并返回 500。
		slog.Error("enqueue backup error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "BACKUP_FAILED", "创建备份任务失败")
		return
	}
	// 记录手动触发备份成功的审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.create",
		ResourceType: "backup",
		ResourceID:   rec.ID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "触发手动备份任务",
		Details:      map[string]any{"backup_type": rec.BackupType, "include_vectors": rec.IncludeVectors},
	})
	// 返回 202 Accepted 及新创建的备份任务记录。
	httpx.Data(w, http.StatusAccepted, rec)
}

// Download 下载指定已完成备份包（仅管理员）。
func (h *Handler) Download(w http.ResponseWriter, r *http.Request) {
	// 从路径参数解析备份记录 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 非法 UUID 返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "备份标识无效")
		return
	}
	// 校验记录状态并解析备份文件在本地磁盘的绝对路径与文件名。
	fullPath, name, err := h.svc.ResolveDownload(r.Context(), id)
	if err != nil {
		// 文件不存在或任务尚未完成时返回 404。
		if errors.Is(err, ErrNotFound) {
			httpx.Error(w, r, http.StatusNotFound, "BACKUP_NOT_FOUND", "备份文件不存在或尚未完成")
			return
		}
		// 其余错误记录日志并返回 500。
		slog.Error("download backup error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取备份文件失败")
		return
	}
	// 记录下载备份文件的审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.download",
		ResourceType: "backup",
		ResourceID:   id.String(),
		ResourceName: name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "下载备份文件 " + name,
	})
	// 设置 gzip 下载内容类型与附件文件名响应头。
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	// 将本地备份文件流式输出给客户端。
	http.ServeFile(w, r, fullPath)
}

// resolveArchiveFromRequest 从 multipart 上传或 JSON 指定的本地备份目录解析待处理归档路径与解密口令。
// 返回 cleanup=true 时表示生成了临时上传文件，调用方需在结束后清理。
func (h *Handler) resolveArchiveFromRequest(w http.ResponseWriter, r *http.Request) (archivePath, passphrase string, cleanup bool, ok bool) {
	// 读取请求 Content-Type 以区分上传模式与本地文件名模式。
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/") {
		// 限制上传请求体总大小，防止超大文件耗尽磁盘或内存。
		r.Body = http.MaxBytesReader(w, r.Body, maxRestoreTotalSize)
		// 解析 multipart 表单（内存缓冲上限 32 MiB，超出部分落盘）。
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "备份包上传解析失败或超过上限")
			return "", "", false, false
		}
		// 读取可选的解密口令表单字段。
		passphrase = r.FormValue("passphrase")
		// 提取字段名为 file 的上传备份文件。
		file, header, err := r.FormFile("file")
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "MISSING_FILE", "请上传 .sw-backup.tar.gz 或 .enc 备份文件")
			return "", "", false, false
		}
		// 函数返回前关闭上传文件流。
		defer file.Close()
		// 默认使用未加密归档后缀创建临时文件。
		suffix := BackupFileSuffix
		// 若上传文件名以 .enc 结尾（忽略大小写），则保留加密后缀。
		if header != nil && strings.HasSuffix(strings.ToLower(header.Filename), encSuffix) {
			suffix = BackupFileSuffix + encSuffix
		}
		// 在系统临时目录创建唯一临时文件用于承接上传流。
		tmp, err := os.CreateTemp("", "sw-upload-*"+suffix)
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法创建临时文件")
			return "", "", false, false
		}
		// 记录临时文件路径。
		archivePath = tmp.Name()
		// 将上传文件流完整复制到临时文件。
		if _, err := io.Copy(tmp, file); err != nil {
			// 写入失败时关闭并删除临时文件，返回 400。
			_ = tmp.Close()
			_ = os.Remove(archivePath)
			httpx.Error(w, r, http.StatusBadRequest, "UPLOAD_FAILED", "读取上传文件失败")
			return "", "", false, false
		}
		// 关闭临时文件以刷盘并释放句柄。
		_ = tmp.Close()
		// 返回临时路径、口令，并指示调用方清理临时文件。
		return archivePath, passphrase, true, true
	}
	// 非 multipart 请求按 JSON 方式读取本地备份文件名与可选解密口令。
	var in struct {
		// LocalPath 为 DATA_DIR/backups/ 目录下的单层归档文件名。
		LocalPath string `json:"local_path"`
		// Passphrase 为可选的加密备份解密口令。
		Passphrase string `json:"passphrase"`
	}
	// 解码 JSON 请求体。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return "", "", false, false
	}
	// 严格校验文件名，防止路径穿越并限定扩展名。
	name, err := ValidateLocalBackupName(in.LocalPath)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_PATH", "仅支持指定 DATA_DIR/backups/ 目录下的 .sw-backup.tar.gz(.enc) 文件名")
		return "", "", false, false
	}
	// 拼接服务器本地备份目录下的目标文件路径。
	archivePath = filepath.Join(h.svc.BackupDir(), name)
	// 校验文件在本地磁盘上存在。
	if _, err := os.Stat(archivePath); err != nil {
		httpx.Error(w, r, http.StatusNotFound, "BACKUP_NOT_FOUND", "服务器备份目录下未找到该文件")
		return "", "", false, false
	}
	// 返回本地路径与口令，cleanup=false 表示不删除原始备份文件。
	return archivePath, in.Passphrase, false, true
}

// writeArchiveErr 将预览、恢复或导入归档过程中的哨兵错误映射为对应的 HTTP 错误响应。
func writeArchiveErr(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	// 系统已初始化时返回 409 冲突。
	case errors.Is(err, ErrAlreadyInitialized):
		httpx.Error(w, r, http.StatusConflict, "ALREADY_INITIALIZED", "系统已初始化，恢复入口已锁定")
	// 加密归档缺少口令时返回 400。
	case errors.Is(err, ErrPassphraseRequired):
		httpx.Error(w, r, http.StatusBadRequest, "PASSPHRASE_REQUIRED", "该备份包已加密，请输入解密口令")
	// 口令错误或文件损坏导致解密失败时返回 400。
	case errors.Is(err, ErrDecryptFailed):
		httpx.Error(w, r, http.StatusBadRequest, "DECRYPT_FAILED", "备份包解密失败，请核对解密口令或文件完整性")
	// 归档并非单空间迁移包时返回 400。
	case errors.Is(err, ErrNotSpaceBackup):
		httpx.Error(w, r, http.StatusBadRequest, "NOT_SPACE_BACKUP", "该备份包不是有效的单空间迁移包")
	// 清单、版本或校验和不匹配时记录告警并返回 400。
	case errors.Is(err, ErrInvalidArchive):
		slog.Warn("invalid backup archive", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ARCHIVE", "备份包校验失败（清单、版本或 SHA-256 不匹配）")
	// 其余未知错误记录错误日志并返回 500。
	default:
		slog.Error(logMsg, "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "RESTORE_FAILED", "恢复或导入备份失败")
	}
}

// SetupRestorePreview 仅在未初始化状态开放，校验 manifest 与 SHA-256 并返回预览摘要（不落库）。
func (h *Handler) SetupRestorePreview(w http.ResponseWriter, r *http.Request) {
	// 解析归档路径与解密口令（校验失败已在内部写入响应）。
	archivePath, passphrase, cleanup, ok := h.resolveArchiveFromRequest(w, r)
	if !ok {
		return
	}
	// 若为上传生成的临时文件，则在返回前删除。
	if cleanup {
		defer os.Remove(archivePath)
	}
	// 仅在系统未初始化时校验归档并生成预览摘要。
	preview, err := h.svc.PreviewIfUninitialized(r.Context(), archivePath, passphrase)
	if err != nil {
		// 将领域错误映射为对应状态码与提示。
		writeArchiveErr(w, r, err, "preview backup error")
		return
	}
	// 返回 200 及备份预览摘要。
	httpx.Data(w, http.StatusOK, preview)
}

// SetupRestore 仅在未初始化状态（users 表为空）开放的备份包恢复接口。
// 支持 multipart 上传文件（字段名 file）或 JSON 指定 DATA_DIR/backups/ 内的文件名（local_path）。
func (h *Handler) SetupRestore(w http.ResponseWriter, r *http.Request) {
	// 解析归档路径与解密口令（校验失败已在内部写入响应）。
	archivePath, passphrase, cleanup, ok := h.resolveArchiveFromRequest(w, r)
	if !ok {
		return
	}
	// 若为上传生成的临时文件，则在返回前删除。
	if cleanup {
		defer os.Remove(archivePath)
	}
	// 执行初始化全量备份恢复（内部按需解密并校验）。
	summary, err := h.svc.RestoreFromArchiveWithPassphrase(r.Context(), archivePath, passphrase)
	if err != nil {
		// 恢复失败时记录失败审计事件并返回错误响应。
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
	// 恢复成功后记录成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.restore",
		ResourceType: "backup",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "完成初始化备份恢复",
	})
	// 返回 200 及恢复结果摘要。
	httpx.Data(w, http.StatusOK, summary)
}

// ImportSpaceBackup 允许管理员向已运行实例合并导入单空间迁移包（UUID 全部重映射）。
func (h *Handler) ImportSpaceBackup(w http.ResponseWriter, r *http.Request) {
	// 解析归档路径与解密口令（校验失败已在内部写入响应）。
	archivePath, passphrase, cleanup, ok := h.resolveArchiveFromRequest(w, r)
	if !ok {
		return
	}
	// 若为上传生成的临时文件，则在返回前删除。
	if cleanup {
		defer os.Remove(archivePath)
	}
	// 从请求上下文获取当前执行导入的管理员用户。
	user, _ := middleware.UserFrom(r.Context())
	// 合并导入单空间迁移包并重映射所有 UUID。
	summary, err := h.svc.MergeSpaceFromArchive(r.Context(), user.ID, archivePath, passphrase)
	if err != nil {
		// 导入失败时记录失败审计事件并返回错误响应。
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
	// 导入成功后记录成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "backup",
		Action:       "backup.import_space",
		ResourceType: "backup",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "合并导入单空间备份包",
	})
	// 返回 200 及导入结果摘要。
	httpx.Data(w, http.StatusOK, summary)
}
