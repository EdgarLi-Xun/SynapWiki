// Package backup 实现 SynapWiki 备份归档的清单校验、加解密、调度、异地上传、恢复与 HTTP 接口。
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

// 备份清单格式与文件命名相关常量。
const (
	// ManifestFormat 标识备份清单的格式名称。
	ManifestFormat = "synapwiki-backup"
	// ManifestVersion 标识当前支持的备份清单版本号。
	ManifestVersion = 1
	// BackupFileSuffix 标识未加密备份归档文件的固定后缀。
	BackupFileSuffix = ".sw-backup.tar.gz"
)

// ExportTables 严格按外键依赖顺序列出可导出表（排除 river_job 等队列运行表）。
var ExportTables = []string{
	// 用户账号表。
	"users",
	// 系统全局设置表。
	"system_settings",
	// 知识空间表。
	"spaces",
	// 空间成员关系表。
	"space_members",
	// 用户邀请记录表。
	"user_invites",
	// API 访问令牌表。
	"api_tokens",
	// 文档分享链接表。
	"share_links",
	// 文档内容表。
	"documents",
	// 附件元数据表。
	"attachments",
	// 团队同步资产表。
	"team_sync_assets",
	// 团队同步关联关系表。
	"team_sync_links",
	// AI 模型配置表。
	"ai_models",
	// 学习路线图表。
	"roadmaps",
	// 学习路线图阶段表。
	"roadmap_stages",
	// 学习路线图节点表。
	"roadmap_nodes",
	// 路线图节点测验表。
	"roadmap_node_quizzes",
	// 路线图笔记表。
	"roadmap_notes",
	// 收件箱条目表。
	"inbox_items",
	// 路线图笔记同步记录表。
	"roadmap_note_syncs",
	// 用户节点学习进度表。
	"user_node_progress",
	// 学习打卡记录表。
	"learning_checkins",
	// 问答会话表。
	"qa_conversations",
	// 问答消息表。
	"qa_messages",
}

// FileEntry 记录归档包内每个文件的校验信息。
type FileEntry struct {
	// Path 为归档包内的相对路径（使用正斜杠分隔）。
	Path string `json:"path"`
	// Size 为文件字节大小。
	Size int64 `json:"size"`
	// SHA256 为文件内容的 SHA-256 十六进制摘要。
	SHA256 string `json:"sha256"`
}

// Manifest 描述 .sw-backup.tar.gz 的元信息、Schema 版本与文件摘要。
type Manifest struct {
	// Format 为清单格式标识，对应 ManifestFormat。
	Format string `json:"format"`
	// FormatVersion 为清单格式版本号，对应 ManifestVersion。
	FormatVersion int `json:"format_version"`
	// AppVersion 为生成该备份时的服务端应用版本。
	AppVersion string `json:"app_version"`
	// BackupType 为备份类型（可选，如全量、单空间或恢复前快照）。
	BackupType string `json:"backup_type,omitempty"`
	// ScopeSpaceID 为单空间备份的目标空间 ID；非单空间备份时为空。
	ScopeSpaceID string `json:"scope_space_id,omitempty"`
	// SchemaVersion 为备份时的数据库迁移 Schema 版本号。
	SchemaVersion int64 `json:"schema_version"`
	// IncludeVectors 表示备份是否包含向量数据。
	IncludeVectors bool `json:"include_vectors"`
	// ReadableMD 表示备份是否包含可读 Markdown 副本。
	ReadableMD bool `json:"include_readable_md"`
	// CreatedAt 为备份创建时间。
	CreatedAt time.Time `json:"created_at"`
	// RowCounts 记录各导出表的记录行数（键为表名，值为行数）。
	RowCounts map[string]int64 `json:"row_counts"`
	// Files 记录归档包内所有数据文件的大小与校验摘要。
	Files []FileEntry `json:"files"`
}

// ValidateArchivePath 拦截归档条目中的绝对路径、空路径与任何含 ".." 的路径穿越。
func ValidateArchivePath(raw string) (string, error) {
	// 将反斜杠统一归一化为正斜杠，避免跨平台路径绕过校验。
	normalized := strings.ReplaceAll(raw, `\`, "/")
	// 拒绝空路径及以斜杠开头的绝对路径。
	if normalized == "" || strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("invalid archive path: %q", raw)
	}
	// 拒绝包含 Windows 盘符前缀（如 C:）的路径。
	if len(normalized) >= 2 && normalized[1] == ':' {
		return "", fmt.Errorf("drive path rejected: %q", raw)
	}
	// 逐段检查路径组件，拦截任何 ".." 目录穿越段。
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path traversal rejected: %q", raw)
		}
	}
	// 规范化冗余斜杠与 "." 段。
	cleaned := path.Clean(normalized)
	// 二次校验清理后路径不为空、不为当前目录 "." 且不以 "/" 或 ".." 开头。
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "..") {
		return "", fmt.Errorf("invalid archive path: %q", raw)
	}
	// 返回通过安全校验的规范化相对路径。
	return cleaned, nil
}

// ValidateLocalBackupName 仅允许读取 DATA_DIR/backups 下的单层归档文件名。
func ValidateLocalBackupName(name string) (string, error) {
	// 去除首尾空白字符。
	trimmed := strings.TrimSpace(name)
	// 拒绝空文件名、含 ".." 穿越片段或包含路径分隔符的值。
	if trimmed == "" || strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, `/\`) {
		return "", fmt.Errorf("invalid local backup filename")
	}
	// 仅放行未加密备份后缀或追加了 .enc 的加密备份后缀。
	if !strings.HasSuffix(trimmed, BackupFileSuffix) && !strings.HasSuffix(trimmed, BackupFileSuffix+".enc") {
		return "", fmt.Errorf("backup file must end with %s", BackupFileSuffix)
	}
	// 返回校验通过的单层文件名。
	return trimmed, nil
}

// VerifyFileSHA256 计算并比对文件 SHA-256。
func VerifyFileSHA256(filePath, expectedHex string) error {
	// 打开待校验的目标文件。
	f, err := os.Open(filePath)
	if err != nil {
		// 文件打开失败时直接返回原始 IO 错误。
		return err
	}
	// 函数退出前关闭文件句柄。
	defer f.Close()
	// 创建 SHA-256 流式哈希器。
	h := sha256.New()
	// 流式读取文件内容并写入哈希器。
	if _, err := io.Copy(h, f); err != nil {
		// 读取过程中出错时返回错误。
		return err
	}
	// 将二进制摘要编码为十六进制字符串。
	actual := hex.EncodeToString(h.Sum(nil))
	// 忽略大小写与期望摘要比对（先去除期望值首尾空白）。
	if !strings.EqualFold(actual, strings.TrimSpace(expectedHex)) {
		// 摘要不一致时返回包含文件基名的校验失败错误。
		return fmt.Errorf("checksum mismatch for %s", path.Base(filePath))
	}
	// 校验通过返回 nil。
	return nil
}

// ComputeFileSHA256 计算文件 SHA-256 与字节大小。
func ComputeFileSHA256(filePath string) (string, int64, error) {
	// 打开待计算摘要的目标文件。
	f, err := os.Open(filePath)
	if err != nil {
		// 打开失败时返回零值与原始错误。
		return "", 0, err
	}
	// 函数退出前关闭文件句柄。
	defer f.Close()
	// 创建 SHA-256 流式哈希器。
	h := sha256.New()
	// 流式复制文件内容到哈希器，同时累计总字节数。
	n, err := io.Copy(h, f)
	if err != nil {
		// 读取失败时返回零值与原始错误。
		return "", 0, err
	}
	// 返回十六进制摘要、文件字节大小与 nil 错误。
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
