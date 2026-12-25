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

var (
	// ErrNotSpaceBackup 表示归档包不是包含 spaces/documents 的单空间迁移包。
	ErrNotSpaceBackup = errors.New("archive is not a space backup")
	reMergeAssetRef   = regexp.MustCompile(`/api/v1/assets/([0-9a-fA-F-]{36})`)
	reNonLtreeChars   = regexp.MustCompile(`[^a-zA-Z0-9_]+`)
)

// ManifestPreview 是恢复前不落库的清单预校验结果。
type ManifestPreview struct {
	Format         string           `json:"format"`
	BackupType     string           `json:"backup_type"`
	ScopeSpaceID   string           `json:"scope_space_id,omitempty"`
	SchemaVersion  int64            `json:"schema_version"`
	ServerSchema   int64            `json:"server_schema_version"`
	AppVersion     string           `json:"app_version"`
	CreatedAt      time.Time        `json:"created_at"`
	IncludeVectors bool             `json:"include_vectors"`
	IsEncrypted    bool             `json:"is_encrypted"`
	ChecksumsOK    bool             `json:"checksums_ok"`
	FileCount      int              `json:"file_count"`
	AssetCount     int              `json:"asset_count"`
	RowCounts      map[string]int64 `json:"row_counts"`
}

// SpaceMergeSummary 描述单空间迁移包合并导入结果。
type SpaceMergeSummary struct {
	SpaceID           uuid.UUID `json:"space_id"`
	SpaceSlug         string    `json:"space_slug"`
	SpaceName         string    `json:"space_name"`
	DocumentsImported int       `json:"documents_imported"`
	AssetsImported    int       `json:"assets_imported"`
	RoadmapsImported  int       `json:"roadmaps_imported"`
	ReindexQueued     int       `json:"reindex_queued"`
}

// PreviewArchiveWithPassphrase 仅解包并校验 manifest 与 SHA-256，不写库不还原附件。
func (s *Service) PreviewArchiveWithPassphrase(ctx context.Context, archivePath, passphrase string) (ManifestPreview, error) {
	encrypted, _ := IsEncryptedBackup(archivePath)
	plainPath, cleanupPlain, err := DecryptBackupFileIfNeeded(archivePath, passphrase)
	if err != nil {
		return ManifestPreview{}, err
	}
	if cleanupPlain {
		defer os.Remove(plainPath)
	}

	extractDir, err := os.MkdirTemp("", "sw-preview-*")
	if err != nil {
		return ManifestPreview{}, err
	}
	defer os.RemoveAll(extractDir)

	manifest, fileSet, err := extractAndVerifyManifest(plainPath, extractDir)
	if err != nil {
		return ManifestPreview{}, err
	}
	currentVer, _ := s.currentSchemaVersion(ctx)
	if manifest.SchemaVersion > currentVer && currentVer > 0 {
		return ManifestPreview{}, fmt.Errorf("%w: backup schema %d newer than server %d", ErrInvalidArchive, manifest.SchemaVersion, currentVer)
	}
	assetCount := 0
	for p := range fileSet {
		if strings.HasPrefix(p, "assets/") {
			assetCount++
		}
	}
	bt := manifest.BackupType
	if bt == "" {
		bt = "full"
	}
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

// PreviewIfUninitialized 仅在 users 表为空时允许预校验恢复清单。
func (s *Service) PreviewIfUninitialized(ctx context.Context, archivePath, passphrase string) (ManifestPreview, error) {
	var userCount int64
	if err := s.rt.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		return ManifestPreview{}, err
	}
	if userCount > 0 {
		return ManifestPreview{}, ErrAlreadyInitialized
	}
	return s.PreviewArchiveWithPassphrase(ctx, archivePath, passphrase)
}

func extractAndVerifyManifest(plainPath, extractDir string) (Manifest, map[string]FileEntry, error) {
	if err := extractArchiveSafely(plainPath, extractDir); err != nil {
		return Manifest{}, nil, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(extractDir, "manifest.json"))
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("%w: missing manifest.json", ErrInvalidArchive)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return Manifest{}, nil, fmt.Errorf("%w: bad manifest.json", ErrInvalidArchive)
	}
	if manifest.Format != ManifestFormat {
		return Manifest{}, nil, fmt.Errorf("%w: unexpected format %q", ErrInvalidArchive, manifest.Format)
	}
	fileSet := map[string]FileEntry{}
	for _, fe := range manifest.Files {
		cleanPath, err := ValidateArchivePath(fe.Path)
		if err != nil {
			return Manifest{}, nil, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		full := filepath.Join(extractDir, filepath.FromSlash(cleanPath))
		if err := VerifyFileSHA256(full, fe.SHA256); err != nil {
			return Manifest{}, nil, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		fileSet[cleanPath] = fe
	}
	return manifest, fileSet, nil
}

func readNDJSONMaps(filePath string) ([]map[string]any, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := []map[string]any{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), maxNDJSONLineBytes)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(line, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, scanner.Err()
}

func strField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, _ := v.(string)
	return s
}

func rewriteAssetRefs(md string, assetIDMap map[string]string) string {
	if len(assetIDMap) == 0 {
		return md
	}
	return reMergeAssetRef.ReplaceAllStringFunc(md, func(match string) string {
		oldID := match[len("/api/v1/assets/"):]
		if newID, ok := assetIDMap[strings.ToLower(oldID)]; ok {
			return "/api/v1/assets/" + newID
		}
		return match
	})
}

func sanitizeImportLabel(raw string) string {
	s := reNonLtreeChars.ReplaceAllString(strings.TrimSpace(raw), "_")
	s = strings.Trim(s, "_")
	if s == "" {
		return "n_" + uuid.NewString()[:8]
	}
	if s[0] >= '0' && s[0] <= '9' {
		s = "n_" + s
	}
	return s
}

func remapTreePath(oldPath string, docIDMap map[string]string) string {
	segs := strings.Split(strings.TrimSpace(oldPath), ".")
	out := make([]string, 0, len(segs))
	for _, seg := range segs {
		if seg == "" {
			continue
		}
		out = append(out, sanitizeImportLabel(seg))
	}
	if len(out) == 0 {
		return sanitizeImportLabel(uuid.NewString()[:8])
	}
	return strings.Join(out, ".")
}

// MergeSpaceFromArchive 将单空间备份包安全合并导入已有实例：
// 重映射空间/文档/附件/路线图 UUID，避免主键或 slug 冲突，归属人绑定当前操作管理员。
func (s *Service) MergeSpaceFromArchive(ctx context.Context, actorID uuid.UUID, archivePath, passphrase string) (SpaceMergeSummary, error) {
	plainPath, cleanupPlain, err := DecryptBackupFileIfNeeded(archivePath, passphrase)
	if err != nil {
		return SpaceMergeSummary{}, err
	}
	if cleanupPlain {
		defer os.Remove(plainPath)
	}

	extractDir, err := os.MkdirTemp("", "sw-merge-space-*")
	if err != nil {
		return SpaceMergeSummary{}, err
	}
	defer os.RemoveAll(extractDir)

	manifest, fileSet, err := extractAndVerifyManifest(plainPath, extractDir)
	if err != nil {
		return SpaceMergeSummary{}, err
	}
	currentVer, _ := s.currentSchemaVersion(ctx)
	if manifest.SchemaVersion > currentVer && currentVer > 0 {
		return SpaceMergeSummary{}, fmt.Errorf("%w: backup schema %d newer than server %d", ErrInvalidArchive, manifest.SchemaVersion, currentVer)
	}
	if _, hasSpaces := fileSet["data/spaces.ndjson"]; !hasSpaces {
		return SpaceMergeSummary{}, fmt.Errorf("%w: missing spaces.ndjson", ErrNotSpaceBackup)
	}
	spaceRows, err := readNDJSONMaps(filepath.Join(extractDir, "data", "spaces.ndjson"))
	if err != nil {
		return SpaceMergeSummary{}, err
	}
	if len(spaceRows) != 1 {
		return SpaceMergeSummary{}, fmt.Errorf("%w: expected exactly 1 space, got %d", ErrNotSpaceBackup, len(spaceRows))
	}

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
	settingsBytes := []byte("{}")
	if raw, ok := srcSpace["settings"]; ok && raw != nil {
		if b, mErr := json.Marshal(raw); mErr == nil {
			settingsBytes = b
		}
	}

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

	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return SpaceMergeSummary{}, err
	}
	defer tx.Rollback(ctx)

	newSpaceID := uuid.New()
	finalSlug := baseSlug + "-" + newSpaceID.String()[:6]
	if _, err := tx.Exec(ctx, `
		INSERT INTO spaces (id, slug, name, description, space_type, visibility, owner_id, default_view, settings)
		VALUES ($1, $2, $3, $4, 'team', 'internal', $5, $6, $7::jsonb)
	`, newSpaceID, finalSlug, spaceName+" (导入)", spaceDesc, actorID, defaultView, string(settingsBytes)); err != nil {
		return SpaceMergeSummary{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO space_members (space_id, user_id, role) VALUES ($1, $2, 'admin')
	`, newSpaceID, actorID); err != nil {
		return SpaceMergeSummary{}, err
	}

	// 预分配附件新 UUID 并映射资产路径
	assetIDMap := map[string]string{}
	type pendingAsset struct {
		srcName string
		dstName string
	}
	pendingAssets := []pendingAsset{}
	attNewUUIDs := make([]uuid.UUID, len(attRows))
	for i, a := range attRows {
		newID := uuid.New()
		attNewUUIDs[i] = newID
		if old := strings.ToLower(strField(a, "id")); old != "" {
			assetIDMap[old] = newID.String()
		}
	}

	// 预分配文档新 UUID，按树深度顺序插入以保证 parent_id 外键有效
	docIDMap := map[string]uuid.UUID{}
	docStrMap := map[string]string{}
	for _, d := range docRows {
		old := strings.ToLower(strField(d, "id"))
		nid := uuid.New()
		if old != "" {
			docIDMap[old] = nid
			docStrMap[old] = nid.String()
		}
	}

	insertedDocs := map[string]bool{}
	importedDocIDs := []uuid.UUID{}
	slugSuffix := "-" + newSpaceID.String()[:6]
	for pass := 0; pass <= len(docRows); pass++ {
		progressed := false
		for _, d := range docRows {
			oldID := strings.ToLower(strField(d, "id"))
			if oldID == "" || insertedDocs[oldID] {
				continue
			}
			oldParent := strings.ToLower(strField(d, "parent_id"))
			if oldParent != "" {
				if _, parentExists := docIDMap[oldParent]; parentExists && !insertedDocs[oldParent] {
					continue
				}
			}
			var parentPtr *uuid.UUID
			if pid, ok := docIDMap[oldParent]; ok {
				parentPtr = &pid
			}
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
			isFolder, _ := d["is_folder"].(bool)
			status := strField(d, "status")
			if status == "" {
				status = "draft"
			}
			if status == "published" {
				// 合并导入默认降级为草稿并清空公开可见性，避免误公开
				status = "draft"
			}
			contentMd := rewriteAssetRefs(strField(d, "content_md"), assetIDMap)
			treePath := remapTreePath(strField(d, "tree_path"), docStrMap)
			sortOrder := 0
			if so, ok := d["sort_order"].(float64); ok {
				sortOrder = int(so)
			}
			fmBytes := []byte("{}")
			if raw, ok := d["frontmatter"]; ok && raw != nil {
				if b, mErr := json.Marshal(raw); mErr == nil {
					fmBytes = b
				}
			}
			tags := []string{}
			if rawTags, ok := d["tags"].([]any); ok {
				for _, t := range rawTags {
					if ts, ok := t.(string); ok {
						tags = append(tags, ts)
					}
				}
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO documents (id, space_id, parent_id, tree_path, sort_order, slug, title, doc_type, is_folder, content_md, frontmatter, tags, status, visibility, owner_id, updated_by, index_status)
				VALUES ($1, $2, $3, $4::ltree, $5, $6, $7, $8, $9, $10, $11::jsonb, $12, $13, 'internal', $14, $14, 'pending')
			`, nid, newSpaceID, parentPtr, treePath, sortOrder, slug, title, docType, isFolder, contentMd, string(fmBytes), tags, status, actorID); err != nil {
				return SpaceMergeSummary{}, fmt.Errorf("merge document %s: %w", title, err)
			}
			insertedDocs[oldID] = true
			if !isFolder {
				importedDocIDs = append(importedDocIDs, nid)
			}
			progressed = true
		}
		if !progressed {
			break
		}
	}

	// 写入附件记录（复制使用新 UUID 文件名避免覆盖现有附件）
	for i, a := range attRows {
		if sp := strings.ToLower(strField(a, "space_id")); sp != "" && oldSpaceID != "" && sp != oldSpaceID {
			continue
		}
		oldKey := path.Base(strField(a, "storage_key"))
		if oldKey == "" || strings.Contains(oldKey, "..") {
			continue
		}
		if _, ok := fileSet["assets/"+oldKey]; !ok {
			continue
		}
		ext := filepath.Ext(oldKey)
		newKey := uuid.NewString() + ext
		var docPtr *uuid.UUID
		if oldDoc := strings.ToLower(strField(a, "document_id")); oldDoc != "" {
			if nid, ok := docIDMap[oldDoc]; ok {
				docPtr = &nid
			}
		}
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
		if _, err := tx.Exec(ctx, `
			INSERT INTO attachments (id, space_id, document_id, filename, content_type, size_bytes, storage_key, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`, attNewUUIDs[i], newSpaceID, docPtr, filename, contentType, sizeBytes, newKey, actorID); err != nil {
			return SpaceMergeSummary{}, fmt.Errorf("merge attachment %s: %w", filename, err)
		}
		pendingAssets = append(pendingAssets, pendingAsset{srcName: oldKey, dstName: newKey})
	}

	// 写入路线图、阶段与节点
	rmIDMap := map[string]uuid.UUID{}
	for _, r := range rmRows {
		nid := uuid.New()
		if old := strings.ToLower(strField(r, "id")); old != "" {
			rmIDMap[old] = nid
		}
		title := strField(r, "title")
		if title == "" {
			title = "Imported Roadmap"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO roadmaps (id, space_id, title, description, created_by)
			VALUES ($1, $2, $3, $4, $5)
		`, nid, newSpaceID, title, strField(r, "description"), actorID); err != nil {
			return SpaceMergeSummary{}, err
		}
	}
	stageIDMap := map[string]uuid.UUID{}
	for _, st := range stageRows {
		rmID, ok := rmIDMap[strings.ToLower(strField(st, "roadmap_id"))]
		if !ok {
			continue
		}
		nid := uuid.New()
		if old := strings.ToLower(strField(st, "id")); old != "" {
			stageIDMap[old] = nid
		}
		sortOrder := 0
		if so, ok := st["sort_order"].(float64); ok {
			sortOrder = int(so)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO roadmap_stages (id, roadmap_id, title, sort_order)
			VALUES ($1, $2, $3, $4)
		`, nid, rmID, strField(st, "title"), sortOrder); err != nil {
			return SpaceMergeSummary{}, err
		}
	}
	for _, n := range nodeRows {
		rmID, ok := rmIDMap[strings.ToLower(strField(n, "roadmap_id"))]
		if !ok {
			continue
		}
		var stagePtr *uuid.UUID
		if sid, ok := stageIDMap[strings.ToLower(strField(n, "stage_id"))]; ok {
			stagePtr = &sid
		}
		diff := strField(n, "difficulty")
		if diff == "" {
			diff = "required"
		}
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
		extBytes := []byte("[]")
		if raw, ok := n["external_resources"]; ok && raw != nil {
			if b, mErr := json.Marshal(raw); mErr == nil {
				extBytes = b
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO roadmap_nodes (id, roadmap_id, stage_id, title, difficulty, linked_doc_ids, external_resources)
			VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb)
		`, uuid.New(), rmID, stagePtr, strField(n, "title"), diff, linked, string(extBytes)); err != nil {
			return SpaceMergeSummary{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return SpaceMergeSummary{}, err
	}

	for _, pa := range pendingAssets {
		src := filepath.Join(extractDir, "assets", pa.srcName)
		dst := filepath.Join(s.assetsDir, pa.dstName)
		if err := copyFile(src, dst, 0o600); err != nil {
			return SpaceMergeSummary{}, err
		}
	}

	queued := 0
	if riverCli := s.rt.River(); riverCli != nil {
		for _, id := range importedDocIDs {
			if _, err := riverCli.Insert(ctx, ragworker.IndexDocArgs{DocumentID: id, Force: true}, nil); err == nil {
				queued++
			}
		}
	}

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
