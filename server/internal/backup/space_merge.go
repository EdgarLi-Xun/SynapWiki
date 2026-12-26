// 本文件实现备份归档清单预校验、NDJSON 读取、路径与资源引用重映射以及单空间备份包安全合并导入。
package backup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	ragworker "github.com/synapwiki/synapwiki/server/internal/rag/worker"
)

// 单空间合并导入所需的哨兵错误与正则匹配器。
var (
	// ErrNotSpaceBackup 表示归档包不是包含 spaces/documents 的单空间迁移包。
	ErrNotSpaceBackup = errors.New("archive is not a space backup")
	// reMergeAssetRef 匹配 Markdown 内容中的 /api/v1/assets/<UUID> 附件引用路径。
	reMergeAssetRef = regexp.MustCompile(`/api/v1/assets/([0-9a-fA-F-]{36})`)
	// reNonLtreeChars 匹配不属于 PostgreSQL ltree 标签合法字符（字母、数字、下划线）的连续字符。
	reNonLtreeChars = regexp.MustCompile(`[^a-zA-Z0-9_]+`)
)

// ManifestPreview 是恢复前不落库的清单预校验结果。
type ManifestPreview struct {
	// Format 归档格式标识，对应 manifest.json 中的 format 字段。
	Format string `json:"format"`
	// BackupType 备份类型，如 full、incremental 或 space；空值在预览时回退为 full。
	BackupType string `json:"backup_type"`
	// ScopeSpaceID 单空间备份对应的源空间 ID 字符串；全量备份为空且序列化时省略。
	ScopeSpaceID string `json:"scope_space_id,omitempty"`
	// SchemaVersion 归档生成时的数据库 schema 版本号。
	SchemaVersion int64 `json:"schema_version"`
	// ServerSchema 当前服务端数据库的 schema 版本号。
	ServerSchema int64 `json:"server_schema_version"`
	// AppVersion 归档生成时的应用版本号。
	AppVersion string `json:"app_version"`
	// CreatedAt 归档创建时间戳。
	CreatedAt time.Time `json:"created_at"`
	// IncludeVectors 是否包含向量索引数据。
	IncludeVectors bool `json:"include_vectors"`
	// IsEncrypted 原始归档文件是否经过加密。
	IsEncrypted bool `json:"is_encrypted"`
	// ChecksumsOK 清单中全部文件的 SHA-256 校验是否通过（仅在全部通过时返回 true）。
	ChecksumsOK bool `json:"checksums_ok"`
	// FileCount 归档清单登记并校验通过的文件总数。
	FileCount int `json:"file_count"`
	// AssetCount 归档中以 assets/ 开头的附件文件数量。
	AssetCount int `json:"asset_count"`
	// RowCounts 各业务表导出行数的统计映射，键为表名，值为行数。
	RowCounts map[string]int64 `json:"row_counts"`
}

// SpaceMergeSummary 描述单空间迁移包合并导入结果。
type SpaceMergeSummary struct {
	// SpaceID 导入后新创建的空间 UUID。
	SpaceID uuid.UUID `json:"space_id"`
	// SpaceSlug 导入后新空间的唯一 slug（原 slug 追加 6 位随机后缀）。
	SpaceSlug string `json:"space_slug"`
	// SpaceName 导入后新空间的显示名称（原名称追加“ (导入)”后缀）。
	SpaceName string `json:"space_name"`
	// DocumentsImported 成功导入的非文件夹文档数量。
	DocumentsImported int `json:"documents_imported"`
	// AssetsImported 成功写入记录并复制文件的附件数量。
	AssetsImported int `json:"assets_imported"`
	// RoadmapsImported 成功导入的路线图数量。
	RoadmapsImported int `json:"roadmaps_imported"`
	// ReindexQueued 已成功投递至 River 的强制重建索引任务数量。
	ReindexQueued int `json:"reindex_queued"`
}

// PreviewArchiveWithPassphrase 仅解包并校验 manifest 与逐文件 SHA-256，不写库也不还原附件。
func (s *Service) PreviewArchiveWithPassphrase(ctx context.Context, archivePath, passphrase string) (ManifestPreview, error) {
	// 检测归档文件是否加密；检测错误被忽略。
	encrypted, _ := IsEncryptedBackup(archivePath)
	// 若归档已加密则按口令解密到临时明文文件。
	plainPath, cleanupPlain, err := DecryptBackupFileIfNeeded(archivePath, passphrase)
	// 解密失败时直接返回错误。
	if err != nil {
		return ManifestPreview{}, err
	}
	// 如生成了临时解密文件，则在函数返回前删除。
	if cleanupPlain {
		defer os.Remove(plainPath)
	}

	// 创建用于解包和校验的临时目录。
	extractDir, err := os.MkdirTemp("", "sw-preview-*")
	// 临时目录创建失败时返回错误。
	if err != nil {
		return ManifestPreview{}, err
	}
	// 函数退出前清理整个临时解包目录。
	defer os.RemoveAll(extractDir)

	// 安全解包并校验 manifest.json 与全部登记文件的 SHA-256。
	manifest, fileSet, err := extractAndVerifyManifest(plainPath, extractDir)
	// 解包或校验失败时直接返回错误。
	if err != nil {
		return ManifestPreview{}, err
	}
	// 获取当前服务端数据库 schema 版本号。
	currentVer, _ := s.currentSchemaVersion(ctx)
	// 若服务端版本有效且归档 schema 版本更新，则拒绝不兼容的归档。
	if manifest.SchemaVersion > currentVer && currentVer > 0 {
		return ManifestPreview{}, fmt.Errorf("%w: backup schema %d newer than server %d", ErrInvalidArchive, manifest.SchemaVersion, currentVer)
	}
	// 统计归档中 assets/ 目录下的附件文件数量。
	assetCount := 0
	for p := range fileSet {
		// 路径前缀为 assets/ 时计为附件文件。
		if strings.HasPrefix(p, "assets/") {
			assetCount++
		}
	}
	// 读取清单中的备份类型；为空时按历史兼容回退为 full。
	bt := manifest.BackupType
	if bt == "" {
		bt = "full"
	}
	// 组装并返回预校验结果结构体。
	return ManifestPreview{
		Format:         manifest.Format,
		BackupType:     bt,
		ScopeSpaceID:   manifest.ScopeSpaceID,
		SchemaVersion:  manifest.SchemaVersion,
		ServerSchema:   currentVer,
		AppVersion:     manifest.AppVersion,
		CreatedAt:      manifest.CreatedAt,
		IncludeVectors: manifest.IncludeVectors,
		IsEncrypted:    encrypted,
		ChecksumsOK:    true,
		FileCount:      len(fileSet),
		AssetCount:     assetCount,
		RowCounts:      manifest.RowCounts,
	}, nil
}

// PreviewIfUninitialized 仅在 users 表为空（实例尚未初始化）时允许预校验恢复清单。
func (s *Service) PreviewIfUninitialized(ctx context.Context, archivePath, passphrase string) (ManifestPreview, error) {
	// 接收 users 表中的记录总数。
	var userCount int64
	// 查询当前实例是否已存在用户记录；查询出错时直接返回错误。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		return ManifestPreview{}, err
	}
	// 若已存在用户则视为已初始化，拒绝无鉴权预校验。
	if userCount > 0 {
		return ManifestPreview{}, ErrAlreadyInitialized
	}
	// 未初始化状态下委托通用预校验方法完成解包与校验。
	return s.PreviewArchiveWithPassphrase(ctx, archivePath, passphrase)
}

// extractAndVerifyManifest 安全解压归档至目标目录，解析 manifest.json，并校验格式及全部文件 SHA-256。
func extractAndVerifyManifest(plainPath, extractDir string) (Manifest, map[string]FileEntry, error) {
	// 安全解压归档文件至临时目录，防止路径穿越等风险。
	if err := extractArchiveSafely(plainPath, extractDir); err != nil {
		return Manifest{}, nil, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}
	// 读取解压根目录下的 manifest.json 文件内容。
	manifestBytes, err := os.ReadFile(filepath.Join(extractDir, "manifest.json"))
	// 缺少或无法读取 manifest.json 时返回包装后的 ErrInvalidArchive。
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("%w: missing manifest.json", ErrInvalidArchive)
	}
	// 接收反序列化后的清单结构。
	var manifest Manifest
	// 解析 manifest.json 内容；JSON 损坏时返回 ErrInvalidArchive。
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return Manifest{}, nil, fmt.Errorf("%w: bad manifest.json", ErrInvalidArchive)
	}
	// 校验归档格式标识是否与当前服务支持的 ManifestFormat 一致。
	if manifest.Format != ManifestFormat {
		return Manifest{}, nil, fmt.Errorf("%w: unexpected format %q", ErrInvalidArchive, manifest.Format)
	}
	// 构建以规范化相对路径为键的文件元数据映射表。
	fileSet := map[string]FileEntry{}
	// 逐个校验清单登记文件的路径安全性与 SHA-256 摘要。
	for _, fe := range manifest.Files {
		// 规范化并校验归档内部相对路径是否安全。
		cleanPath, err := ValidateArchivePath(fe.Path)
		// 路径非法时返回 ErrInvalidArchive。
		if err != nil {
			return Manifest{}, nil, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		// 将正斜杠相对路径转换为本地路径分隔符后拼接完整文件路径。
		full := filepath.Join(extractDir, filepath.FromSlash(cleanPath))
		// 计算实际解压文件的 SHA-256 并与清单声明值比对。
		if err := VerifyFileSHA256(full, fe.SHA256); err != nil {
			return Manifest{}, nil, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		// 记录校验通过的文件条目。
		fileSet[cleanPath] = fe
	}
	// 返回解析后的清单与通过校验的文件集合。
	return manifest, fileSet, nil
}

// readNDJSONMaps 读取换行分隔的 JSON（NDJSON）文件并逐行解码为通用键值映射切片。
func readNDJSONMaps(filePath string) ([]map[string]any, error) {
	// 打开指定 NDJSON 文件。
	f, err := os.Open(filePath)
	// 打开失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 确保函数返回前关闭文件句柄。
	defer f.Close()
	// 初始化解码结果切片。
	out := []map[string]any{}
	// 创建按行扫描器并扩大缓冲区上限至 maxNDJSONLineBytes 以容纳大文档行。
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), maxNDJSONLineBytes)
	// 逐行扫描并反序列化 JSON 对象。
	for scanner.Scan() {
		// 去除行首尾空白字符。
		line := bytes.TrimSpace(scanner.Bytes())
		// 跳过空行。
		if len(line) == 0 {
			continue
		}
		// 接收单行 JSON 对象。
		var m map[string]any
		// 反序列化单行 JSON；任一行格式错误则中止并返回错误。
		if err := json.Unmarshal(line, &m); err != nil {
			return nil, err
		}
		// 追加解码后的行对象到结果切片。
		out = append(out, m)
	}
	// 返回解码结果及扫描期间可能出现的读取错误。
	return out, scanner.Err()
}

// strField 从通用键值映射中安全读取字符串字段；键不存在、值为 nil 或非字符串时返回空串。
func strField(m map[string]any, key string) string {
	// 读取指定键对应的值与存在标志。
	v, ok := m[key]
	// 键缺失或值为 nil 时返回空字符串。
	if !ok || v == nil {
		return ""
	}
	// 尝试断言为 string 类型，失败时返回零值空串。
	s, _ := v.(string)
	return s
}

// rewriteAssetRefs 将 Markdown 文本中出现的旧附件 UUID 引用路径替换为重映射后的新 UUID。
func rewriteAssetRefs(md string, assetIDMap map[string]string) string {
	// 无映射关系时直接返回原文本以避免无效正则扫描。
	if len(assetIDMap) == 0 {
		return md
	}
	// 使用正则回调函数逐个替换 /api/v1/assets/<UUID> 引用。
	return reMergeAssetRef.ReplaceAllStringFunc(md, func(match string) string {
		// 截取前缀后的旧附件 UUID 字符串。
		oldID := match[len("/api/v1/assets/"):]
		// 按小写 UUID 在映射表中查找新 ID；命中则替换，未命中则保留原文。
		if newID, ok := assetIDMap[strings.ToLower(oldID)]; ok {
			return "/api/v1/assets/" + newID
		}
		return match
	})
}

// sanitizeImportLabel 将导入的单个树路径段清洗为合法的 PostgreSQL ltree 标签。
func sanitizeImportLabel(raw string) string {
	// 去除首尾空白并将非法字符序列统一替换为下划线。
	s := reNonLtreeChars.ReplaceAllString(strings.TrimSpace(raw), "_")
	// 去除清洗后首尾多余的下划线。
	s = strings.Trim(s, "_")
	// 结果为空时生成以 n_ 开头的 8 位随机 UUID 前缀作为兜底标签。
	if s == "" {
		return "n_" + uuid.NewString()[:8]
	}
	// ltree 标签建议/约束不以数字开头，若首字符为数字则添加 n_ 前缀。
	if s[0] >= '0' && s[0] <= '9' {
		s = "n_" + s
	}
	// 返回合法化后的标签字符串。
	return s
}

// remapTreePath 将点分隔的树路径逐段清洗为合法的 ltree 路径；docIDMap 参数当前未参与重映射，仅保留签名。
func remapTreePath(oldPath string, docIDMap map[string]string) string {
	// 去除首尾空白后按点号切分路径段。
	segs := strings.Split(strings.TrimSpace(oldPath), ".")
	// 预分配清洗后的路径段切片。
	out := make([]string, 0, len(segs))
	// 逐段跳过空串并执行标签清洗。
	for _, seg := range segs {
		if seg == "" {
			continue
		}
		out = append(out, sanitizeImportLabel(seg))
	}
	// 所有段均为空时生成一个兜底随机标签。
	if len(out) == 0 {
		return sanitizeImportLabel(uuid.NewString()[:8])
	}
	// 以点号重新拼接为完整的 ltree 路径。
	return strings.Join(out, ".")
}

// MergeSpaceFromArchive 将单空间备份包安全合并导入已有实例：
// 重映射空间/文档/附件/路线图 UUID，避免主键或 slug 冲突，归属人绑定当前操作管理员，并在事务提交后复制附件与触发重建索引。
func (s *Service) MergeSpaceFromArchive(ctx context.Context, actorID uuid.UUID, archivePath, passphrase string) (SpaceMergeSummary, error) {
	// 按需解密加密备份文件得到明文归档路径。
	plainPath, cleanupPlain, err := DecryptBackupFileIfNeeded(archivePath, passphrase)
	// 解密失败时直接返回错误。
	if err != nil {
		return SpaceMergeSummary{}, err
	}
	// 若创建了临时明文文件，则在函数返回时删除。
	if cleanupPlain {
		defer os.Remove(plainPath)
	}

	// 创建用于解包单空间归档的临时目录。
	extractDir, err := os.MkdirTemp("", "sw-merge-space-*")
	// 临时目录创建失败时返回错误。
	if err != nil {
		return SpaceMergeSummary{}, err
	}
	// 函数退出前清理临时解包目录。
	defer os.RemoveAll(extractDir)

	// 解包并校验归档清单及全部登记文件 SHA-256。
	manifest, fileSet, err := extractAndVerifyManifest(plainPath, extractDir)
	// 解包或校验失败时直接返回错误。
	if err != nil {
		return SpaceMergeSummary{}, err
	}
	// 获取服务端当前 schema 版本号并检查归档兼容性。
	currentVer, _ := s.currentSchemaVersion(ctx)
	if manifest.SchemaVersion > currentVer && currentVer > 0 {
		return SpaceMergeSummary{}, fmt.Errorf("%w: backup schema %d newer than server %d", ErrInvalidArchive, manifest.SchemaVersion, currentVer)
	}
	// 校验归档是否包含单空间导入必需的 spaces.ndjson。
	if _, hasSpaces := fileSet["data/spaces.ndjson"]; !hasSpaces {
		return SpaceMergeSummary{}, fmt.Errorf("%w: missing spaces.ndjson", ErrNotSpaceBackup)
	}
	// 读取空间元数据行。
	spaceRows, err := readNDJSONMaps(filepath.Join(extractDir, "data", "spaces.ndjson"))
	// 读取或解析失败时直接返回错误。
	if err != nil {
		return SpaceMergeSummary{}, err
	}
	// 单空间备份必须恰好包含一条空间记录。
	if len(spaceRows) != 1 {
		return SpaceMergeSummary{}, fmt.Errorf("%w: expected exactly 1 space, got %d", ErrNotSpaceBackup, len(spaceRows))
	}

	// 提取源空间记录及关键字段，空值使用默认回退值。
	srcSpace := spaceRows[0]
	oldSpaceID := strings.ToLower(strField(srcSpace, "id"))
	baseSlug := strField(srcSpace, "slug")
	if baseSlug == "" {
		baseSlug = "imported-space"
	}
	spaceName := strField(srcSpace, "name")
	if spaceName == "" {
		spaceName = baseSlug
	}
	spaceDesc := strField(srcSpace, "description")
	defaultView := strField(srcSpace, "default_view")
	if defaultView == "" {
		defaultView = "tech_doc"
	}
	// 序列化源空间 settings 字段为 JSON，缺失或序列化失败时回退空对象。
	settingsBytes := []byte("{}")
	if raw, ok := srcSpace["settings"]; ok && raw != nil {
		if b, mErr := json.Marshal(raw); mErr == nil {
			settingsBytes = b
		}
	}

	// 按文件存在情况依次读取文档、附件及路线图相关 NDJSON 数据。
	var docRows, attRows, rmRows, stageRows, nodeRows []map[string]any
	if _, ok := fileSet["data/documents.ndjson"]; ok {
		docRows, err = readNDJSONMaps(filepath.Join(extractDir, "data", "documents.ndjson"))
		if err != nil {
			return SpaceMergeSummary{}, err
		}
	}
	if _, ok := fileSet["data/attachments.ndjson"]; ok {
		attRows, err = readNDJSONMaps(filepath.Join(extractDir, "data", "attachments.ndjson"))
		if err != nil {
			return SpaceMergeSummary{}, err
		}
	}
	if _, ok := fileSet["data/roadmaps.ndjson"]; ok {
		rmRows, err = readNDJSONMaps(filepath.Join(extractDir, "data", "roadmaps.ndjson"))
		if err != nil {
			return SpaceMergeSummary{}, err
		}
	}
	if _, ok := fileSet["data/roadmap_stages.ndjson"]; ok {
		stageRows, err = readNDJSONMaps(filepath.Join(extractDir, "data", "roadmap_stages.ndjson"))
		if err != nil {
			return SpaceMergeSummary{}, err
		}
	}
	if _, ok := fileSet["data/roadmap_nodes.ndjson"]; ok {
		nodeRows, err = readNDJSONMaps(filepath.Join(extractDir, "data", "roadmap_nodes.ndjson"))
		if err != nil {
			return SpaceMergeSummary{}, err
		}
	}

	// 开启数据库事务确保空间、文档、附件元数据与路线图原子写入。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return SpaceMergeSummary{}, err
	}
	// 事务未显式提交时自动回滚。
	defer tx.Rollback(ctx)

	// 为导入空间分配新 UUID 与带 6 位前缀后缀的唯一 slug。
	newSpaceID := uuid.New()
	finalSlug := baseSlug + "-" + newSpaceID.String()[:6]
	// 插入新空间记录，固定为 team 类型和 internal 可见性，并追加“(导入)”标识。
	if _, err := tx.Exec(ctx, `
		INSERT INTO spaces (id, slug, name, description, space_type, visibility, owner_id, default_view, settings)
		VALUES ($1, $2, $3, $4, 'team', 'internal', $5, $6, $7::jsonb)
	`, newSpaceID, finalSlug, spaceName+" (导入)", spaceDesc, actorID, defaultView, string(settingsBytes)); err != nil {
		return SpaceMergeSummary{}, err
	}
	// 将当前操作管理员添加为新空间的 admin 成员。
	if _, err := tx.Exec(ctx, `
		INSERT INTO space_members (space_id, user_id, role) VALUES ($1, $2, 'admin')
	`, newSpaceID, actorID); err != nil {
		return SpaceMergeSummary{}, err
	}

	// 预分配附件新 UUID 并建立旧/新 ID 映射，便于后续重写 Markdown 资源引用。
	assetIDMap := map[string]string{}
	// pendingAsset 记录事务提交后需要从临时目录复制到正式附件目录的文件名对。
	type pendingAsset struct {
		// srcName 归档包 assets/ 目录下的原文件名。
		srcName string
		// dstName 正式附件目录下分配的新 UUID 文件名。
		dstName string
	}
	pendingAssets := []pendingAsset{}
	attNewUUIDs := make([]uuid.UUID, len(attRows))
	for i, a := range attRows {
		// 为每条附件记录生成新 UUID。
		newID := uuid.New()
		attNewUUIDs[i] = newID
		// 若源记录包含 ID 则登记小写旧 ID 到新 ID 的字符串映射。
		if old := strings.ToLower(strField(a, "id")); old != "" {
			assetIDMap[old] = newID.String()
		}
	}

	// 预分配文档新 UUID，后续按树深度拓扑顺序插入以保证 parent_id 外键有效。
	docIDMap := map[string]uuid.UUID{}
	docStrMap := map[string]string{}
	for _, d := range docRows {
		old := strings.ToLower(strField(d, "id"))
		nid := uuid.New()
		// 若源文档存在 ID，同时记录 UUID 与字符串形式的映射表。
		if old != "" {
			docIDMap[old] = nid
			docStrMap[old] = nid.String()
		}
	}

	// 记录已插入的源文档 ID 与待重建索引的非文件夹新文档 ID 列表。
	insertedDocs := map[string]bool{}
	importedDocIDs := []uuid.UUID{}
	// 复用新空间 UUID 前 6 位作为文档 slug 防冲突后缀。
	slugSuffix := "-" + newSpaceID.String()[:6]
	// 最多执行 len(docRows)+1 轮扫描，确保任意深度的父子文档按先父后子顺序插入。
	for pass := 0; pass <= len(docRows); pass++ {
		// 标记本轮是否有新文档被插入，用于检测环或无进展时提前结束。
		progressed := false
		for _, d := range docRows {
			oldID := strings.ToLower(strField(d, "id"))
			// 缺少源 ID 或已插入的文档直接跳过。
			if oldID == "" || insertedDocs[oldID] {
				continue
			}
			// 若存在父文档且父文档在本次导入集合内尚未插入，则延迟至下一轮处理。
			oldParent := strings.ToLower(strField(d, "parent_id"))
			if oldParent != "" {
				if _, parentExists := docIDMap[oldParent]; parentExists && !insertedDocs[oldParent] {
					continue
				}
			}
			// 解析重映射后的新父文档指针（父文档不在集合内时保持 nil 作为根级文档）。
			var parentPtr *uuid.UUID
			if pid, ok := docIDMap[oldParent]; ok {
				parentPtr = &pid
			}
			// 读取新文档 UUID 并填充标题、slug 与文档类型默认值。
			nid := docIDMap[oldID]
			title := strField(d, "title")
			if title == "" {
				title = "Untitled"
			}
			slug := strField(d, "slug")
			if slug == "" {
				slug = "doc-" + nid.String()[:8]
			} else {
				slug = slug + slugSuffix
			}
			docType := strField(d, "doc_type")
			if docType == "" {
				docType = "tech_doc"
			}
			// 读取文件夹标志与状态，空状态默认置为 draft。
			isFolder, _ := d["is_folder"].(bool)
			status := strField(d, "status")
			if status == "" {
				status = "draft"
			}
			if status == "published" {
				// 合并导入默认降级为草稿并清空公开可见性，避免误公开
				status = "draft"
			}
			// 重写正文中的附件引用路径并清洗 ltree 树路径。
			contentMd := rewriteAssetRefs(strField(d, "content_md"), assetIDMap)
			treePath := remapTreePath(strField(d, "tree_path"), docStrMap)
			// 解析 JSON 数字型的排序序号（默认为 0）。
			sortOrder := 0
			if so, ok := d["sort_order"].(float64); ok {
				sortOrder = int(so)
			}
			// 序列化 frontmatter JSONB，缺失或失败时回退空对象。
			fmBytes := []byte("{}")
			if raw, ok := d["frontmatter"]; ok && raw != nil {
				if b, mErr := json.Marshal(raw); mErr == nil {
					fmBytes = b
				}
			}
			// 提取字符串数组形式的标签列表。
			tags := []string{}
			if rawTags, ok := d["tags"].([]any); ok {
				for _, t := range rawTags {
					if ts, ok := t.(string); ok {
						tags = append(tags, ts)
					}
				}
			}
			// 插入文档记录，统一设为 internal 可见性与 pending 索引状态。
			if _, err := tx.Exec(ctx, `
				INSERT INTO documents (id, space_id, parent_id, tree_path, sort_order, slug, title, doc_type, is_folder, content_md, frontmatter, tags, status, visibility, owner_id, updated_by, index_status)
				VALUES ($1, $2, $3, $4::ltree, $5, $6, $7, $8, $9, $10, $11::jsonb, $12, $13, 'internal', $14, $14, 'pending')
			`, nid, newSpaceID, parentPtr, treePath, sortOrder, slug, title, docType, isFolder, contentMd, string(fmBytes), tags, status, actorID); err != nil {
				return SpaceMergeSummary{}, fmt.Errorf("merge document %s: %w", title, err)
			}
			// 标记源文档已插入，并将非文件夹文档计入待重建索引队列。
			insertedDocs[oldID] = true
			if !isFolder {
				importedDocIDs = append(importedDocIDs, nid)
			}
			progressed = true
		}
		// 若本轮无任何文档插入则跳出循环，避免空转。
		if !progressed {
			break
		}
	}

	// 写入附件记录（复制时使用新 UUID 文件名避免覆盖现有附件）。
	for i, a := range attRows {
		// 跳过归属其他空间的附件记录。
		if sp := strings.ToLower(strField(a, "space_id")); sp != "" && oldSpaceID != "" && sp != oldSpaceID {
			continue
		}
		// 仅取路径基名并拒绝空值或包含 .. 的危险路径。
		oldKey := path.Base(strField(a, "storage_key"))
		if oldKey == "" || strings.Contains(oldKey, "..") {
			continue
		}
		// 若归档文件集合中不存在对应物理文件则跳过。
		if _, ok := fileSet["assets/"+oldKey]; !ok {
			continue
		}
		// 保留原扩展名并生成新的随机 UUID 存储文件名。
		ext := filepath.Ext(oldKey)
		newKey := uuid.NewString() + ext
		// 映射附件关联的文档 UUID（找不到对应文档时保持 nil）。
		var docPtr *uuid.UUID
		if oldDoc := strings.ToLower(strField(a, "document_id")); oldDoc != "" {
			if nid, ok := docIDMap[oldDoc]; ok {
				docPtr = &nid
			}
		}
		// 解析文件字节大小、文件名与 MIME 类型，缺失时提供默认值。
		sizeBytes := int64(0)
		if sb, ok := a["size_bytes"].(float64); ok {
			sizeBytes = int64(sb)
		}
		filename := strField(a, "filename")
		if filename == "" {
			filename = oldKey
		}
		contentType := strField(a, "content_type")
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		// 将附件元数据插入数据库表。
		if _, err := tx.Exec(ctx, `
			INSERT INTO attachments (id, space_id, document_id, filename, content_type, size_bytes, storage_key, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`, attNewUUIDs[i], newSpaceID, docPtr, filename, contentType, sizeBytes, newKey, actorID); err != nil {
			return SpaceMergeSummary{}, fmt.Errorf("merge attachment %s: %w", filename, err)
		}
		// 登记待复制的源/目标附件文件名对，待事务提交后再执行文件拷贝。
		pendingAssets = append(pendingAssets, pendingAsset{srcName: oldKey, dstName: newKey})
	}

	// 写入路线图主记录并建立旧/新路线图 UUID 映射。
	rmIDMap := map[string]uuid.UUID{}
	for _, r := range rmRows {
		nid := uuid.New()
		if old := strings.ToLower(strField(r, "id")); old != "" {
			rmIDMap[old] = nid
		}
		// 读取路线图标题，为空时回退默认名称。
		title := strField(r, "title")
		if title == "" {
			title = "Imported Roadmap"
		}
		// 插入路线图记录并绑定新空间与操作管理员。
		if _, err := tx.Exec(ctx, `
			INSERT INTO roadmaps (id, space_id, title, description, created_by)
			VALUES ($1, $2, $3, $4, $5)
		`, nid, newSpaceID, title, strField(r, "description"), actorID); err != nil {
			return SpaceMergeSummary{}, err
		}
	}
	// 写入路线图阶段记录并建立旧/新阶段 UUID 映射。
	stageIDMap := map[string]uuid.UUID{}
	for _, st := range stageRows {
		// 仅导入所属路线图已映射的阶段记录。
		rmID, ok := rmIDMap[strings.ToLower(strField(st, "roadmap_id"))]
		if !ok {
			continue
		}
		nid := uuid.New()
		if old := strings.ToLower(strField(st, "id")); old != "" {
			stageIDMap[old] = nid
		}
		// 解析阶段排序值（默认为 0）。
		sortOrder := 0
		if so, ok := st["sort_order"].(float64); ok {
			sortOrder = int(so)
		}
		// 插入路线图阶段记录。
		if _, err := tx.Exec(ctx, `
			INSERT INTO roadmap_stages (id, roadmap_id, title, sort_order)
			VALUES ($1, $2, $3, $4)
		`, nid, rmID, strField(st, "title"), sortOrder); err != nil {
			return SpaceMergeSummary{}, err
		}
	}
	// 写入路线图节点记录并重映射关联阶段及文档 ID。
	for _, n := range nodeRows {
		// 仅导入所属路线图已映射的节点记录。
		rmID, ok := rmIDMap[strings.ToLower(strField(n, "roadmap_id"))]
		if !ok {
			continue
		}
		// 映射节点所属阶段指针（缺失时允许为 nil）。
		var stagePtr *uuid.UUID
		if sid, ok := stageIDMap[strings.ToLower(strField(n, "stage_id"))]; ok {
			stagePtr = &sid
		}
		// 读取节点难度字段，为空时默认置为 required。
		diff := strField(n, "difficulty")
		if diff == "" {
			diff = "required"
		}
		// 重映射节点关联的文档 ID 列表，仅保留本次成功映射的文档。
		linked := []uuid.UUID{}
		if rawLinks, ok := n["linked_doc_ids"].([]any); ok {
			for _, v := range rawLinks {
				if osID, ok := v.(string); ok {
					if ndID, exists := docIDMap[strings.ToLower(osID)]; exists {
						linked = append(linked, ndID)
					}
				}
			}
		}
		// 序列化外部资源列表 JSONB，缺失或失败时回退空数组。
		extBytes := []byte("[]")
		if raw, ok := n["external_resources"]; ok && raw != nil {
			if b, mErr := json.Marshal(raw); mErr == nil {
				extBytes = b
			}
		}
		// 插入新路线图节点记录。
		if _, err := tx.Exec(ctx, `
			INSERT INTO roadmap_nodes (id, roadmap_id, stage_id, title, difficulty, linked_doc_ids, external_resources)
			VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb)
		`, uuid.New(), rmID, stagePtr, strField(n, "title"), diff, linked, string(extBytes)); err != nil {
			return SpaceMergeSummary{}, err
		}
	}

	// 提交数据库事务，使导入的所有元数据生效。
	if err := tx.Commit(ctx); err != nil {
		return SpaceMergeSummary{}, err
	}

	// 事务提交后再将附件物理文件复制到正式附件目录（权限 0600），避免事务回滚留下孤儿文件。
	for _, pa := range pendingAssets {
		src := filepath.Join(extractDir, "assets", pa.srcName)
		dst := filepath.Join(s.assetsDir, pa.dstName)
		if err := copyFile(src, dst, 0o600); err != nil {
			return SpaceMergeSummary{}, err
		}
	}

	// 统计成功投递至 River 队列的强制重建索引任务数。
	queued := 0
	if riverCli := s.rt.River(); riverCli != nil {
		for _, id := range importedDocIDs {
			// 单条投递失败时静默跳过，不影响已完成的空间导入结果。
			if _, err := riverCli.Insert(ctx, ragworker.IndexDocArgs{DocumentID: id, Force: true}, nil); err == nil {
				queued++
			}
		}
	}

	// 返回本次单空间合并导入的汇总统计信息。
	return SpaceMergeSummary{
		SpaceID:           newSpaceID,
		SpaceSlug:         finalSlug,
		SpaceName:         spaceName + " (导入)",
		DocumentsImported: len(importedDocIDs),
		AssetsImported:    len(pendingAssets),
		RoadmapsImported:  len(rmIDMap),
		ReindexQueued:     queued,
	}, nil
}
