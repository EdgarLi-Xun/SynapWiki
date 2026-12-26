// Package teamsync 提供个人内容向团队空间单向同步的核心引擎与资源复制能力。
package teamsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/snippet"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 同步服务统一对外暴露的哨兵错误集合。
var (
	// ErrNotFound 表示同步源资源、目标资源或同步映射记录不存在或不可见。
	ErrNotFound = errors.New("sync source or link not found")
	// ErrForbidden 表示当前用户无权读取源资源或无权写入目标团队空间。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 表示同步请求参数缺失、类型非法或不符合约束。
	ErrInvalid = errors.New("invalid sync input")
	// ErrTargetNotTeam 表示同步目标空间不是团队空间，违反个人向团队同步边界。
	ErrTargetNotTeam = errors.New("target space must be a team space")
	// ErrSyncConflict 表示目标副本在上次同步后已被独立修改，存在覆盖冲突。
	ErrSyncConflict = errors.New("target modified independently")
)

// 支持的同步源资源类型与目标资源类型枚举常量。
const (
	// SourceDocument 源资源为个人文档。
	SourceDocument = "document"
	// SourceRoadmap 源资源为学习路线图。
	SourceRoadmap = "roadmap"
	// SourceCheckin 源资源为单条学习打卡记录。
	SourceCheckin = "checkin"
	// SourceQuiz 源资源为路线图节点自测题。
	SourceQuiz = "quiz"
	// SourceInbox 源资源为个人闪念记录。
	SourceInbox = "inbox"
	// SourceSnippet 源资源为代码/命令片段。
	SourceSnippet = "snippet"
	// SourceTemplate 源资源为文档模板。
	SourceTemplate = "template"
	// SourceQAConversation 源资源为整段 AI 问答会话。
	SourceQAConversation = "qa_conversation"
	// SourceQAMessage 源资源为单条 AI 问答回复消息。
	SourceQAMessage = "qa_message"

	// TargetDocument 目标资源为团队文档。
	TargetDocument = "document"
	// TargetRoadmap 目标资源为团队学习路线图。
	TargetRoadmap = "roadmap"
	// TargetSnippet 目标资源为团队代码/命令片段。
	TargetSnippet = "snippet"
	// TargetTemplate 目标资源为团队文档模板。
	TargetTemplate = "template"
)

// ValidateSourceKind 校验传入的字符串是否为受支持的源资源类型。
func ValidateSourceKind(v string) bool {
	// 匹配所有允许同步到团队空间的源资源枚举值。
	switch v {
	case SourceDocument, SourceRoadmap, SourceCheckin, SourceQuiz,
		SourceInbox, SourceSnippet, SourceTemplate, SourceQAConversation, SourceQAMessage:
		return true
	}
	// 非白名单类型一律判定为非法。
	return false
}

// ValidateDocType 校验文档类型是否为系统允许的枚举值。
func ValidateDocType(v string) bool {
	// 仅允许 rfc、tech_doc、faq、blog 四种文档类型。
	return v == "rfc" || v == "tech_doc" || v == "faq" || v == "blog"
}

// ValidateTeamTarget 强制要求同步目标为可写的团队空间，严守「个人 -> 团队」边界。
func ValidateTeamTarget(sp space.Space, canWrite bool) error {
	// 拦截非团队空间，禁止同步到个人空间等其他类型空间。
	if sp.SpaceType != space.TypeTeam {
		return ErrTargetNotTeam
	}
	// 校验当前操作者是否具备该团队空间的写入权限。
	if !canWrite {
		return ErrForbidden
	}
	// 目标空间类型与写权限均校验通过。
	return nil
}

// ComputeHash 计算同步载荷的 SHA-256 十六进制哈希值。
func ComputeHash(raw string) string {
	// 委托平台加密工具计算原文的 SHA-256 摘要。
	return crypto.SHA256Hex(raw)
}

// ComputeSyncState 根据源哈希、上次同步哈希、目标哈希及删除标记计算同步状态。
func ComputeSyncState(sourceHash, lastSyncedHash, targetHash string, targetDeleted bool) string {
	// 目标资源已被删除时优先返回 target_deleted 状态。
	if targetDeleted {
		return "target_deleted"
	}
	// 已有同步基线且目标内容偏离基线时判定为 conflict（目标被独立修改）。
	if lastSyncedHash != "" && targetHash != lastSyncedHash {
		return "conflict"
	}
	// 目标未偏离基线但源内容已变化时判定为 out_of_date（待推送更新）。
	if sourceHash != lastSyncedHash {
		return "out_of_date"
	}
	// 源与目标均与上次同步基线一致，判定为 synced。
	return "synced"
}

// SyncLinkView 对外返回的同步映射记录及其目标端实时状态视图。
type SyncLinkView struct {
	// ID 同步映射记录主键 UUID。
	ID uuid.UUID `json:"id"`
	// SourceKind 源资源类型枚举值。
	SourceKind string `json:"source_kind"`
	// SourceID 源资源主键 UUID。
	SourceID uuid.UUID `json:"source_id"`
	// TargetKind 目标资源类型枚举值。
	TargetKind string `json:"target_kind"`
	// TargetID 目标资源主键 UUID。
	TargetID uuid.UUID `json:"target_id"`
	// TargetSpaceID 目标团队空间 UUID。
	TargetSpaceID uuid.UUID `json:"target_space_id"`
	// TargetSpaceName 目标团队空间名称，空间缺失时为空串。
	TargetSpaceName string `json:"target_space_name"`
	// TargetTitle 目标资源当前标题，目标已删除时返回占位文案。
	TargetTitle string `json:"target_title"`
	// TargetDocType 目标文档或模板的类型，非文档类或已删除时为空并省略输出。
	TargetDocType string `json:"target_doc_type,omitempty"`
	// TargetStatus 目标文档当前发布状态，仅文档类目标且未删除时填充。
	TargetStatus string `json:"target_status,omitempty"`
	// TargetDeleted 标记目标资源是否已被删除。
	TargetDeleted bool `json:"target_deleted"`
	// AutoSync 是否开启源变更时自动尽力同步。
	AutoSync bool `json:"auto_sync"`
	// LastSyncedHash 上次成功同步时记录的内容 SHA-256 哈希。
	LastSyncedHash string `json:"last_synced_hash"`
	// LastSyncedAt 上次成功同步的时间戳。
	LastSyncedAt time.Time `json:"last_synced_at"`
	// SyncState 实时计算的同步状态：synced | out_of_date | conflict | target_deleted。
	SyncState string `json:"sync_state"`
}

// SyncInput 描述单条个人资源同步到团队空间的请求参数。
type SyncInput struct {
	// LinkID 可选的已有同步映射 ID，非空时沿用其目标空间与目标资源 ID。
	LinkID *uuid.UUID `json:"link_id"`
	// SourceKind 源资源类型枚举值。
	SourceKind string `json:"source_kind"`
	// SourceID 源资源主键 UUID。
	SourceID uuid.UUID `json:"source_id"`
	// TargetSpaceID 目标团队空间 ID，未传 LinkID 时必填。
	TargetSpaceID *uuid.UUID `json:"target_space_id"`
	// ExistingTargetID 可选的已有目标资源 ID，非空时执行更新而非新建。
	ExistingTargetID *uuid.UUID `json:"existing_target_id"`
	// TargetTitle 可选的目标资源自定义标题，为空时继承源标题。
	TargetTitle string `json:"target_title"`
	// TargetDocType 可选的目标文档类型，取值 rfc | tech_doc | faq | blog，为空时继承源类型。
	TargetDocType string `json:"target_doc_type"` // rfc | tech_doc | faq | blog
	// TargetParentID 可选的目标文档父目录 ID，为空时创建在空间根级。
	TargetParentID *uuid.UUID `json:"target_parent_id"`
	// Publish 同步后是否同时发布目标文档。
	Publish bool `json:"publish"`
	// AutoSync 可选的自动同步开关覆盖值，为 nil 时保留原值或默认 false。
	AutoSync *bool `json:"auto_sync"`
	// ForceOverwrite 检测到 conflict 冲突时是否强制覆盖目标内容。
	ForceOverwrite bool `json:"force_overwrite"`
	// BypassSecretScan 是否在管理员/用户确认后绕过公开空间密钥扫描拦截。
	BypassSecretScan bool `json:"bypass_secret_scan"`
}

// InboxBatchInput 描述多条闪念批量合并同步到团队文档的请求参数（保留原闪念不归档移除）。
type InboxBatchInput struct {
	// TargetSpaceID 目标团队空间 UUID。
	TargetSpaceID uuid.UUID `json:"target_space_id"`
	// ItemIDs 待合并同步的个人闪念 UUID 列表，不能为空。
	ItemIDs []uuid.UUID `json:"item_ids"`
	// Title 合并后的文档标题，为空时按当前日期生成默认标题。
	Title string `json:"title"`
	// DocType 目标文档类型，为空时默认使用 faq。
	DocType string `json:"doc_type"`
	// TargetParentID 可选的目标文档父目录 ID，为空时置于空间根级。
	TargetParentID *uuid.UUID `json:"target_parent_id"`
	// Publish 创建完成后是否立即发布目标文档。
	Publish bool `json:"publish"`
	// UseAI 是否尝试调用默认对话模型将闪念整理为结构化文档。
	UseAI bool `json:"use_ai"`
	// BypassSecretScan 是否绕过公开空间密钥扫描拦截。
	BypassSecretScan bool `json:"bypass_secret_scan"`
}

// SyncResult 返回同步后的映射视图、附件复制统计及告警提示信息。
type SyncResult struct {
	// Link 同步完成后的映射记录及其最新状态视图。
	Link SyncLinkView `json:"link"`
	// CopiedAssets 本次同步过程中复制的附件数量。
	CopiedAssets int `json:"copied_assets"`
	// Warnings 附件复制等过程中产生的非致命告警信息列表。
	Warnings []string `json:"warnings,omitempty"`
	// TargetCreatedID 最终创建或更新的目标资源 UUID。
	TargetCreatedID uuid.UUID `json:"target_id"`
}

// AutoSyncResult 记录自动同步触发后单个目标映射的执行结果。
type AutoSyncResult struct {
	// LinkID 目标同步映射 UUID。
	LinkID uuid.UUID `json:"link_id"`
	// TargetKind 目标资源类型枚举值。
	TargetKind string `json:"target_kind"`
	// OK 本次自动同步是否执行成功。
	OK bool `json:"ok"`
	// Status 结果状态码，成功时为 synced，失败时为映射后的错误码。
	Status string `json:"status"`
	// Error 失败时的错误描述文本，成功时为空并省略输出。
	Error string `json:"error,omitempty"`
}

// linkRow 表示从 team_sync_links 表读取的原始同步映射行结构。
type linkRow struct {
	// id 同步映射记录主键。
	id uuid.UUID
	// sourceKind 源资源类型。
	sourceKind string
	// sourceID 源资源主键。
	sourceID uuid.UUID
	// ownerID 映射所有者用户 ID。
	ownerID uuid.UUID
	// targetKind 目标资源类型。
	targetKind string
	// targetID 目标资源主键。
	targetID uuid.UUID
	// targetSpaceID 目标团队空间 ID。
	targetSpaceID uuid.UUID
	// targetSpace 关联查询得到的目标团队空间名称，缺失时为空串。
	targetSpace string
	// autoSync 是否开启自动同步。
	autoSync bool
	// lastSyncedHash 上次成功同步的载荷哈希。
	lastSyncedHash string
	// lastSyncedAt 上次成功同步的时间。
	lastSyncedAt time.Time
}

// Service 提供全品类「个人内容 -> 团队空间」统一同步引擎。
type Service struct {
	// rt 运行时依赖（含数据库连接池）。
	rt *runtime.Runtime
	// spaces 空间与成员访问权限服务。
	spaces *space.Service
	// docs 文档读写与发布服务。
	docs *doc.Service
	// assets Markdown 附件跨空间复制与链接改写器。
	assets *AssetCopier
	// models 模型配置服务，用于闪念批量同步时的可选 AI 整理。
	models *modelcfg.Service
	// audit 审计日志服务，允许为空（为空时内部忽略或由审计服务处理）。
	audit *audit.Service
	// llmCli 流式大语言模型客户端。
	llmCli *llm.Client
}

// NewService 创建并初始化团队同步服务实例。
func NewService(rt *runtime.Runtime, spaces *space.Service, docs *doc.Service, assets *AssetCopier, models *modelcfg.Service) *Service {
	// 构造服务结构体并初始化 45 秒超时的 LLM 客户端。
	return &Service{
		rt:     rt,
		spaces: spaces,
		docs:   docs,
		assets: assets,
		models: models,
		llmCli: llm.NewClient(45 * time.Second),
	}
}

// SetAudit 注入审计日志服务实例。
func (s *Service) SetAudit(svc *audit.Service) {
	// 将外部审计服务绑定到当前同步服务。
	s.audit = svc
}

// requireWritableTeamSpace 校验目标空间存在、为团队空间且当前操作者具备写权限。
func (s *Service) requireWritableTeamSpace(ctx context.Context, actor space.Actor, spaceID uuid.UUID) (space.Space, error) {
	// 解析当前操作者对目标空间的访问权限与成员信息。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		// 空间不存在或无权访问统一折叠为 ErrNotFound，避免泄露存在性。
		return space.Space{}, ErrNotFound
	}
	// 提取权限判定所需的空间核心字段。
	accessSpace := space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}
	// 校验必须是团队空间且具备写权限。
	if err := ValidateTeamTarget(accessSpace, space.CanWrite(actor, accessSpace, member)); err != nil {
		return space.Space{}, err
	}
	// 校验通过，返回精简空间描述符。
	return accessSpace, nil
}

// ListLinks 查询当前用户某条个人资源已建立的全部团队同步映射及实时状态。
func (s *Service) ListLinks(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID) ([]SyncLinkView, error) {
	// 校验源资源类型合法且源 ID 非零值。
	if !ValidateSourceKind(sourceKind) || sourceID == uuid.Nil {
		return nil, ErrInvalid
	}
	// 查询当前用户在该源资源下建立的全部映射记录，并左连接空间表获取空间名称。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT l.id, l.source_kind, l.source_id, l.owner_id, l.target_kind, l.target_id,
		       l.target_space_id, COALESCE(sp.name, ''), l.auto_sync, l.last_synced_hash, l.last_synced_at
		FROM team_sync_links l
		LEFT JOIN spaces sp ON sp.id = l.target_space_id
		WHERE l.owner_id = $1 AND l.source_kind = $2 AND l.source_id = $3
		ORDER BY l.created_at DESC
	`, actor.ID, sourceKind, sourceID)
	if err != nil {
		return nil, err
	}
	// 确保函数返回前关闭查询结果集释放连接。
	defer rows.Close()

	// 先收集全部映射基础行，避免在持有游标时发起嵌套查询。
	base := []linkRow{}
	for rows.Next() {
		var r linkRow
		// 扫描单行映射到 linkRow 结构体。
		if err := rows.Scan(
			&r.id, &r.sourceKind, &r.sourceID, &r.ownerID, &r.targetKind, &r.targetID,
			&r.targetSpaceID, &r.targetSpace, &r.autoSync, &r.lastSyncedHash, &r.lastSyncedAt,
		); err != nil {
			return nil, err
		}
		// 追加到基础映射列表。
		base = append(base, r)
	}
	// 检查游标遍历过程中是否发生底层读取错误。
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// 计算源资源当前哈希及原始正文内容（文档/模板需要基于目标空间附件链接重算）。
	sourceHash, sourceContent := s.currentSourceHash(ctx, actor, sourceKind, sourceID)
	// 预分配输出切片，逐条填充目标实时信息与同步状态。
	out := make([]SyncLinkView, 0, len(base))
	for _, r := range base {
		// 默认直接采用源资源原始哈希。
		effectiveHash := sourceHash
		// 对包含附件链接的文档和模板，先按目标空间已有附件改写 URL 再计算对比哈希，避免误报过期。
		if (r.targetKind == TargetDocument || r.targetKind == TargetTemplate) && sourceContent != "" {
			rewritten := s.assets.RewriteWithExistingAssets(ctx, r.targetSpaceID, sourceContent)
			// 模板哈希需包含名称与文档类型。
			if r.targetKind == TargetTemplate {
				effectiveHash = templateHashWithRewritten(ctx, s, r.sourceID, rewritten)
			} else {
				// 文档哈希直接对改写后的正文计算。
				effectiveHash = ComputeHash(rewritten)
			}
		}
		// 加载目标端实时元数据并计算同步状态。
		out = append(out, s.hydrateLink(ctx, actor, r, effectiveHash))
	}
	// 返回完整的同步映射视图列表。
	return out, nil
}

// hydrateLink 根据映射基础行加载目标资源当前信息并计算同步状态视图。
func (s *Service) hydrateLink(ctx context.Context, actor space.Actor, r linkRow, sourceHash string) SyncLinkView {
	// 初始化对外返回视图中的静态映射字段。
	v := SyncLinkView{
		ID:             r.id,
		SourceKind:     r.sourceKind,
		SourceID:       r.sourceID,
		TargetKind:     r.targetKind,
		TargetID:       r.targetID,
		TargetSpaceID:  r.targetSpaceID,
		TargetSpaceName: r.targetSpace,
		AutoSync:       r.autoSync,
		LastSyncedHash: r.lastSyncedHash,
		LastSyncedAt:   r.lastSyncedAt,
	}

	// 记录目标端最新哈希及是否已被删除。
	var (
		targetHash    string
		targetDeleted bool
	)
	// 按目标资源类型查询对应的业务表获取标题、状态与当前内容哈希。
	switch r.targetKind {
	case TargetDocument:
		var title, content, docType, status string
		var deletedAt *time.Time
		// 查询目标文档的标题、正文、类型、发布状态及软删时间。
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT title, content_md, doc_type, status, deleted_at
			FROM documents WHERE id = $1
		`, r.targetID).Scan(&title, &content, &docType, &status, &deletedAt)
		// 记录不存在或已软删除时标记为 target_deleted。
		if errors.Is(err, pgx.ErrNoRows) || deletedAt != nil {
			targetDeleted = true
			v.TargetTitle = "已删除文档"
		} else if err == nil {
			// 正常加载文档元数据并按正文计算目标哈希。
			v.TargetTitle = title
			v.TargetDocType = docType
			v.TargetStatus = status
			targetHash = ComputeHash(content)
		}
	case TargetRoadmap:
		// 读取目标路线图完整结构快照。
		snap, err := s.loadRoadmapSnapshot(ctx, r.targetID)
		if err != nil {
			// 快照加载失败视为目标路线图已删除或不可读取。
			targetDeleted = true
			v.TargetTitle = "已删除路线图"
		} else {
			// 填充路线图标题并计算结构化快照哈希。
			v.TargetTitle = snap.title
			targetHash = snap.hash()
		}
	case TargetSnippet:
		var title, cmd, desc, lang, cat string
		// 查询目标代码/命令片段的核心字段。
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT title, command_template, COALESCE(description, ''), language, COALESCE(category, '')
			FROM code_snippets WHERE id = $1
		`, r.targetID).Scan(&title, &cmd, &desc, &lang, &cat)
		// 记录不存在时标记为已删除片段。
		if errors.Is(err, pgx.ErrNoRows) {
			targetDeleted = true
			v.TargetTitle = "已删除片段"
		} else if err == nil {
			// 正常填充标题并计算片段综合哈希。
			v.TargetTitle = title
			targetHash = snippetHash(title, desc, lang, cat, cmd)
		}
	case TargetTemplate:
		var name, docType, content string
		// 查询目标文档模板的名称、类型与正文。
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT name, doc_type, content_md
			FROM document_templates WHERE id = $1
		`, r.targetID).Scan(&name, &docType, &content)
		// 记录不存在时标记为已删除模板。
		if errors.Is(err, pgx.ErrNoRows) {
			targetDeleted = true
			v.TargetTitle = "已删除模板"
		} else if err == nil {
			// 正常填充标题、文档类型并计算模板综合哈希。
			v.TargetTitle = name
			v.TargetDocType = docType
			targetHash = templateHash(name, docType, content)
		}
	}

	// 回填目标删除标记与实时同步状态。
	v.TargetDeleted = targetDeleted
	v.SyncState = ComputeSyncState(sourceHash, r.lastSyncedHash, targetHash, targetDeleted)
	// 对于非纯正文哈希目标（文档已做附件 URL 改写时可能不同），保留基础判断即可。
	_ = actor
	// 返回拼装完成的同步视图。
	return v
}

// Sync 执行个人资源到团队空间的创建或更新同步，并在成功后写入审计日志。
func (s *Service) Sync(ctx context.Context, actor space.Actor, in SyncInput) (SyncResult, error) {
	// 校验源资源类型合法且源 ID 非零值。
	if !ValidateSourceKind(in.SourceKind) || in.SourceID == uuid.Nil {
		return SyncResult{}, ErrInvalid
	}

	// 若指定了 link_id，则从已有映射读取目标空间与目标 ID。
	var existingLink *linkRow
	if in.LinkID != nil {
		// 加载属于当前用户的同步映射记录。
		row, err := s.loadOwnedLink(ctx, actor.ID, *in.LinkID)
		if err != nil {
			return SyncResult{}, err
		}
		// 校验请求中的源类型和源 ID 与映射记录一致，防止错配覆盖。
		if row.sourceKind != in.SourceKind || row.sourceID != in.SourceID {
			return SyncResult{}, ErrInvalid
		}
		// 保存映射快照并回填目标资源 ID 与目标空间 ID。
		existingLink = &row
		tid := row.targetID
		sid := row.targetSpaceID
		in.ExistingTargetID = &tid
		in.TargetSpaceID = &sid
	}

	// 校验目标空间 ID 已指定且非零值。
	if in.TargetSpaceID == nil || *in.TargetSpaceID == uuid.Nil {
		return SyncResult{}, ErrInvalid
	}
	// 强校验目标空间为当前用户可写的团队空间。
	if _, err := s.requireWritableTeamSpace(ctx, actor, *in.TargetSpaceID); err != nil {
		return SyncResult{}, err
	}

	// 根据源资源类型分派到对应的同步子流程。
	var res SyncResult
	var err error
	switch in.SourceKind {
	case SourceRoadmap:
		// 路线图同步：按阶段与节点标题幂等合并。
		res, err = s.syncRoadmap(ctx, actor, in, existingLink)
	case SourceSnippet:
		// 代码/命令片段同步。
		res, err = s.syncSnippet(ctx, actor, in, existingLink)
	case SourceTemplate:
		// 文档模板同步（含附件复制与改写）。
		res, err = s.syncTemplate(ctx, actor, in, existingLink)
	default:
		// 文档、打卡、自测、闪念、AI 问答统一沉淀为团队文档。
		res, err = s.syncToDocument(ctx, actor, in, existingLink)
	}
	// 子流程失败直接返回错误，不记录成功审计日志。
	if err != nil {
		return SyncResult{}, err
	}

	// 记录本次个人内容推送到团队空间的审计事件。
	s.audit.Record(ctx, audit.Entry{
		ActorID:      &actor.ID,
		ActorRole:    actor.GlobalRole,
		Category:     "space",
		Action:       "team_sync.push",
		ResourceType: res.Link.TargetKind,
		ResourceID:   res.Link.TargetID.String(),
		ResourceName: res.Link.TargetTitle,
		Outcome:      audit.OutcomeSuccess,
		Summary:      fmt.Sprintf("同步 %s 到团队空间", in.SourceKind),
		Details: map[string]any{
			"source_kind":     in.SourceKind,
			"source_id":       in.SourceID.String(),
			"target_space_id": res.Link.TargetSpaceID.String(),
			"copied_assets":   res.CopiedAssets,
		},
	})
	// 返回同步结果。
	return res, nil
}

// SyncInboxBatch 将多条个人闪念合并并同步到团队空间文档，同时保留原闪念（不归档移除）。
func (s *Service) SyncInboxBatch(ctx context.Context, actor space.Actor, in InboxBatchInput) (SyncResult, error) {
	// 校验至少选择一条闪念且目标空间 ID 非空。
	if len(in.ItemIDs) == 0 || in.TargetSpaceID == uuid.Nil {
		return SyncResult{}, ErrInvalid
	}
	// 校验目标空间为当前用户可写的团队空间。
	if _, err := s.requireWritableTeamSpace(ctx, actor, in.TargetSpaceID); err != nil {
		return SyncResult{}, err
	}
	// 规范化目标文档类型，缺省默认为 faq。
	docType := strings.TrimSpace(in.DocType)
	if docType == "" {
		docType = "faq"
	}
	// 校验文档类型是否在白名单内。
	if !ValidateDocType(docType) {
		return SyncResult{}, ErrInvalid
	}

	// 按创建时间升序批量查询当前用户选中的闪念记录。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, content_md, tags, ocr_text
		FROM inbox_items
		WHERE user_id = $1 AND id = ANY($2::uuid[])
		ORDER BY created_at ASC
	`, actor.ID, in.ItemIDs)
	if err != nil {
		return SyncResult{}, err
	}
	// 确保查询结果集在返回前关闭。
	defer rows.Close()

	// 收集命中的闪念并按顺序去重合并标签。
	selected := []inboxBrief{}
	tagSet := map[string]bool{}
	tags := []string{}
	for rows.Next() {
		var it inboxBrief
		var ocr *string
		// 扫描单条闪念正文、标签数组和可选 OCR 文本。
		if err := rows.Scan(&it.id, &it.contentMd, &it.tags, &ocr); err != nil {
			return SyncResult{}, err
		}
		// 若存在 OCR 文本则解引用填充到摘要结构。
		if ocr != nil {
			it.ocrText = *ocr
		}
		// 去重收集所有闪念标签，供生成的团队文档复用。
		for _, t := range it.tags {
			if !tagSet[t] {
				tagSet[t] = true
				tags = append(tags, t)
			}
		}
		selected = append(selected, it)
	}
	// 若未命中任何当前用户的有效闪念则返回 ErrNotFound。
	if len(selected) == 0 {
		return SyncResult{}, ErrNotFound
	}

	// 处理文档标题，未提供时按当天日期生成默认标题。
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "闪念同步 " + time.Now().Format("2006-01-02")
	}
	// 将多条闪念先拼接为汇总 Markdown 草稿。
	body := BuildInboxBatchMarkdown(title, selected)
	// 若请求开启 AI 整理且配置了模型服务，则尽力调用默认对话模型优化结构。
	if in.UseAI && s.models != nil {
		if chatModel, ok, mErr := s.models.DefaultChat(ctx); mErr == nil && ok {
			// 构造系统提示词与待整理的原始闪念消息。
			msgs := []llm.Message{
				{Role: "system", Content: "你是技术文档整理助手。请将用户的零散闪念整理成结构化 Markdown 文档（背景/现象/排查步骤/结论与待办），保留命令、错误码、图片链接与引用。"},
				{Role: "user", Content: body},
			}
			// 非本地模型端点在出站前执行敏感信息脱敏。
			if !chatModel.Endpoint.IsLocal {
				msgs, _ = security.RedactMessages(msgs)
			}
			// 流式接收模型输出并拼接到缓冲区，失败或输出为空时静默回退到原始汇总正文。
			var aiBuf strings.Builder
			if _, sErr := s.llmCli.ChatStream(ctx, chatModel.Endpoint, msgs, 4096, func(delta string) error {
				aiBuf.WriteString(delta)
				return nil
			}); sErr == nil && strings.TrimSpace(aiBuf.String()) != "" {
				body = aiBuf.String()
			}
		}
	}

	// 在复制附件前先对原始标题与正文执行公开空间敏感信息扫描。
	if err := s.checkPublicSecretScan(ctx, in.TargetSpaceID, nil, title, body, in.Publish, in.BypassSecretScan); err != nil {
		return SyncResult{}, err
	}
	// 复制正文引用的附件到目标空间并改写 Markdown 中的附件链接。
	rewritten, copied, warnings, err := s.assets.CloneMarkdownAssets(ctx, actor, in.TargetSpaceID, body)
	if err != nil {
		return SyncResult{}, err
	}
	// 对附件链接改写后的最终正文再次执行公开空间敏感信息扫描。
	if err := s.checkPublicSecretScan(ctx, in.TargetSpaceID, nil, title, rewritten, in.Publish, in.BypassSecretScan); err != nil {
		return SyncResult{}, err
	}

	// 在目标团队空间创建承载合并闪念的新文档。
	created, err := s.docs.Create(ctx, actor, in.TargetSpaceID, doc.CreateInput{
		ParentID:  in.TargetParentID,
		IsFolder:  false,
		Title:     title,
		DocType:   docType,
		ContentMd: rewritten,
	})
	if err != nil {
		return SyncResult{}, err
	}
	// 若合并出了标签，尽力更新到新创建的文档。
	if len(tags) > 0 {
		_, _ = s.docs.Update(ctx, actor, created.ID, doc.UpdateInput{Tags: tags})
	}
	// 序列化来源元信息并写入文档表 source_type/source_meta 字段。
	meta, _ := json.Marshal(map[string]any{
		"origin":     "team_sync",
		"source_kind": SourceInbox,
		"item_count": len(selected),
	})
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = 'manual', source_meta = $2::jsonb WHERE id = $1`, created.ID, string(meta))
	// 若请求要求直接发布，则调用带绕过选项的发布接口。
	if in.Publish {
		if _, err := s.docs.PublishWithOptions(ctx, actor, created.ID, in.BypassSecretScan); err != nil {
			return SyncResult{}, err
		}
	}

	// 为本次合并的每一条闪念建立指向同一团队文档的同步映射，并返回首条映射视图。
	targetHash := ComputeHash(rewritten)
	var firstLinkID uuid.UUID
	for idx, it := range selected {
		// 闪念批量同步默认不开启 auto_sync，避免单条改动意外覆盖汇总文档。
		lid, err := s.upsertLink(ctx, actor.ID, SourceInbox, it.id, TargetDocument, created.ID, in.TargetSpaceID, false, targetHash)
		if err != nil {
			return SyncResult{}, err
		}
		// 记录首条创建的映射 ID 用于构造返回结果。
		if idx == 0 {
			firstLinkID = lid
		}
	}
	// 重新加载首条映射记录以获取完整字段（含空间名与同步时间）。
	linkRow, err := s.loadOwnedLink(ctx, actor.ID, firstLinkID)
	if err != nil {
		return SyncResult{}, err
	}
	// 返回合并文档及映射、附件复制统计与告警信息。
	return SyncResult{
		Link:            s.hydrateLink(ctx, actor, linkRow, targetHash),
		CopiedAssets:    copied,
		Warnings:        warnings,
		TargetCreatedID: created.ID,
	}, nil
}

// UpdateAutoSync 切换某条同步映射的自动同步开关并返回最新映射视图。
func (s *Service) UpdateAutoSync(ctx context.Context, actor space.Actor, linkID uuid.UUID, autoSync bool) (SyncLinkView, error) {
	// 仅允许更新归属当前用户的映射记录。
	tag, err := s.rt.Pool().Exec(ctx, `
		UPDATE team_sync_links SET auto_sync = $3
		WHERE id = $1 AND owner_id = $2
	`, linkID, actor.ID, autoSync)
	if err != nil {
		return SyncLinkView{}, err
	}
	// 受影响行数为 0 说明映射不存在或不属于当前用户。
	if tag.RowsAffected() == 0 {
		return SyncLinkView{}, ErrNotFound
	}
	// 重新加载更新后的映射行。
	row, err := s.loadOwnedLink(ctx, actor.ID, linkID)
	if err != nil {
		return SyncLinkView{}, err
	}
	// 计算源资源当前哈希并组装最新视图。
	srcHash, _ := s.currentSourceHash(ctx, actor, row.sourceKind, row.sourceID)
	return s.hydrateLink(ctx, actor, row, srcHash), nil
}

// DeleteLink 解除同步映射（保留目标团队空间副本与附件）。
func (s *Service) DeleteLink(ctx context.Context, actor space.Actor, linkID uuid.UUID) error {
	// 仅允许删除归属当前用户的同步映射记录。
	tag, err := s.rt.Pool().Exec(ctx, `
		DELETE FROM team_sync_links WHERE id = $1 AND owner_id = $2
	`, linkID, actor.ID)
	if err != nil {
		return err
	}
	// 受影响行数为 0 说明映射不存在或不属于当前用户。
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// 解除映射成功。
	return nil
}

// TriggerAutoSync 对某条源资源下所有开启 auto_sync 的团队目标执行尽力推送。
func (s *Service) TriggerAutoSync(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID) []AutoSyncResult {
	// 防御性检查：服务/连接池未就绪或源标识非法时直接跳过。
	if s == nil || s.rt == nil || s.rt.Pool() == nil || !ValidateSourceKind(sourceKind) || sourceID == uuid.Nil {
		return nil
	}
	// 查询当前用户在该源资源下开启了自动同步的全部目标映射。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, target_kind FROM team_sync_links
		WHERE owner_id = $1 AND source_kind = $2 AND source_id = $3 AND auto_sync = true
		ORDER BY created_at ASC
	`, actor.ID, sourceKind, sourceID)
	if err != nil {
		return nil
	}
	// item 用于暂存待自动推送的目标映射 ID 与目标类型。
	type item struct {
		// id 目标同步映射主键。
		id uuid.UUID
		// kind 目标资源类型。
		kind string
	}
	// 先把目标列表全部读入内存，再关闭游标以免后续 Sync 复用连接时冲突。
	targets := []item{}
	for rows.Next() {
		var it item
		// 扫描单条映射目标，单行异常则跳过。
		if sErr := rows.Scan(&it.id, &it.kind); sErr == nil {
			targets = append(targets, it)
		}
	}
	// 主动关闭查询结果集释放数据库连接。
	rows.Close()
	// 没有开启自动同步的目标时直接返回 nil。
	if len(targets) == 0 {
		return nil
	}
	// 逐个目标执行尽力同步并收集每个目标的执行状态。
	results := make([]AutoSyncResult, 0, len(targets))
	for _, t := range targets {
		// 拷贝循环变量地址作为 LinkID 参数。
		lid := t.id
		_, sErr := s.Sync(ctx, actor, SyncInput{
			LinkID:     &lid,
			SourceKind: sourceKind,
			SourceID:   sourceID,
		})
		if sErr != nil {
			// 单个目标失败只记警告日志与失败状态，不阻塞其余目标继续推送。
			slog.Warn("team auto sync skipped", "source_kind", sourceKind, "source_id", sourceID, "link_id", t.id, "err", sErr)
			results = append(results, AutoSyncResult{
				LinkID:     t.id,
				TargetKind: t.kind,
				OK:         false,
				Status:     errorCode(sErr),
				Error:      sErr.Error(),
			})
		} else {
			// 记录该目标自动同步成功。
			results = append(results, AutoSyncResult{
				LinkID:     t.id,
				TargetKind: t.kind,
				OK:         true,
				Status:     "synced",
			})
		}
	}
	// 返回所有自动同步目标的结果明细。
	return results
}

// docPayload 统一封装各类待沉淀为团队文档的源资源内容与元信息。
type docPayload struct {
	// title 生成或继承的文档标题。
	title string
	// contentMd 待同步的原始 Markdown 正文（尚未执行附件链接改写）。
	contentMd string
	// docType 建议的文档类型：rfc | tech_doc | faq | blog。
	docType string
	// tags 继承或预设的文档标签列表。
	tags []string
	// frontmatter 源文档的 JSON frontmatter 元数据。
	frontmatter json.RawMessage
	// sourceType 写入 documents.source_type 的来源分类标识。
	sourceType string
	// checkinID 当源为学习打卡时记录打卡 ID，用于回写 promoted_doc_id。
	checkinID *uuid.UUID
}

// loadDocSourcePayload 根据源资源类型加载待同步到团队文档的统一内容载荷。
func (s *Service) loadDocSourcePayload(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID) (docPayload, error) {
	// 按源类型读取对应业务表并转换为统一的 docPayload。
	switch sourceKind {
	case SourceDocument:
		// 通过文档服务读取源文档，同时复用文档权限校验。
		d, err := s.docs.Get(ctx, actor, sourceID)
		if err != nil {
			return docPayload{}, mapDomainErr(err)
		}
		// 禁止将文件夹节点作为同步文档源。
		if d.IsFolder {
			return docPayload{}, ErrInvalid
		}
		// 查询源文档所属空间的类型与所有者，确认是否属于个人边界。
		var spOwner uuid.UUID
		var spType string
		if err := s.rt.Pool().QueryRow(ctx, `SELECT space_type, owner_id FROM spaces WHERE id = $1`, d.SpaceID).Scan(&spType, &spOwner); err != nil {
			return docPayload{}, ErrNotFound
		}
		// 仅允许文档所有者或个人空间所有者将该文档推送到团队空间。
		if d.OwnerID != actor.ID && !(spType == space.TypePersonal && spOwner == actor.ID) {
			return docPayload{}, ErrForbidden
		}
		// 组装文档源载荷。
		return docPayload{
			title:       d.Title,
			contentMd:   d.ContentMd,
			docType:     d.DocType,
			tags:        d.Tags,
			frontmatter: d.Frontmatter,
			sourceType:  "manual",
		}, nil

	case SourceCheckin:
		// 声明接收学习打卡关联查询结果的字段。
		var (
			nodeTitle    *string
			roadmapTitle string
			dateStr      string
			durationMin  int
			artifactRaw  json.RawMessage
			reflectionMd string
		)
		// 查询当前用户的打卡记录及其关联的路线图与节点标题。
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT c.checkin_date::text, c.duration_minutes, c.artifact_urls, c.reflection_md,
			       COALESCE(r.title, ''), nd.title
			FROM learning_checkins c
			LEFT JOIN roadmaps r ON r.id = c.roadmap_id
			LEFT JOIN roadmap_nodes nd ON nd.id = c.node_id
			WHERE c.id = $1 AND c.user_id = $2
		`, sourceID, actor.ID).Scan(&dateStr, &durationMin, &artifactRaw, &reflectionMd, &roadmapTitle, &nodeTitle)
		// 不存在或非当前用户记录时返回 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return docPayload{}, ErrNotFound
		}
		// 透传其他数据库错误。
		if err != nil {
			return docPayload{}, err
		}
		// 反序列化产出链接 JSON 数组，失败时保持空切片。
		artifacts := []string{}
		_ = json.Unmarshal(artifactRaw, &artifacts)
		// 解引用可选节点标题。
		nt := ""
		if nodeTitle != nil {
			nt = *nodeTitle
		}
		// 格式化打卡记录为 Markdown 文档标题与正文。
		title, md := BuildCheckinMarkdown(roadmapTitle, nt, dateStr, durationMin, artifacts, reflectionMd)
		// 保存打卡 ID 以便后续回写 promoted_doc_id。
		cid := sourceID
		return docPayload{
			title:      title,
			contentMd:  md,
			docType:    "tech_doc",
			tags:       []string{"打卡"},
			sourceType: "checkin",
			checkinID:  &cid,
		}, nil

	case SourceQuiz:
		// 声明接收节点自测题关联查询结果的字段。
		var (
			contentMd    string
			modelName    string
			createdAt    time.Time
			roadmapTitle string
			nodeTitle    string
		)
		// 查询当前用户的自测题及关联路线图、节点信息。
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT q.content_md, q.model_name, q.created_at, r.title, n.title
			FROM roadmap_node_quizzes q
			JOIN roadmaps r ON r.id = q.roadmap_id
			JOIN roadmap_nodes n ON n.id = q.node_id
			WHERE q.id = $1 AND q.user_id = $2
		`, sourceID, actor.ID).Scan(&contentMd, &modelName, &createdAt, &roadmapTitle, &nodeTitle)
		// 不存在或非当前用户记录时返回 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return docPayload{}, ErrNotFound
		}
		// 透传其他数据库错误。
		if err != nil {
			return docPayload{}, err
		}
		// 格式化自测题为 FAQ 类型的 Markdown 载荷。
		title, md := BuildQuizMarkdown(roadmapTitle, nodeTitle, modelName, createdAt.Format("2006-01-02 15:04"), contentMd)
		return docPayload{
			title:      title,
			contentMd:  md,
			docType:    "faq",
			tags:       []string{"自测"},
			sourceType: "roadmap",
		}, nil

	case SourceInbox:
		// 声明接收单条闪念查询结果的字段。
		var (
			contentMd string
			tags      []string
			ocrText   *string
		)
		// 查询当前用户的单条闪念内容、标签与可选 OCR 文本。
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT content_md, tags, ocr_text FROM inbox_items WHERE id = $1 AND user_id = $2
		`, sourceID, actor.ID).Scan(&contentMd, &tags, &ocrText)
		// 不存在或非当前用户记录时返回 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return docPayload{}, ErrNotFound
		}
		// 透传其他数据库错误。
		if err != nil {
			return docPayload{}, err
		}
		// 解引用可选 OCR 文本。
		ocr := ""
		if ocrText != nil {
			ocr = *ocrText
		}
		// 提取正文首行并剥离 Markdown 标题符号作为默认标题。
		firstLine := strings.TrimSpace(strings.TrimLeft(strings.Split(strings.TrimSpace(contentMd), "\n")[0], "# "))
		// 按 Unicode 字符数截断标题，最长保留 48 个字符。
		if len([]rune(firstLine)) > 48 {
			firstLine = string([]rune(firstLine)[:48])
		}
		// 首行为空时回退为按日期命名的默认标题。
		if firstLine == "" {
			firstLine = "闪念同步 " + time.Now().Format("2006-01-02")
		}
		// 复用批量闪念拼装函数生成单条闪念 Markdown 正文。
		body := BuildInboxBatchMarkdown(firstLine, []inboxBrief{{id: sourceID, contentMd: contentMd, tags: tags, ocrText: ocr}})
		return docPayload{
			title:      firstLine,
			contentMd:  body,
			docType:    "faq",
			tags:       tags,
			sourceType: "manual",
		}, nil

	case SourceQAConversation:
		// 查询当前用户的问答会话标题，缺省回退为默认文案。
		var convTitle string
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT COALESCE(title, 'AI 问答记录') FROM qa_conversations WHERE id = $1 AND user_id = $2
		`, sourceID, actor.ID).Scan(&convTitle)
		// 不存在或非当前用户会话时返回 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return docPayload{}, ErrNotFound
		}
		// 透传其他数据库错误。
		if err != nil {
			return docPayload{}, err
		}
		// 按时间升序读取该会话下的全部消息及引用信息。
		rows, err := s.rt.Pool().Query(ctx, `
			SELECT role, content_md, citations FROM qa_messages
			WHERE conversation_id = $1 ORDER BY created_at ASC
		`, sourceID)
		if err != nil {
			return docPayload{}, err
		}
		// 确保函数返回前关闭结果集。
		defer rows.Close()
		// 逐条解析消息及可选 citations JSON 数组。
		msgs := []qaBrief{}
		for rows.Next() {
			var m qaBrief
			var rawCit []byte
			// 扫描消息角色、正文与原始引用 JSON 字节。
			if err := rows.Scan(&m.role, &m.contentMd, &rawCit); err != nil {
				return docPayload{}, err
			}
			// 仅在引用 JSON 非空时尝试反序列化。
			if len(rawCit) > 0 {
				_ = json.Unmarshal(rawCit, &m.citations)
			}
			msgs = append(msgs, m)
		}
		// 格式化整段 AI 问答会话为 FAQ Markdown 载荷。
		return docPayload{
			title:      convTitle,
			contentMd:  BuildQAConversationMarkdown(convTitle, msgs),
			docType:    "faq",
			tags:       []string{"AI问答"},
			sourceType: "manual",
		}, nil

	case SourceQAMessage:
		// 声明接收单条问答消息及其所属会话信息的字段。
		var (
			convID    uuid.UUID
			role      string
			contentMd string
			rawCit    []byte
			createdAt time.Time
		)
		// 联表校验消息所属会话归当前用户所有并读取消息内容。
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT m.conversation_id, m.role, m.content_md, m.citations, m.created_at
			FROM qa_messages m
			JOIN qa_conversations c ON c.id = m.conversation_id
			WHERE m.id = $1 AND c.user_id = $2
		`, sourceID, actor.ID).Scan(&convID, &role, &contentMd, &rawCit, &createdAt)
		// 不存在或非当前用户消息时返回 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return docPayload{}, ErrNotFound
		}
		// 透传其他数据库错误。
		if err != nil {
			return docPayload{}, err
		}
		// 若选中消息为助手回答，尝试向前回溯最近一条用户提问作为上下文标题与问题。
		var question string
		if role == "assistant" {
			_ = s.rt.Pool().QueryRow(ctx, `
				SELECT content_md FROM qa_messages
				WHERE conversation_id = $1 AND role = 'user' AND created_at <= $2
				ORDER BY created_at DESC LIMIT 1
			`, convID, createdAt).Scan(&question)
		}
		// 反序列化引用来源列表。
		cits := []qaCitation{}
		if len(rawCit) > 0 {
			_ = json.Unmarshal(rawCit, &cits)
		}
		// 格式化单条问答对为 FAQ Markdown 载荷。
		title, md := BuildQAMessageMarkdown(question, contentMd, cits)
		return docPayload{
			title:      title,
			contentMd:  md,
			docType:    "faq",
			tags:       []string{"AI问答"},
			sourceType: "manual",
		}, nil
	}
	// 不支持按文档方式同步的源类型返回 ErrInvalid。
	return docPayload{}, ErrInvalid
}

// syncToDocument 将文档、打卡、自测、闪念或 AI 问答同步创建/更新为目标团队文档。
func (s *Service) syncToDocument(ctx context.Context, actor space.Actor, in SyncInput, existingLink *linkRow) (SyncResult, error) {
	// 加载源资源对应的统一文档载荷。
	payload, err := s.loadDocSourcePayload(ctx, actor, in.SourceKind, in.SourceID)
	if err != nil {
		return SyncResult{}, err
	}
	// 确定目标团队空间 ID 与最终标题（未指定时继承源标题）。
	targetSpaceID := *in.TargetSpaceID
	title := strings.TrimSpace(in.TargetTitle)
	if title == "" {
		title = payload.title
	}
	// 确定最终文档类型（未指定时继承源类型）并校验合法性。
	docType := strings.TrimSpace(in.TargetDocType)
	if docType == "" {
		docType = payload.docType
	}
	if !ValidateDocType(docType) {
		return SyncResult{}, ErrInvalid
	}

	// 计算原始正文哈希用于冲突检测。
	sourceHash := ComputeHash(payload.contentMd)
	// 将正文引用的附件复制到目标空间并改写 Markdown 附件链接。
	rewritten, copied, warnings, err := s.assets.CloneMarkdownAssets(ctx, actor, targetSpaceID, payload.contentMd)
	if err != nil {
		return SyncResult{}, err
	}
	// 计算改写后正文的哈希，作为同步基线存入映射表。
	targetHash := ComputeHash(rewritten)
	// 构造写入 documents.source_meta 的同步来源元数据。
	meta, _ := json.Marshal(map[string]any{
		"origin":      "team_sync",
		"source_kind": in.SourceKind,
		"source_id":   in.SourceID.String(),
	})

	// 计算自动同步开关取值：优先请求覆盖值，其次沿用已有映射设置，默认 false。
	autoSync := false
	if existingLink != nil {
		autoSync = existingLink.autoSync
	}
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}

	// 记录最终写入的目标文档 ID，区分更新已有文档与创建新文档分支。
	var targetDocID uuid.UUID
	if in.ExistingTargetID != nil && *in.ExistingTargetID != uuid.Nil {
		// 读取已有目标文档并校验访问权限。
		existing, err := s.docs.Get(ctx, actor, *in.ExistingTargetID)
		if err != nil {
			return SyncResult{}, mapDomainErr(err)
		}
		// 若已有目标文档位于其他空间，需再次确认该空间为可写团队空间并更新 targetSpaceID。
		if existing.SpaceID != targetSpaceID {
			if _, err := s.requireWritableTeamSpace(ctx, actor, existing.SpaceID); err != nil {
				return SyncResult{}, err
			}
			targetSpaceID = existing.SpaceID
		}
		// 存在历史同步基线时检测目标是否被独立修改，有冲突且未强制覆盖则拦截。
		if existingLink != nil && existingLink.lastSyncedHash != "" {
			state := ComputeSyncState(sourceHash, existingLink.lastSyncedHash, ComputeHash(existing.ContentMd), false)
			if state == "conflict" && !in.ForceOverwrite {
				return SyncResult{}, ErrSyncConflict
			}
		}
		// 若请求要求发布或目标原本已处于发布状态，则同步后需执行发布。
		shouldPublish := in.Publish || existing.Status == "published"
		// 对公开空间或待发布内容执行敏感信息扫描。
		if err := s.checkPublicSecretScan(ctx, targetSpaceID, existing.Visibility, title, rewritten, shouldPublish, in.BypassSecretScan); err != nil {
			return SyncResult{}, err
		}
		// 更新目标文档标题、正文、frontmatter 与标签。
		if _, err := s.docs.Update(ctx, actor, existing.ID, doc.UpdateInput{
			Title:            &title,
			ContentMd:        &rewritten,
			Frontmatter:      payload.frontmatter,
			Tags:             payload.tags,
			BypassSecretScan: in.BypassSecretScan,
		}); err != nil {
			return SyncResult{}, mapDomainErr(err)
		}
		// 需要发布时调用发布接口，支持传入绕过扫描标记。
		if shouldPublish {
			if _, err := s.docs.PublishWithOptions(ctx, actor, existing.ID, in.BypassSecretScan); err != nil {
				return SyncResult{}, mapDomainErr(err)
			}
		}
		// 回写文档来源类型与同步源元数据。
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = $2, source_meta = $3::jsonb WHERE id = $1`, existing.ID, payload.sourceType, string(meta))
		targetDocID = existing.ID
	} else {
		// 创建前若需发布或空间为公开，先执行敏感信息扫描。
		if err := s.checkPublicSecretScan(ctx, targetSpaceID, nil, title, rewritten, in.Publish, in.BypassSecretScan); err != nil {
			return SyncResult{}, err
		}
		// 在目标团队空间创建新文档。
		created, err := s.docs.Create(ctx, actor, targetSpaceID, doc.CreateInput{
			ParentID:    in.TargetParentID,
			IsFolder:    false,
			Title:       title,
			DocType:     docType,
			ContentMd:   rewritten,
			Frontmatter: payload.frontmatter,
		})
		if err != nil {
			return SyncResult{}, mapDomainErr(err)
		}
		// 源载荷含标签时尽力更新到新建文档。
		if len(payload.tags) > 0 {
			_, _ = s.docs.Update(ctx, actor, created.ID, doc.UpdateInput{Tags: payload.tags})
		}
		// 回写新建文档的来源类型与同步源元数据。
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = $2, source_meta = $3::jsonb WHERE id = $1`, created.ID, payload.sourceType, string(meta))
		// 请求要求直接发布时立即执行发布流程。
		if in.Publish {
			if _, err := s.docs.PublishWithOptions(ctx, actor, created.ID, in.BypassSecretScan); err != nil {
				return SyncResult{}, mapDomainErr(err)
			}
		}
		targetDocID = created.ID
	}

	// 若源资源为学习打卡，则把生成的团队文档 ID 回写至打卡表。
	if payload.checkinID != nil {
		_, _ = s.rt.Pool().Exec(ctx, `
			UPDATE learning_checkins SET promoted_doc_id = $3
			WHERE id = $1 AND user_id = $2
		`, *payload.checkinID, actor.ID, targetDocID)
	}

	// 记录 targetHash（已改写 URL 后的正文哈希），确保目标未再编辑时不会误判冲突。
	linkID, err := s.upsertLink(ctx, actor.ID, in.SourceKind, in.SourceID, TargetDocument, targetDocID, targetSpaceID, autoSync, targetHash)
	if err != nil {
		return SyncResult{}, err
	}
	// 加载最新映射记录以构造返回视图。
	lr, err := s.loadOwnedLink(ctx, actor.ID, linkID)
	if err != nil {
		return SyncResult{}, err
	}
	// 返回同步映射视图、复制附件统计、告警信息及目标文档 ID。
	return SyncResult{
		Link:            s.hydrateLink(ctx, actor, lr, targetHash),
		CopiedAssets:    copied,
		Warnings:        warnings,
		TargetCreatedID: targetDocID,
	}, nil
}

// roadmapNodeSnapshot 表示学习路线图中单个节点的序列化快照。
type roadmapNodeSnapshot struct {
	// title 节点标题，同时作为幂等合并时的匹配键之一。
	title string
	// goalMd 可选的学习目标 Markdown 说明。
	goalMd *string
	// difficulty 节点难度级别标识。
	difficulty string
	// estimatedHours 可选的预估学习时长（单位：小时）。
	estimatedHours *float64
	// sortOrder 节点在阶段内的排序权重。
	sortOrder int
	// externalResources 外部参考资源 JSON 数组，为空时规范化为 []。
	externalResources json.RawMessage
}

// roadmapStageSnapshot 表示学习路线图中单个阶段的快照及其下属节点列表。
type roadmapStageSnapshot struct {
	// title 阶段标题，同时作为幂等合并时的匹配键。
	title string
	// description 可选的阶段说明文案。
	description *string
	// sortOrder 阶段在路线图中的排序权重。
	sortOrder int
	// estimatedHours 可选的阶段预估学习时长（单位：小时）。
	estimatedHours *float64
	// nodes 该阶段下包含的学习节点快照列表。
	nodes []roadmapNodeSnapshot
}

// roadmapSnapshot 表示完整学习路线图的结构化快照，用于同步与哈希对比。
type roadmapSnapshot struct {
	// spaceID 路线图所属空间 ID。
	spaceID uuid.UUID
	// ownerID 路线图创建者用户 ID。
	ownerID uuid.UUID
	// title 路线图标题。
	title string
	// description 可选的路线图描述。
	description *string
	// stages 按 sort_order 与标题排序的阶段列表。
	stages []roadmapStageSnapshot
	// unstaged 未归属任何阶段的游离节点列表。
	unstaged []roadmapNodeSnapshot
}

// hash 计算路线图标题、描述、阶段及所有节点的规范化 SHA-256 哈希。
func (rs roadmapSnapshot) hash() string {
	// 仅选取参与同步比较的业务字段进行 JSON 序列化。
	b, _ := json.Marshal(struct {
		Title    string
		Desc     *string
		Stages   []roadmapStageSnapshot
		Unstaged []roadmapNodeSnapshot
	}{Title: rs.title, Desc: rs.description, Stages: rs.stages, Unstaged: rs.unstaged})
	// 对序列化结果计算 SHA-256 摘要。
	return ComputeHash(string(b))
}

// loadRoadmapSnapshot 从数据库加载指定路线图的完整结构快照（含阶段与节点）。
func (s *Service) loadRoadmapSnapshot(ctx context.Context, roadmapID uuid.UUID) (roadmapSnapshot, error) {
	// 读取路线图主表基础信息。
	var rs roadmapSnapshot
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, owner_id, title, description FROM roadmaps WHERE id = $1
	`, roadmapID).Scan(&rs.spaceID, &rs.ownerID, &rs.title, &rs.description)
	// 主表不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return roadmapSnapshot{}, ErrNotFound
	}
	// 透传其他查询错误。
	if err != nil {
		return roadmapSnapshot{}, err
	}
	// 按排序字段和标题查询全部阶段记录。
	sRows, err := s.rt.Pool().Query(ctx, `
		SELECT id, title, description, sort_order, estimated_hours::float8
		FROM roadmap_stages WHERE roadmap_id = $1 ORDER BY sort_order, title
	`, roadmapID)
	if err != nil {
		return roadmapSnapshot{}, err
	}
	// 建立阶段 ID 到切片下标的映射，便于后续挂载节点。
	stageIdx := map[uuid.UUID]int{}
	rs.stages = []roadmapStageSnapshot{}
	for sRows.Next() {
		var id uuid.UUID
		var st roadmapStageSnapshot
		// 扫描单条阶段记录，失败时先关闭结果集再返回。
		if err := sRows.Scan(&id, &st.title, &st.description, &st.sortOrder, &st.estimatedHours); err != nil {
			sRows.Close()
			return roadmapSnapshot{}, err
		}
		// 初始化节点切片并登记下标索引。
		st.nodes = []roadmapNodeSnapshot{}
		stageIdx[id] = len(rs.stages)
		rs.stages = append(rs.stages, st)
	}
	// 阶段结果集读取完毕后立即关闭释放连接。
	sRows.Close()

	// 按排序字段和标题查询该路线图下的全部学习节点。
	nRows, err := s.rt.Pool().Query(ctx, `
		SELECT stage_id, title, goal_md, difficulty, estimated_hours::float8, sort_order, external_resources
		FROM roadmap_nodes WHERE roadmap_id = $1 ORDER BY sort_order, title
	`, roadmapID)
	if err != nil {
		return roadmapSnapshot{}, err
	}
	// 确保函数返回前关闭节点游标。
	defer nRows.Close()
	// 初始化未分阶段节点切片并逐条归类挂载。
	rs.unstaged = []roadmapNodeSnapshot{}
	for nRows.Next() {
		var stageID *uuid.UUID
		var n roadmapNodeSnapshot
		// 扫描节点核心字段与可选阶段外键。
		if err := nRows.Scan(&stageID, &n.title, &n.goalMd, &n.difficulty, &n.estimatedHours, &n.sortOrder, &n.externalResources); err != nil {
			return roadmapSnapshot{}, err
		}
		// 外部资源 JSON 为空时兜底为空数组字面量，保持哈希稳定。
		if len(n.externalResources) == 0 {
			n.externalResources = json.RawMessage(`[]`)
		}
		// 节点所属阶段存在于索引映射时挂载到对应阶段下。
		if stageID != nil {
			if idx, ok := stageIdx[*stageID]; ok {
				rs.stages[idx].nodes = append(rs.stages[idx].nodes, n)
				continue
			}
		}
		// 无阶段或阶段已不存在的节点归入 unstaged 列表。
		rs.unstaged = append(rs.unstaged, n)
	}
	// 返回快照并携带游标遍历错误（若有）。
	return rs, nRows.Err()
}

// syncRoadmap 在事务内将个人学习路线图创建或幂等合并到目标团队空间。
func (s *Service) syncRoadmap(ctx context.Context, actor space.Actor, in SyncInput, existingLink *linkRow) (SyncResult, error) {
	// 加载源路线图完整结构快照。
	src, err := s.loadRoadmapSnapshot(ctx, in.SourceID)
	if err != nil {
		return SyncResult{}, err
	}
	// 校验当前操作者具备源路线图所属空间的访问权限。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, src.spaceID); err != nil {
		return SyncResult{}, ErrNotFound
	}
	// 仅允许路线图所有者向团队空间同步。
	if src.ownerID != actor.ID {
		return SyncResult{}, ErrForbidden
	}

	// 计算目标空间 ID 与最终标题（空值时沿用源标题）。
	targetSpaceID := *in.TargetSpaceID
	title := strings.TrimSpace(in.TargetTitle)
	if title == "" {
		title = src.title
	}
	// 基于目标标题生成待比较的源快照副本及哈希。
	srcCopy := src
	srcCopy.title = title
	srcHash := srcCopy.hash()

	// 计算自动同步开关：请求覆盖优先，其次沿用已有映射，默认 false。
	autoSync := false
	if existingLink != nil {
		autoSync = existingLink.autoSync
	}
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}

	// 开启数据库事务以保证主表、阶段与节点合并的原子性。
	var targetRMID uuid.UUID
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	// 若中途出错或未提交则自动回滚事务。
	defer tx.Rollback(ctx)

	if in.ExistingTargetID != nil && *in.ExistingTargetID != uuid.Nil {
		// 更新已有目标路线图分支：先加载目标快照。
		targetRMID = *in.ExistingTargetID
		existing, err := s.loadRoadmapSnapshot(ctx, targetRMID)
		if err != nil {
			return SyncResult{}, err
		}
		// 若目标路线图属于另一空间，确认该空间为可写团队空间。
		if existing.spaceID != targetSpaceID {
			if _, err := s.requireWritableTeamSpace(ctx, actor, existing.spaceID); err != nil {
				return SyncResult{}, err
			}
			targetSpaceID = existing.spaceID
		}
		// 存在历史基线且目标发生独立修改时，未开启 ForceOverwrite 则返回冲突错误。
		if existingLink != nil && existingLink.lastSyncedHash != "" {
			if ComputeSyncState(srcHash, existingLink.lastSyncedHash, existing.hash(), false) == "conflict" && !in.ForceOverwrite {
				return SyncResult{}, ErrSyncConflict
			}
		}
		// 更新目标路线图标题、描述并标记为团队共享。
		if _, err := tx.Exec(ctx, `
			UPDATE roadmaps SET title = $2, description = $3, is_team_shared = true, updated_at = now()
			WHERE id = $1
		`, targetRMID, title, src.description); err != nil {
			return SyncResult{}, err
		}
	} else {
		// 新建团队路线图记录并记录 forked_from_id 指向源路线图。
		if err := tx.QueryRow(ctx, `
			INSERT INTO roadmaps (space_id, owner_id, title, description, forked_from_id, is_team_shared)
			VALUES ($1, $2, $3, $4, $5, true) RETURNING id
		`, targetSpaceID, actor.ID, title, src.description, in.SourceID).Scan(&targetRMID); err != nil {
			return SyncResult{}, err
		}
	}

	// 按标题幂等合并阶段与节点，避免破坏团队成员在已有节点上的学习进度。
	stageMap := map[string]uuid.UUID{}
	stRows, err := tx.Query(ctx, `SELECT id, title FROM roadmap_stages WHERE roadmap_id = $1`, targetRMID)
	if err != nil {
		return SyncResult{}, err
	}
	// 建立目标路线图已有阶段的「标题 -> ID」索引。
	for stRows.Next() {
		var id uuid.UUID
		var t string
		if err := stRows.Scan(&id, &t); err == nil {
			stageMap[t] = id
		}
	}
	// 关闭阶段游标以便继续执行事务内查询。
	stRows.Close()

	// nodeKey 生成由阶段 ID（可空）与节点标题组成的唯一合并键。
	nodeKey := func(stageID *uuid.UUID, title string) string {
		if stageID == nil {
			return "|" + title
		}
		return stageID.String() + "|" + title
	}
	// 建立目标路线图已有节点的「合并键 -> ID」索引。
	nodeMap := map[string]uuid.UUID{}
	ndRows, err := tx.Query(ctx, `SELECT id, stage_id, title FROM roadmap_nodes WHERE roadmap_id = $1`, targetRMID)
	if err != nil {
		return SyncResult{}, err
	}
	for ndRows.Next() {
		var id uuid.UUID
		var sid *uuid.UUID
		var t string
		if err := ndRows.Scan(&id, &sid, &t); err == nil {
			nodeMap[nodeKey(sid, t)] = id
		}
	}
	// 关闭节点游标以便后续执行写入。
	ndRows.Close()

	// upsertNode 在目标路线图中按合并键更新已有节点或插入新节点，保留原节点 ID 与学习进度。
	upsertNode := func(stageID *uuid.UUID, n roadmapNodeSnapshot) error {
		key := nodeKey(stageID, n.title)
		// 同阶段同名节点已存在时仅更新属性字段。
		if existingID, ok := nodeMap[key]; ok {
			_, err := tx.Exec(ctx, `
				UPDATE roadmap_nodes
				SET goal_md = $2, difficulty = $3, estimated_hours = $4, sort_order = $5, external_resources = $6
				WHERE id = $1
			`, existingID, n.goalMd, n.difficulty, n.estimatedHours, n.sortOrder, n.externalResources)
			return err
		}
		// 节点不存在时插入新节点记录。
		_, err := tx.Exec(ctx, `
			INSERT INTO roadmap_nodes (roadmap_id, stage_id, title, goal_md, difficulty, estimated_hours, sort_order, external_resources)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		`, targetRMID, stageID, n.title, n.goalMd, n.difficulty, n.estimatedHours, n.sortOrder, n.externalResources)
		return err
	}

	// 逐阶段幂等更新或插入阶段记录，并同步其下属全部节点。
	for _, st := range src.stages {
		var stageID uuid.UUID
		if existingID, ok := stageMap[st.title]; ok {
			// 同名阶段已存在则更新描述、排序和预估时长。
			stageID = existingID
			if _, err := tx.Exec(ctx, `
				UPDATE roadmap_stages SET description = $2, sort_order = $3, estimated_hours = $4
				WHERE id = $1
			`, stageID, st.description, st.sortOrder, st.estimatedHours); err != nil {
				return SyncResult{}, err
			}
		} else {
			// 同名阶段不存在则新建阶段并写入映射缓存。
			if err := tx.QueryRow(ctx, `
				INSERT INTO roadmap_stages (roadmap_id, title, description, sort_order, estimated_hours)
				VALUES ($1, $2, $3, $4, $5) RETURNING id
			`, targetRMID, st.title, st.description, st.sortOrder, st.estimatedHours).Scan(&stageID); err != nil {
				return SyncResult{}, err
			}
			stageMap[st.title] = stageID
		}
		// 幂等合并当前阶段下的所有节点。
		for _, n := range st.nodes {
			if err := upsertNode(&stageID, n); err != nil {
				return SyncResult{}, err
			}
		}
	}
	// 幂等合并未归属任何阶段的游离节点。
	for _, n := range src.unstaged {
		if err := upsertNode(nil, n); err != nil {
			return SyncResult{}, err
		}
	}

	// 提交路线图合并事务。
	if err := tx.Commit(ctx); err != nil {
		return SyncResult{}, err
	}

	// 事务提交后重新读取目标快照计算实际落库哈希作为同步基线。
	after, err := s.loadRoadmapSnapshot(ctx, targetRMID)
	afterHash := srcHash
	if err == nil {
		afterHash = after.hash()
	}
	// 写入或更新同步映射记录。
	linkID, err := s.upsertLink(ctx, actor.ID, SourceRoadmap, in.SourceID, TargetRoadmap, targetRMID, targetSpaceID, autoSync, afterHash)
	if err != nil {
		return SyncResult{}, err
	}
	// 重新加载映射记录并返回完整同步结果。
	lr, err := s.loadOwnedLink(ctx, actor.ID, linkID)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Link:            s.hydrateLink(ctx, actor, lr, afterHash),
		TargetCreatedID: targetRMID,
	}, nil
}

// snippetHash 使用 NUL 分隔符拼接代码/命令片段核心字段并计算 SHA-256 哈希。
func snippetHash(title, desc, lang, cat, cmd string) string {
	// 以 \x00 连接各字段避免不同字段边界拼接碰撞。
	return ComputeHash(strings.Join([]string{title, desc, lang, cat, cmd}, "\x00"))
}

// syncSnippet 将个人代码/命令片段同步创建或更新到目标团队空间。
func (s *Service) syncSnippet(ctx context.Context, actor space.Actor, in SyncInput, existingLink *linkRow) (SyncResult, error) {
	// 声明接收源片段记录查询结果的变量。
	var (
		srcSpaceID uuid.UUID
		ownerID    uuid.UUID
		title      string
		desc       *string
		lang       string
		cat        *string
		cmd        string
		tags       []string
	)
	// 从 code_snippets 表查询源片段完整字段。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, owner_id, title, description, language, category, command_template, tags
		FROM code_snippets WHERE id = $1
	`, in.SourceID).Scan(&srcSpaceID, &ownerID, &title, &desc, &lang, &cat, &cmd, &tags)
	// 源片段不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return SyncResult{}, ErrNotFound
	}
	// 透传其他数据库错误。
	if err != nil {
		return SyncResult{}, err
	}
	// 校验当前操作者有权访问源片段所在空间。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, srcSpaceID); err != nil {
		return SyncResult{}, ErrNotFound
	}
	// 仅允许片段所有者同步到团队空间。
	if ownerID != actor.ID {
		return SyncResult{}, ErrForbidden
	}
	// 处理目标标题与可空文本字段默认值。
	targetTitle := strings.TrimSpace(in.TargetTitle)
	if targetTitle == "" {
		targetTitle = title
	}
	descStr := ""
	if desc != nil {
		descStr = *desc
	}
	catStr := ""
	if cat != nil {
		catStr = *cat
	}
	// 计算源片段综合哈希、提取命令模板变量 Schema 并归一化空标签切片。
	srcHash := snippetHash(targetTitle, descStr, lang, catStr, cmd)
	varsJSON, _ := json.Marshal(snippet.ExtractVariables(cmd))
	if tags == nil {
		tags = []string{}
	}

	// 读取目标空间 ID 与自动同步开关（请求覆盖优先，其次沿用已有映射，默认 false）。
	targetSpaceID := *in.TargetSpaceID
	autoSync := false
	if existingLink != nil {
		autoSync = existingLink.autoSync
	}
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}

	// 区分更新已有团队片段与新建团队片段分支。
	var targetID uuid.UUID
	if in.ExistingTargetID != nil && *in.ExistingTargetID != uuid.Nil {
		// 查询目标片段现有字段，用于权限复核与冲突检测。
		targetID = *in.ExistingTargetID
		var tSpaceID uuid.UUID
		var tTitle, tCmd, tDesc, tLang, tCat string
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT space_id, title, command_template, COALESCE(description, ''), language, COALESCE(category, '')
			FROM code_snippets WHERE id = $1
		`, targetID).Scan(&tSpaceID, &tTitle, &tCmd, &tDesc, &tLang, &tCat)
		// 目标片段不存在时返回 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return SyncResult{}, ErrNotFound
		}
		// 透传其他查询错误。
		if err != nil {
			return SyncResult{}, err
		}
		// 若目标片段所属空间与入参不一致，复核目标空间为可写团队空间。
		if tSpaceID != targetSpaceID {
			if _, err := s.requireWritableTeamSpace(ctx, actor, tSpaceID); err != nil {
				return SyncResult{}, err
			}
			targetSpaceID = tSpaceID
		}
		// 存在同步基线且目标已被独立修改时，未开启强制覆盖则返回冲突错误。
		if existingLink != nil && existingLink.lastSyncedHash != "" {
			if ComputeSyncState(srcHash, existingLink.lastSyncedHash, snippetHash(tTitle, tDesc, tLang, tCat, tCmd), false) == "conflict" && !in.ForceOverwrite {
				return SyncResult{}, ErrSyncConflict
			}
		}
		// 全量覆盖更新目标片段的展示字段、命令模板、变量 Schema 与标签。
		if _, err := s.rt.Pool().Exec(ctx, `
			UPDATE code_snippets
			SET title = $2, description = $3, language = $4, category = $5,
			    command_template = $6, variables_schema = $7, tags = $8, updated_at = now()
			WHERE id = $1
		`, targetID, targetTitle, desc, lang, cat, cmd, varsJSON, tags); err != nil {
			return SyncResult{}, err
		}
	} else {
		// 在目标团队空间新建代码/命令片段并返回新主键 ID。
		if err := s.rt.Pool().QueryRow(ctx, `
			INSERT INTO code_snippets (space_id, owner_id, title, description, language, category, command_template, variables_schema, tags)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id
		`, targetSpaceID, actor.ID, targetTitle, desc, lang, cat, cmd, varsJSON, tags).Scan(&targetID); err != nil {
			return SyncResult{}, err
		}
	}

	// 写入或更新片段同步映射，基线哈希为 srcHash。
	linkID, err := s.upsertLink(ctx, actor.ID, SourceSnippet, in.SourceID, TargetSnippet, targetID, targetSpaceID, autoSync, srcHash)
	if err != nil {
		return SyncResult{}, err
	}
	// 加载最新映射记录并返回完整视图。
	lr, err := s.loadOwnedLink(ctx, actor.ID, linkID)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Link:            s.hydrateLink(ctx, actor, lr, srcHash),
		TargetCreatedID: targetID,
	}, nil
}

// templateHash 使用 NUL 分隔符拼接文档模板名称、类型与正文并计算 SHA-256 哈希。
func templateHash(name, docType, content string) string {
	// 以 \x00 连接字段避免边界混淆产生哈希碰撞。
	return ComputeHash(strings.Join([]string{name, docType, content}, "\x00"))
}

// syncTemplate 将个人文档模板及其引用的附件同步创建或更新到目标团队空间。
func (s *Service) syncTemplate(ctx context.Context, actor space.Actor, in SyncInput, existingLink *linkRow) (SyncResult, error) {
	// 声明接收源文档模板查询结果的变量。
	var (
		srcSpaceID  *uuid.UUID
		ownerID     uuid.UUID
		name        string
		docType     string
		contentMd   string
		frontmatter json.RawMessage
	)
	// 从 document_templates 表查询源模板核心字段。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, owner_id, name, doc_type, content_md, frontmatter
		FROM document_templates WHERE id = $1
	`, in.SourceID).Scan(&srcSpaceID, &ownerID, &name, &docType, &contentMd, &frontmatter)
	// 模板不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return SyncResult{}, ErrNotFound
	}
	// 透传其他查询错误。
	if err != nil {
		return SyncResult{}, err
	}
	// 仅允许模板所有者向团队空间推送。
	if ownerID != actor.ID {
		return SyncResult{}, ErrForbidden
	}
	// 源模板绑定空间时校验当前操作者具备访问权限。
	if srcSpaceID != nil {
		if _, _, err := s.spaces.ResolveAccess(ctx, actor, *srcSpaceID); err != nil {
			return SyncResult{}, ErrNotFound
		}
	}
	// 处理目标模板名称（缺省沿用原名）并兜底空 frontmatter。
	targetName := strings.TrimSpace(in.TargetTitle)
	if targetName == "" {
		targetName = name
	}
	if len(frontmatter) == 0 {
		frontmatter = json.RawMessage(`{}`)
	}
	// 复制模板正文引用的附件到目标空间并改写 Markdown 附件链接。
	targetSpaceID := *in.TargetSpaceID
	rewritten, copied, warnings, err := s.assets.CloneMarkdownAssets(ctx, actor, targetSpaceID, contentMd)
	if err != nil {
		return SyncResult{}, err
	}
	// 基于目标名称、类型与改写后正文计算同步基线哈希。
	targetHash := templateHash(targetName, docType, rewritten)

	// 计算自动同步开关取值：请求覆盖优先，其次沿用已有映射，默认 false。
	autoSync := false
	if existingLink != nil {
		autoSync = existingLink.autoSync
	}
	if in.AutoSync != nil {
		autoSync = *in.AutoSync
	}

	// 区分更新已有团队模板与新建团队模板分支。
	var targetID uuid.UUID
	if in.ExistingTargetID != nil && *in.ExistingTargetID != uuid.Nil {
		// 查询目标模板现有元数据与正文，注意系统内置模板（space_id 为 NULL）禁止作为同步目标。
		targetID = *in.ExistingTargetID
		var tSpaceID *uuid.UUID
		var tName, tType, tContent string
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT space_id, name, doc_type, content_md FROM document_templates WHERE id = $1
		`, targetID).Scan(&tSpaceID, &tName, &tType, &tContent)
		if errors.Is(err, pgx.ErrNoRows) || tSpaceID == nil {
			return SyncResult{}, ErrNotFound
		}
		if err != nil {
			return SyncResult{}, err
		}
		// 若目标模板所属空间与入参不一致，复核其为可写团队空间。
		if *tSpaceID != targetSpaceID {
			if _, err := s.requireWritableTeamSpace(ctx, actor, *tSpaceID); err != nil {
				return SyncResult{}, err
			}
			targetSpaceID = *tSpaceID
		}
		// 存在历史基线且目标已被独立修改时，未开启强制覆盖则返回冲突错误。
		if existingLink != nil && existingLink.lastSyncedHash != "" {
			if ComputeSyncState(targetHash, existingLink.lastSyncedHash, templateHash(tName, tType, tContent), false) == "conflict" && !in.ForceOverwrite {
				return SyncResult{}, ErrSyncConflict
			}
		}
		// 更新目标模板名称、文档类型、改写后正文与 frontmatter。
		if _, err := s.rt.Pool().Exec(ctx, `
			UPDATE document_templates SET name = $2, doc_type = $3, content_md = $4, frontmatter = $5
			WHERE id = $1
		`, targetID, targetName, docType, rewritten, frontmatter); err != nil {
			return SyncResult{}, err
		}
	} else {
		// 在目标团队空间新建文档模板记录并返回主键 ID。
		if err := s.rt.Pool().QueryRow(ctx, `
			INSERT INTO document_templates (space_id, owner_id, name, doc_type, content_md, frontmatter)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id
		`, targetSpaceID, actor.ID, targetName, docType, rewritten, frontmatter).Scan(&targetID); err != nil {
			return SyncResult{}, err
		}
	}

	// 写入或更新模板同步映射记录。
	linkID, err := s.upsertLink(ctx, actor.ID, SourceTemplate, in.SourceID, TargetTemplate, targetID, targetSpaceID, autoSync, targetHash)
	if err != nil {
		return SyncResult{}, err
	}
	// 加载最新映射记录并返回包含附件统计与告警信息的同步结果。
	lr, err := s.loadOwnedLink(ctx, actor.ID, linkID)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Link:            s.hydrateLink(ctx, actor, lr, targetHash),
		CopiedAssets:    copied,
		Warnings:        warnings,
		TargetCreatedID: targetID,
	}, nil
}

// templateHashWithRewritten 读取模板当前名称与类型，并结合改写后的附件正文计算模板哈希。
func templateHashWithRewritten(ctx context.Context, s *Service, templateID uuid.UUID, rewrittenContent string) string {
	var name, docType string
	// 查询失败时降级为仅对改写后正文计算哈希。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT name, doc_type FROM document_templates WHERE id = $1`, templateID).Scan(&name, &docType); err != nil {
		return ComputeHash(rewrittenContent)
	}
	// 正常按名称、类型、改写后正文计算组合哈希。
	return templateHash(name, docType, rewrittenContent)
}

// currentSourceHash 计算源资源当前的内容哈希，并对文档/模板一并返回原始 Markdown 正文。
func (s *Service) currentSourceHash(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID) (string, string) {
	// 按源资源类型查询对应表并计算当前哈希。
	switch sourceKind {
	case SourceRoadmap:
		// 路线图使用结构化快照哈希，不返回正文。
		snap, err := s.loadRoadmapSnapshot(ctx, sourceID)
		if err != nil {
			return "", ""
		}
		return snap.hash(), ""
	case SourceSnippet:
		// 代码/命令片段使用字段组合哈希，不返回正文。
		var title, desc, lang, cat, cmd string
		if err := s.rt.Pool().QueryRow(ctx, `
			SELECT title, COALESCE(description, ''), language, COALESCE(category, ''), command_template
			FROM code_snippets WHERE id = $1
		`, sourceID).Scan(&title, &desc, &lang, &cat, &cmd); err != nil {
			return "", ""
		}
		return snippetHash(title, desc, lang, cat, cmd), ""
	case SourceTemplate:
		// 文档模板计算综合哈希并返回原始正文供目标空间附件链接重算。
		var name, docType, content string
		if err := s.rt.Pool().QueryRow(ctx, `
			SELECT name, doc_type, content_md FROM document_templates WHERE id = $1
		`, sourceID).Scan(&name, &docType, &content); err != nil {
			return "", ""
		}
		return templateHash(name, docType, content), content
	default:
		// 文档及衍生文档类源加载统一载荷，返回正文哈希与原始正文。
		payload, err := s.loadDocSourcePayload(ctx, actor, sourceKind, sourceID)
		if err != nil {
			return "", ""
		}
		return ComputeHash(payload.contentMd), payload.contentMd
	}
}

// upsertLink 按 (source_kind, source_id, target_kind, target_id) 幂等写入或更新同步映射。
func (s *Service) upsertLink(ctx context.Context, ownerID uuid.UUID, sourceKind string, sourceID uuid.UUID, targetKind string, targetID, targetSpaceID uuid.UUID, autoSync bool, lastHash string) (uuid.UUID, error) {
	var id uuid.UUID
	// 冲突时更新目标空间、自动同步开关、最新同步哈希与同步时间戳，并返回映射 ID。
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO team_sync_links (
			source_kind, source_id, owner_id, target_kind, target_id,
			target_space_id, auto_sync, last_synced_hash, last_synced_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT (source_kind, source_id, target_kind, target_id)
		DO UPDATE SET target_space_id = EXCLUDED.target_space_id,
		              auto_sync = EXCLUDED.auto_sync,
		              last_synced_hash = EXCLUDED.last_synced_hash,
		              last_synced_at = now()
		RETURNING id
	`, sourceKind, sourceID, ownerID, targetKind, targetID, targetSpaceID, autoSync, lastHash).Scan(&id)
	return id, err
}

// loadOwnedLink 按主键 ID 与所有者 ID 查询单条同步映射行及其目标空间名称。
func (s *Service) loadOwnedLink(ctx context.Context, ownerID, linkID uuid.UUID) (linkRow, error) {
	var r linkRow
	// 联表获取目标空间名称并严格限定 owner_id 归属。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT l.id, l.source_kind, l.source_id, l.owner_id, l.target_kind, l.target_id,
		       l.target_space_id, COALESCE(sp.name, ''), l.auto_sync, l.last_synced_hash, l.last_synced_at
		FROM team_sync_links l
		LEFT JOIN spaces sp ON sp.id = l.target_space_id
		WHERE l.id = $1 AND l.owner_id = $2
	`, linkID, ownerID).Scan(
		&r.id, &r.sourceKind, &r.sourceID, &r.ownerID, &r.targetKind, &r.targetID,
		&r.targetSpaceID, &r.targetSpace, &r.autoSync, &r.lastSyncedHash, &r.lastSyncedAt,
	)
	// 未找到记录或归属不匹配时统一返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return linkRow{}, ErrNotFound
	}
	return r, err
}

// checkPublicSecretScan 在内容对外公开或即将发布至公开空间时执行敏感信息/密钥扫描拦截。
func (s *Service) checkPublicSecretScan(ctx context.Context, spaceID uuid.UUID, docVis *string, title, content string, publishing, bypass bool) error {
	// 非发布操作且文档本身非 public 可见性时跳过公开扫描。
	if !publishing && (docVis == nil || *docVis != space.VisPublic) {
		return nil
	}
	// 查询目标空间默认可见性与空间策略配置 JSON。
	var spaceVis string
	var rawSettings []byte
	if err := s.rt.Pool().QueryRow(ctx, `SELECT visibility, settings FROM spaces WHERE id = $1`, spaceID).Scan(&spaceVis, &rawSettings); err != nil {
		return err
	}
	// 若文档指定了显式可见性则覆盖空间默认可见性。
	effVis := spaceVis
	if docVis != nil && *docVis != "" {
		effVis = *docVis
	}
	// 最终生效可见性非 public 时无需拦截。
	if effVis != space.VisPublic {
		return nil
	}
	// 空间策略未启用密钥扫描时直接放行。
	if !security.ParseSpacePolicy(rawSettings).SecretScanEnabled {
		return nil
	}
	// 拼接标题与正文执行敏感凭据扫描。
	res := security.Scan(title + "\n" + content)
	// 命中阻断级风险且未显式绕过时返回 SecretScanError。
	if res.HasBlockingFindings() && !bypass {
		return &doc.SecretScanError{Result: res}
	}
	// 未命中阻断项或已确认绕过，校验通过。
	return nil
}

// inboxBrief 表示用于拼装 Markdown 的单条闪念摘要信息。
type inboxBrief struct {
	// id 闪念记录主键 UUID。
	id uuid.UUID
	// contentMd 闪念 Markdown 正文。
	contentMd string
	// tags 闪念关联标签列表。
	tags []string
	// ocrText 可选的图片 OCR 识别文本，无图片或未识别时为空串。
	ocrText string
}

// qaCitation 表示 AI 回答中的单条参考来源引用元数据。
type qaCitation struct {
	// Index 引用序号（从 1 开始的展示编号）。
	Index int `json:"index"`
	// Title 参考文档标题。
	Title string `json:"title"`
	// HeadingPath 命中的文档章节标题路径，为空时省略括号显示。
	HeadingPath string `json:"heading_path"`
	// Snippet 命中的原文摘要片段。
	Snippet string `json:"snippet"`
}

// qaBrief 表示用于拼装 Markdown 的单条 AI 问答消息摘要。
type qaBrief struct {
	// role 消息角色，例如 user 或 assistant。
	role string
	// contentMd 消息 Markdown 正文。
	contentMd string
	// citations 助手回答附带的参考来源列表。
	citations []qaCitation
}

// BuildCheckinMarkdown 格式化单条学习打卡为可同步到团队空间的标题与 Markdown 正文。
func BuildCheckinMarkdown(roadmapTitle, nodeTitle, date string, durationMinutes int, artifacts []string, reflectionMd string) (string, string) {
	// 规范化打卡日期，为空时默认取当前日期。
	d := strings.TrimSpace(date)
	if d == "" {
		d = time.Now().Format("2006-01-02")
	}
	// 根据是否存在节点名称拼接文档标题。
	title := "学习打卡 · " + d
	if nt := strings.TrimSpace(nodeTitle); nt != "" {
		title = nt + " · 打卡 " + d
	}
	// 初始化 Markdown 标题行与元信息列表。
	lines := []string{"# " + title, ""}
	if rt := strings.TrimSpace(roadmapTitle); rt != "" {
		lines = append(lines, "- 路线图："+rt)
	}
	if nt := strings.TrimSpace(nodeTitle); nt != "" {
		lines = append(lines, "- 节点："+nt)
	}
	// 追加学习时长（分钟）。
	lines = append(lines, fmt.Sprintf("- 时长：%d 分钟", durationMinutes))
	// 逐条追加非空产出链接。
	for _, u := range artifacts {
		if trimmed := strings.TrimSpace(u); trimmed != "" {
			lines = append(lines, "- 产出："+trimmed)
		}
	}
	// 追加空行及学习心得正文（为空时输出占位文案）。
	lines = append(lines, "")
	if ref := strings.TrimSpace(reflectionMd); ref != "" {
		lines = append(lines, ref)
	} else {
		lines = append(lines, "（无心得备注）")
	}
	// 返回生成标题及换行拼接后的完整 Markdown。
	return title, strings.Join(lines, "\n")
}

// BuildQuizMarkdown 格式化单条节点自测题为可同步到团队空间的标题与 Markdown 正文。
func BuildQuizMarkdown(roadmapTitle, nodeTitle, modelName, createdAt, contentMd string) (string, string) {
	// 规范化节点标题，缺失时使用通用占位名称。
	nt := strings.TrimSpace(nodeTitle)
	if nt == "" {
		nt = "学习节点"
	}
	// 构造自测题文档标题并写入元信息块。
	title := nt + " · 自测题"
	lines := []string{"# " + title, ""}
	if rt := strings.TrimSpace(roadmapTitle); rt != "" {
		lines = append(lines, "- 路线图："+rt)
	}
	lines = append(lines, "- 节点："+nt)
	if m := strings.TrimSpace(modelName); m != "" {
		lines = append(lines, "- 生成模型："+m)
	}
	if c := strings.TrimSpace(createdAt); c != "" {
		lines = append(lines, "- 生成时间："+c)
	}
	// 空行后追加自测题正文并返回。
	lines = append(lines, "", strings.TrimSpace(contentMd))
	return title, strings.Join(lines, "\n")
}

// BuildInboxBatchMarkdown 将单条或多条闪念组装为文档正文（不移除原闪念）。
func BuildInboxBatchMarkdown(title string, items []inboxBrief) string {
	// 写入一级文档标题。
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(strings.TrimSpace(title))
	b.WriteString("\n\n")
	// 单条闪念直接输出正文与可选 OCR 二级章节，避免多余汇总列表。
	if len(items) == 1 {
		it := items[0]
		b.WriteString(strings.TrimSpace(it.contentMd))
		if strings.TrimSpace(it.ocrText) != "" {
			b.WriteString("\n\n## 图片 OCR\n\n")
			b.WriteString(strings.TrimSpace(it.ocrText))
		}
		return b.String()
	}
	// 多条闪念按无序列表汇总输出，OCR 文本作为缩进子项展示。
	b.WriteString("## 闪念记录汇总\n\n")
	for _, it := range items {
		b.WriteString("- ")
		b.WriteString(strings.TrimSpace(it.contentMd))
		b.WriteString("\n")
		if strings.TrimSpace(it.ocrText) != "" {
			b.WriteString("  - OCR: ")
			b.WriteString(strings.TrimSpace(it.ocrText))
			b.WriteString("\n")
		}
	}
	// 返回拼装完成的 Markdown 字符串。
	return b.String()
}

// BuildQAConversationMarkdown 将整段 AI 问答会话格式化为团队 FAQ Markdown。
func BuildQAConversationMarkdown(convTitle string, msgs []qaBrief) string {
	// 规范化会话标题，为空时回退默认文案。
	var b strings.Builder
	title := strings.TrimSpace(convTitle)
	if title == "" {
		title = "AI 问答沉淀"
	}
	// 写入文档一级标题。
	b.WriteString("# ")
	b.WriteString(title)
	b.WriteString("\n\n")
	// 按消息顺序依次渲染提问与回答（含参考来源列表）。
	for _, m := range msgs {
		// 用户消息渲染为二级「提问」小节。
		if m.role == "user" {
			b.WriteString("## 提问\n\n")
			b.WriteString(strings.TrimSpace(m.contentMd))
			b.WriteString("\n\n")
			continue
		}
		// 非用户消息渲染为三级「回答」小节。
		b.WriteString("### 回答\n\n")
		b.WriteString(strings.TrimSpace(m.contentMd))
		b.WriteString("\n\n")
		// 存在引用来源时附加参考来源编号列表。
		if len(m.citations) > 0 {
			b.WriteString("**参考来源**\n\n")
			for _, c := range m.citations {
				fmt.Fprintf(&b, "- [%d] %s", c.Index, c.Title)
				if c.HeadingPath != "" {
					fmt.Fprintf(&b, " (%s)", c.HeadingPath)
				}
				b.WriteString("\n")
			}
			b.WriteString("\n")
		}
	}
	// 去除末尾多余空白后返回。
	return strings.TrimSpace(b.String())
}

// BuildQAMessageMarkdown 将单条 AI 回答与上一条提问格式化为团队 FAQ Markdown。
func BuildQAMessageMarkdown(question, answer string, citations []qaCitation) (string, string) {
	// 规范化提问文本，缺省时按当前日期生成默认标题。
	q := strings.TrimSpace(question)
	title := "AI 问答沉淀 " + time.Now().Format("2006-01-02")
	// 若存在提问，按最多 48 个 Unicode 字符截断作为文档标题。
	if q != "" {
		r := []rune(q)
		if len(r) > 48 {
			title = string(r[:48])
		} else {
			title = q
		}
	}
	// 写入一级标题、可选「问题」小节以及「解答」小节。
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(title)
	b.WriteString("\n\n")
	if q != "" {
		b.WriteString("## 问题\n\n")
		b.WriteString(q)
		b.WriteString("\n\n")
	}
	b.WriteString("## 解答\n\n")
	b.WriteString(strings.TrimSpace(answer))
	b.WriteString("\n")
	// 存在引用来源时附加「参考来源」二级小节。
	if len(citations) > 0 {
		b.WriteString("\n## 参考来源\n\n")
		for _, c := range citations {
			fmt.Fprintf(&b, "- [%d] %s", c.Index, c.Title)
			if c.HeadingPath != "" {
				fmt.Fprintf(&b, " (%s)", c.HeadingPath)
			}
			b.WriteString("\n")
		}
	}
	// 返回生成标题与去除尾随空白后的 Markdown 正文。
	return title, strings.TrimSpace(b.String())
}

// mapDomainErr 将 doc 与 space 领域错误映射为 teamsync 包统一的哨兵错误。
func mapDomainErr(err error) error {
	// 按语义折叠跨包错误，其余未知错误原样透传。
	switch {
	case errors.Is(err, doc.ErrNotFound), errors.Is(err, space.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, doc.ErrForbidden), errors.Is(err, space.ErrForbidden):
		return ErrForbidden
	case errors.Is(err, doc.ErrInvalid):
		return ErrInvalid
	default:
		return err
	}
}

// errorCode 将自动同步过程中产生的错误转换为稳定状态码字符串。
func errorCode(err error) string {
	// 优先识别结构化密钥扫描拦截错误，再匹配各类哨兵错误。
	var scanErr *doc.SecretScanError
	switch {
	case errors.As(err, &scanErr):
		return "SECRET_DETECTED"
	case errors.Is(err, ErrSyncConflict):
		return "SYNC_CONFLICT"
	case errors.Is(err, ErrTargetNotTeam):
		return "TARGET_NOT_TEAM"
	case errors.Is(err, ErrForbidden):
		return "FORBIDDEN"
	case errors.Is(err, ErrNotFound):
		return "NOT_FOUND"
	default:
		return "SYNC_FAILED"
	}
}
