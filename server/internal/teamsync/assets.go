// Package teamsync 提供个人资源向团队空间同步、跨空间附件复制及对应 HTTP 接口。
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

// reAssetURL 匹配 Markdown 中站内附件访问路径并捕获 UUID 标识。
var reAssetURL = regexp.MustCompile(`/api/v1/assets/([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`)

// ExtractAssetIDs 从 Markdown 正文中按首次出现顺序提取去重后的站内附件 UUID。
func ExtractAssetIDs(md string) []uuid.UUID {
	// 查找正文中所有符合站内附件路径格式的匹配项。
	matches := reAssetURL.FindAllStringSubmatch(md, -1)
	// 无任何匹配时直接返回 nil，避免无意义的内存分配。
	if len(matches) == 0 {
		return nil
	}
	// 使用 seen 集合记录已提取的 UUID 以实现去重。
	seen := make(map[uuid.UUID]bool, len(matches))
	// 预分配输出切片容量，按首次出现顺序保存结果。
	out := make([]uuid.UUID, 0, len(matches))
	// 遍历所有正则匹配项并解析 UUID。
	for _, m := range matches {
		// 将捕获组中的字符串解析为 UUID。
		id, err := uuid.Parse(m[1])
		// 解析失败或已出现过则跳过该项。
		if err != nil || seen[id] {
			continue
		}
		// 标记该 UUID 已被收录。
		seen[id] = true
		// 追加到有序去重结果切片。
		out = append(out, id)
	}
	// 返回提取后的附件 UUID 列表。
	return out
}

// RewriteAssetURLs 按附件映射替换 Markdown 中的 /api/v1/assets/{id} 链接。
func RewriteAssetURLs(md string, mapping map[uuid.UUID]uuid.UUID) string {
	// 映射为空或正文不包含附件路径前缀时直接返回原文。
	if len(mapping) == 0 || !strings.Contains(md, "/api/v1/assets/") {
		return md
	}
	// 逐个匹配附件 URL，若存在目标映射则替换为新地址。
	return reAssetURL.ReplaceAllStringFunc(md, func(raw string) string {
		// 从单个匹配片段中再次提取 UUID 捕获组。
		m := reAssetURL.FindStringSubmatch(raw)
		// 捕获组不完整时保留原始字符串。
		if len(m) < 2 {
			return raw
		}
		// 解析原始附件 UUID。
		id, err := uuid.Parse(m[1])
		// 解析失败时保留原始字符串。
		if err != nil {
			return raw
		}
		// 查询映射表获取目标附件 UUID。
		mapped, ok := mapping[id]
		// 未找到对应目标附件时保留原始链接。
		if !ok {
			return raw
		}
		// 拼接并返回重写后的站内附件访问路径。
		return "/api/v1/assets/" + mapped.String()
	})
}

// AssetCopier 负责跨空间同步时复制附件物理文件并改写 Markdown 引用链接。
type AssetCopier struct {
	// rt 提供数据库连接池与 sqlc 查询入口。
	rt *runtime.Runtime
	// spaces 用于校验操作者对源附件所属空间的读取权限。
	spaces *space.Service
	// store 负责读取源附件物理文件并保存复制后的新文件。
	store storage.Store
}

// NewAssetCopier 创建跨空间附件复制器。
func NewAssetCopier(rt *runtime.Runtime, spaces *space.Service, store storage.Store) *AssetCopier {
	// 组装运行时、空间服务与对象存储依赖并返回实例。
	return &AssetCopier{rt: rt, spaces: spaces, store: store}
}

// CloneMarkdownAssets 扫描 Markdown 中的站内附件引用，将源附件复制到目标空间并重写 URL。
// 若已有 team_sync_assets 映射且目标附件仍存在，则直接复用以避免产生冗余文件。
func (c *AssetCopier) CloneMarkdownAssets(ctx context.Context, actor space.Actor, targetSpaceID uuid.UUID, md string) (string, int, []string, error) {
	// 复制器或关键依赖未初始化时跳过复制，原样返回 Markdown。
	if c == nil || c.rt == nil || c.rt.Pool() == nil || c.store == nil {
		return md, 0, nil, nil
	}
	// 提取 Markdown 中去重后的站内附件 UUID 列表。
	ids := ExtractAssetIDs(md)
	// 正文不含任何站内附件引用时无需查询或复制。
	if len(ids) == 0 {
		return md, 0, nil, nil
	}

	// 初始化源附件到目标附件的 UUID 映射表。
	mapping := make(map[uuid.UUID]uuid.UUID, len(ids))
	// 初始化非致命提示信息列表（供调用方反馈跳过的附件）。
	warnings := []string{}
	// 统计本次实际新复制的附件数量。
	copied := 0

	// 逐个处理引用的源附件。
	for _, srcID := range ids {
		// 查询源附件元数据记录。
		att, err := c.rt.Queries().GetAttachmentByID(ctx, srcID)
		// 源附件不存在或查询失败时记录告警并保留原链接。
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("附件 %s 不存在，已保留原链接", srcID.String()[:8]))
			continue
		}
		// 附件已归属目标空间时无需复制与改写。
		if att.SpaceID == targetSpaceID {
			continue
		}
		// 校验当前操作者是否具备源附件所在空间的访问权限。
		if _, _, err := c.spaces.ResolveAccess(ctx, actor, att.SpaceID); err != nil {
			// 无权读取源空间时记录告警并跳过复制。
			warnings = append(warnings, fmt.Sprintf("无权读取附件 %s，已跳过复制", att.Filename))
			continue
		}

		// 优先复用已有映射，防止重复同步造成磁盘膨胀。
		var existingTarget uuid.UUID
		// 联表确认 team_sync_assets 中的目标附件记录仍然存在。
		reuseErr := c.rt.Pool().QueryRow(ctx, `
			SELECT m.target_asset_id
			FROM team_sync_assets m
			JOIN attachments a ON a.id = m.target_asset_id
			WHERE m.source_asset_id = $1 AND m.target_space_id = $2
		`, srcID, targetSpaceID).Scan(&existingTarget)
		// 查到有效目标附件映射时直接写入映射表并跳过物理复制。
		if reuseErr == nil && existingTarget != uuid.Nil {
			mapping[srcID] = existingTarget
			continue
		}

		// 打开源附件对应的物理文件流及探测到的 MIME 类型。
		rc, ct, err := c.store.Open(att.StorageKey)
		// 物理文件缺失或无法打开时记录告警并跳过。
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("附件 %s 物理文件缺失，已跳过复制", att.Filename))
			continue
		}
		// 优先使用数据库记录的 Content-Type。
		contentType := att.ContentType
		// 元数据缺少 Content-Type 时回退为存储层返回的类型。
		if contentType == "" {
			contentType = ct
		}
		// 将源附件内容流写入存储生成新文件键、大小与检测类型。
		newKey, newSize, detectedType, saveErr := c.store.Save(ctx, rc, att.Filename, contentType)
		// 无论保存是否成功都关闭源文件读取流，忽略关闭错误。
		_ = rc.Close()
		// 保存新物理文件失败时记录告警并跳过该附件。
		if saveErr != nil {
			warnings = append(warnings, fmt.Sprintf("复制附件 %s 失败，已跳过", att.Filename))
			continue
		}
		// 未检测到类型时回退使用原 Content-Type。
		if detectedType == "" {
			detectedType = contentType
		}

		// 在目标空间创建新的附件元数据记录（DocumentID 留空）。
		created, err := c.rt.Queries().CreateAttachment(ctx, dbgen.CreateAttachmentParams{
			SpaceID:     targetSpaceID,
			DocumentID:  pgtype.UUID{},
			Filename:    att.Filename,
			ContentType: detectedType,
			SizeBytes:   newSize,
			StorageKey:  newKey,
			CreatedBy:   actor.ID,
		})
		// 数据库入库失败时清理刚写入的孤立物理文件并向上返回错误。
		if err != nil {
			_ = c.store.Delete(newKey)
			return "", copied, warnings, err
		}

		// 记录或更新源附件与目标空间附件的映射关系，忽略写入错误。
		_, _ = c.rt.Pool().Exec(ctx, `
			INSERT INTO team_sync_assets (source_asset_id, target_space_id, target_asset_id)
			VALUES ($1, $2, $3)
			ON CONFLICT (source_asset_id, target_space_id)
			DO UPDATE SET target_asset_id = EXCLUDED.target_asset_id
		`, srcID, targetSpaceID, created.ID)

		// 将新建目标附件加入映射表以便重写正文 URL。
		mapping[srcID] = created.ID
		// 累加本次新复制附件计数。
		copied++
	}

	// 按映射重写 Markdown 中的附件链接并返回统计与告警信息。
	return RewriteAssetURLs(md, mapping), copied, warnings, nil
}

// RewriteWithExistingAssets 仅查询已有映射并改写 URL（不复制文件），用于精准计算跨空间同步状态。
func (c *AssetCopier) RewriteWithExistingAssets(ctx context.Context, targetSpaceID uuid.UUID, md string) string {
	// 复制器或数据库连接池不可用时直接返回原 Markdown。
	if c == nil || c.rt == nil || c.rt.Pool() == nil {
		return md
	}
	// 提取 Markdown 中去重后的站内附件 UUID。
	ids := ExtractAssetIDs(md)
	// 不包含任何附件引用时无需查询数据库。
	if len(ids) == 0 {
		return md
	}
	// 批量查询目标空间下已存在的源附件到目标附件映射。
	rows, err := c.rt.Pool().Query(ctx, `
		SELECT source_asset_id, target_asset_id
		FROM team_sync_assets
		WHERE target_space_id = $1 AND source_asset_id = ANY($2::uuid[])
	`, targetSpaceID, ids)
	// 查询失败时保守返回原文，不影响主流程。
	if err != nil {
		return md
	}
	// 函数退出前关闭结果集释放连接。
	defer rows.Close()
	// 构建源附件 UUID 到目标附件 UUID 的映射表。
	mapping := map[uuid.UUID]uuid.UUID{}
	// 遍历查询结果行填充映射表。
	for rows.Next() {
		// 声明当前行的源与目标附件标识变量。
		var srcID, dstID uuid.UUID
		// 扫描成功时写入映射表，失败行静默跳过。
		if err := rows.Scan(&srcID, &dstID); err == nil {
			mapping[srcID] = dstID
		}
	}
	// 使用查到的已有映射改写 Markdown 中的附件 URL 并返回。
	return RewriteAssetURLs(md, mapping)
}
