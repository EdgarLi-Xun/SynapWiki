package teamsync

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

var reAssetURL = regexp.MustCompile(`/api/v1/assets/([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`)

// ExtractAssetIDs 从 Markdown 正文中按首次出现顺序提取去重后的站内附件 UUID。
func ExtractAssetIDs(md string) []uuid.UUID {
	matches := reAssetURL.FindAllStringSubmatch(md, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[uuid.UUID]bool, len(matches))
	out := make([]uuid.UUID, 0, len(matches))
	for _, m := range matches {
		id, err := uuid.Parse(m[1])
		if err != nil || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// RewriteAssetURLs 按附件映射替换 Markdown 中的 /api/v1/assets/{id} 链接。
func RewriteAssetURLs(md string, mapping map[uuid.UUID]uuid.UUID) string {
	if len(mapping) == 0 || !strings.Contains(md, "/api/v1/assets/") {
		return md
	}
	return reAssetURL.ReplaceAllStringFunc(md, func(raw string) string {
		m := reAssetURL.FindStringSubmatch(raw)
		if len(m) < 2 {
			return raw
		}
		id, err := uuid.Parse(m[1])
		if err != nil {
			return raw
		}
		mapped, ok := mapping[id]
		if !ok {
			return raw
		}
		return "/api/v1/assets/" + mapped.String()
	})
}

// AssetCopier 负责跨空间同步时复制附件物理文件并改写 Markdown 引用链接。
type AssetCopier struct {
	rt     *runtime.Runtime
	spaces *space.Service
	store  storage.Store
}

// NewAssetCopier 创建跨空间附件复制器。
func NewAssetCopier(rt *runtime.Runtime, spaces *space.Service, store storage.Store) *AssetCopier {
	return &AssetCopier{rt: rt, spaces: spaces, store: store}
}

// CloneMarkdownAssets 扫描 Markdown 中的站内附件引用，将源附件复制到目标空间并重写 URL。
// 若已有 team_sync_assets 映射且目标附件仍存在，则直接复用以避免产生冗余文件。
func (c *AssetCopier) CloneMarkdownAssets(ctx context.Context, actor space.Actor, targetSpaceID uuid.UUID, md string) (string, int, []string, error) {
	if c == nil || c.rt == nil || c.rt.Pool() == nil || c.store == nil {
		return md, 0, nil, nil
	}
	ids := ExtractAssetIDs(md)
	if len(ids) == 0 {
		return md, 0, nil, nil
	}

	mapping := make(map[uuid.UUID]uuid.UUID, len(ids))
	warnings := []string{}
	copied := 0

	for _, srcID := range ids {
		att, err := c.rt.Queries().GetAttachmentByID(ctx, srcID)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("附件 %s 不存在，已保留原链接", srcID.String()[:8]))
			continue
		}
		if att.SpaceID == targetSpaceID {
			continue
		}
		if _, _, err := c.spaces.ResolveAccess(ctx, actor, att.SpaceID); err != nil {
			warnings = append(warnings, fmt.Sprintf("无权读取附件 %s，已跳过复制", att.Filename))
			continue
		}

		// 优先复用已有映射，防止重复同步造成磁盘膨胀。
		var existingTarget uuid.UUID
		reuseErr := c.rt.Pool().QueryRow(ctx, `
			SELECT m.target_asset_id
			FROM team_sync_assets m
			JOIN attachments a ON a.id = m.target_asset_id
			WHERE m.source_asset_id = $1 AND m.target_space_id = $2
		`, srcID, targetSpaceID).Scan(&existingTarget)
		if reuseErr == nil && existingTarget != uuid.Nil {
			mapping[srcID] = existingTarget
			continue
		}

		rc, ct, err := c.store.Open(att.StorageKey)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("附件 %s 物理文件缺失，已跳过复制", att.Filename))
			continue
		}
		contentType := att.ContentType
		if contentType == "" {
			contentType = ct
		}
		newKey, newSize, detectedType, saveErr := c.store.Save(ctx, rc, att.Filename, contentType)
		_ = rc.Close()
		if saveErr != nil {
			warnings = append(warnings, fmt.Sprintf("复制附件 %s 失败，已跳过", att.Filename))
			continue
		}
		if detectedType == "" {
			detectedType = contentType
		}

		created, err := c.rt.Queries().CreateAttachment(ctx, dbgen.CreateAttachmentParams{
			SpaceID:     targetSpaceID,
			DocumentID:  pgtype.UUID{},
			Filename:    att.Filename,
			ContentType: detectedType,
			SizeBytes:   newSize,
			StorageKey:  newKey,
			CreatedBy:   actor.ID,
		})
		if err != nil {
			_ = c.store.Delete(newKey)
			return "", copied, warnings, err
		}

		_, _ = c.rt.Pool().Exec(ctx, `
			INSERT INTO team_sync_assets (source_asset_id, target_space_id, target_asset_id)
			VALUES ($1, $2, $3)
			ON CONFLICT (source_asset_id, target_space_id)
			DO UPDATE SET target_asset_id = EXCLUDED.target_asset_id
		`, srcID, targetSpaceID, created.ID)

		mapping[srcID] = created.ID
		copied++
	}

	return RewriteAssetURLs(md, mapping), copied, warnings, nil
}

// RewriteWithExistingAssets 仅查询已有映射并改写 URL（不复制文件），用于精准计算跨空间同步状态。
func (c *AssetCopier) RewriteWithExistingAssets(ctx context.Context, targetSpaceID uuid.UUID, md string) string {
	if c == nil || c.rt == nil || c.rt.Pool() == nil {
		return md
	}
	ids := ExtractAssetIDs(md)
	if len(ids) == 0 {
		return md
	}
	rows, err := c.rt.Pool().Query(ctx, `
		SELECT source_asset_id, target_asset_id
		FROM team_sync_assets
		WHERE target_space_id = $1 AND source_asset_id = ANY($2::uuid[])
	`, targetSpaceID, ids)
	if err != nil {
		return md
	}
	defer rows.Close()
	mapping := map[uuid.UUID]uuid.UUID{}
	for rows.Next() {
		var srcID, dstID uuid.UUID
		if err := rows.Scan(&srcID, &dstID); err == nil {
			mapping[srcID] = dstID
		}
	}
	return RewriteAssetURLs(md, mapping)
}
