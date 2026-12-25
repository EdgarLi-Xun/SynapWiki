package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"
)

const (
	ManifestFormat   = "synapwiki-backup"
	ManifestVersion  = 1
	BackupFileSuffix = ".sw-backup.tar.gz"
)

// ExportTables 严格按外键依赖顺序列出可导出表（排除 river_job 等队列运行表）。
var ExportTables = []string{
	"users",
	"system_settings",
	"spaces",
	"space_members",
	"user_invites",
	"api_tokens",
	"share_links",
	"documents",
	"attachments",
	"team_sync_assets",
	"team_sync_links",
	"ai_models",
	"roadmaps",
	"roadmap_stages",
	"roadmap_nodes",
	"roadmap_node_quizzes",
	"roadmap_notes",
	"inbox_items",
	"roadmap_note_syncs",
	"user_node_progress",
	"learning_checkins",
	"qa_conversations",
	"qa_messages",
}

// FileEntry 记录归档包内每个文件的校验信息。
type FileEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest 描述 .sw-backup.tar.gz 的元信息、Schema 版本与文件摘要。
type Manifest struct {
	Format         string           `json:"format"`
	FormatVersion  int              `json:"format_version"`
	AppVersion     string           `json:"app_version"`
	BackupType     string           `json:"backup_type,omitempty"`
	ScopeSpaceID   string           `json:"scope_space_id,omitempty"`
	SchemaVersion  int64            `json:"schema_version"`
	IncludeVectors bool             `json:"include_vectors"`
	ReadableMD     bool             `json:"include_readable_md"`
	CreatedAt      time.Time        `json:"created_at"`
	RowCounts      map[string]int64 `json:"row_counts"`
	Files          []FileEntry      `json:"files"`
}

// ValidateArchivePath 拦截归档条目中的绝对路径、空路径与任何含 ".." 的路径穿越。
func ValidateArchivePath(raw string) (string, error) {
	normalized := strings.ReplaceAll(raw, `\`, "/")
	if normalized == "" || strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("invalid archive path: %q", raw)
	}
	if len(normalized) >= 2 && normalized[1] == ':' {
		return "", fmt.Errorf("drive path rejected: %q", raw)
	}
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path traversal rejected: %q", raw)
		}
	}
	cleaned := path.Clean(normalized)
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "..") {
		return "", fmt.Errorf("invalid archive path: %q", raw)
	}
	return cleaned, nil
}

// ValidateLocalBackupName 仅允许读取 DATA_DIR/backups 下的单层归档文件名。
func ValidateLocalBackupName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, `/\`) {
		return "", fmt.Errorf("invalid local backup filename")
	}
	if !strings.HasSuffix(trimmed, BackupFileSuffix) && !strings.HasSuffix(trimmed, BackupFileSuffix+".enc") {
		return "", fmt.Errorf("backup file must end with %s", BackupFileSuffix)
	}
	return trimmed, nil
}

// VerifyFileSHA256 计算并比对文件 SHA-256。
func VerifyFileSHA256(filePath, expectedHex string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actual, strings.TrimSpace(expectedHex)) {
		return fmt.Errorf("checksum mismatch for %s", path.Base(filePath))
	}
	return nil
}

// ComputeFileSHA256 计算文件 SHA-256 与字节大小。
func ComputeFileSHA256(filePath string) (string, int64, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
