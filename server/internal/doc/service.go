// Package doc 提供知识库目录树管理、文档草稿编辑、发布、回收站、保鲜复核及敏感信息扫描等核心领域服务。
package doc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 预定义文档领域哨兵错误，供上层 HTTP 处理器映射状态码与错误提示。
var (
	// ErrNotFound 表示目标文档不存在或当前操作者无权访问该文档所在空间。
	ErrNotFound        = errors.New("document not found")
	// ErrForbidden 表示当前操作者对目标文档或空间缺少所需的写权限或管理权限。
	ErrForbidden       = errors.New("forbidden")
	// ErrInvalid 表示文档参数非法（例如标题为空、类型/状态/可见性无效、父节点非法或操作对象不符合要求）。
	ErrInvalid         = errors.New("invalid document")
	// ErrConflict 表示生成唯一 slug 时多次发生数据库唯一约束冲突。
	ErrConflict        = errors.New("document conflict")
	// ErrVersionConflict 表示乐观锁编辑版本号不匹配，文档已被其他并发请求修改。
	ErrVersionConflict = errors.New("document version conflict")
)

// SecretScanError 表示文档在公开/发布/分享/导出前命中高或中危敏感信息。
type SecretScanError struct {
	// Result 保存敏感信息扫描器返回的详细命中结果与状态摘要。
	Result security.ScanResult
}

// Error 实现 error 接口，返回敏感信息阻断时的固定错误文本。
func (e *SecretScanError) Error() string {
	// 返回固定英文错误文案，避免将敏感命中明文泄露到错误字符串中。
	return "secret detected in document"
}

// StaleDocItem 表示待复核或已废弃文档清单项。
type StaleDocItem struct {
	// ID 是文档唯一标识。
	ID              uuid.UUID  `json:"id"`
	// SpaceID 是文档所属空间唯一标识。
	SpaceID         uuid.UUID  `json:"space_id"`
	// SpaceName 是文档所属空间名称，用于清单展示。
	SpaceName       string     `json:"space_name"`
	// Title 是文档标题。
	Title           string     `json:"title"`
	// Status 是文档状态（如 draft/in_review/approved/published/deprecated）。
	Status          string     `json:"status"`
	// ReviewCycleDays 是保鲜复核周期（单位：天），为空表示未启用周期复核。
	ReviewCycleDays *int32     `json:"review_cycle_days"`
	// LastVerifiedAt 是最近一次人工验证仍有效的时间，为空表示尚未验证。
	LastVerifiedAt  *time.Time `json:"last_verified_at"`
	// NextReviewAt 是下次应复核时间，为空表示没有计划复核时间。
	NextReviewAt    *time.Time `json:"next_review_at"`
	// SecretScanState 是敏感信息扫描状态（如 unchecked/clean/warning/bypassed）。
	SecretScanState string     `json:"secret_scan_state"`
}

// Indexer 抽象向量化任务入队与分块清理，避免 doc 包直接依赖 River Worker。
type Indexer interface {
	// EnqueueTx 在给定数据库事务内将指定文档的向量化索引任务加入异步队列；force 为 true 时忽略哈希判重强制重建。
	EnqueueTx(ctx context.Context, tx pgx.Tx, docID uuid.UUID, force bool) error
	// ClearChunksTx 在给定数据库事务内删除指定文档已生成的全部向量分块。
	ClearChunksTx(ctx context.Context, tx pgx.Tx, docID uuid.UUID) error
}

// Service 处理目录树与文档草稿。
type Service struct {
	// rt 提供数据库连接池、SQLC 查询器与运行时就绪状态。
	rt             *runtime.Runtime
	// spaces 用于解析操作者对目标空间的访问权限与空间元信息。
	spaces         *space.Service
	// indexer 可选，用于在同一事务中入队向量化任务或清理旧分块。
	indexer        Indexer
	// audit 可选，用于记录敏感信息扫描放行等安全审计事件。
	audit          *audit.Service
	// onPublicChange 可选回调，在公开空间文档变更后通知外部失效缓存。
	onPublicChange func(spaceSlug string)
}

// NewService 创建文档服务。
func NewService(rt *runtime.Runtime, spaces *space.Service) *Service {
	// 构造并返回绑定运行时与空间服务的基础文档服务实例。
	return &Service{rt: rt, spaces: spaces}
}

// SetIndexer 注入向量化入队适配器。
func (s *Service) SetIndexer(indexer Indexer) {
	// 保存外部注入的异步向量索引适配器引用。
	s.indexer = indexer
}

// SetAudit 注入审计日志服务。
func (s *Service) SetAudit(svc *audit.Service) {
	// 保存外部注入的审计日志服务引用。
	s.audit = svc
}

// SetOnPublicChange 注入公开文档变更回调，用于主动失效公开站 SSR / llms.txt 缓存。
func (s *Service) SetOnPublicChange(fn func(spaceSlug string)) {
	// 保存公开空间缓存失效回调函数。
	s.onPublicChange = fn
}

// invalidatePublicSpace 在指定空间为公开团队空间时触发缓存失效回调。
func (s *Service) invalidatePublicSpace(ctx context.Context, spaceID uuid.UUID) {
	// 回调函数、运行时或连接池任一为空时直接跳过，避免空指针或无意义的库查询。
	if s.onPublicChange == nil || s.rt == nil || s.rt.Pool() == nil {
		return
	}
	// 用于承接查询到的公开团队空间 slug。
	var slug string
	// 查询目标空间是否为公开可见的团队空间并读取其 slug；查询成功且非空时触发失效回调。
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT slug FROM spaces WHERE id = $1 AND space_type = 'team' AND visibility = 'public'
	`, spaceID).Scan(&slug); err == nil && slug != "" {
		// 通知外部按空间 slug 失效公开站缓存。
		s.onPublicChange(slug)
	}
}

// TreeNode 是目录树轻量节点。
type TreeNode struct {
	// ID 是节点（文档或文件夹）唯一标识。
	ID        uuid.UUID  `json:"id"`
	// ParentID 是父文件夹唯一标识，为空表示位于空间根目录。
	ParentID  *uuid.UUID `json:"parent_id"`
	// Title 是节点显示标题。
	Title     string     `json:"title"`
	// Slug 是节点在空间内唯一的 URL 标识。
	Slug      string     `json:"slug"`
	// DocType 是文档类型（rfc/tech_doc/faq/blog）。
	DocType   string     `json:"doc_type"`
	// IsFolder 标识节点是否为文件夹（true 为文件夹，false 为文档）。
	IsFolder  bool       `json:"is_folder"`
	// Status 是节点状态（draft/in_review/approved/published/deprecated）。
	Status    string     `json:"status"`
	// SortOrder 是同级排序权重，数值越小越靠前。
	SortOrder int32      `json:"sort_order"`
	// TreePath 是基于 ltree 编码的层级路径字符串。
	TreePath  string     `json:"tree_path"`
}

// Document 是文档详情。
type Document struct {
	// ID 是文档或文件夹唯一标识。
	ID          uuid.UUID       `json:"id"`
	// SpaceID 是所属空间唯一标识。
	SpaceID     uuid.UUID       `json:"space_id"`
	// ParentID 是父文件夹唯一标识，为空表示根目录节点。
	ParentID    *uuid.UUID      `json:"parent_id"`
	// Title 是文档标题。
	Title       string          `json:"title"`
	// Slug 是空间内唯一的 URL 别名。
	Slug        string          `json:"slug"`
	// DocType 是文档类型（rfc/tech_doc/faq/blog）。
	DocType     string          `json:"doc_type"`
	// IsFolder 标识该节点是否为文件夹。
	IsFolder    bool            `json:"is_folder"`
	// ContentMd 是 Markdown 格式的文档正文内容。
	ContentMd   string          `json:"content_md"`
	// Frontmatter 是 JSON 格式的文档前置元数据，空时默认 `{}`。
	Frontmatter json.RawMessage `json:"frontmatter"`
	// Tags 是文档标签列表。
	Tags        []string        `json:"tags"`
	// Status 是文档生命周期状态（draft/in_review/approved/published/deprecated）。
	Status      string          `json:"status"`
	// Visibility 是文档级可见性覆盖值（private/internal/link/public），为空表示继承空间可见性。
	Visibility  *string         `json:"visibility"`
	// OwnerID 是文档所有者用户标识。
	OwnerID       uuid.UUID       `json:"owner_id"`
	// ExcludeFromAI 标识是否将该文档排除在 AI 检索与向量化索引之外。
	ExcludeFromAI   bool            `json:"exclude_from_ai"`
	// IndexStatus 是向量索引状态（如 pending/excluded/indexed/failed）。
	IndexStatus     string          `json:"index_status"`
	// IndexError 是最近一次索引失败时的错误说明，为空表示无错误。
	IndexError      *string         `json:"index_error"`
	// ReviewCycleDays 是文档保鲜复核周期（单位：天），为空表示未设置。
	ReviewCycleDays *int32          `json:"review_cycle_days"`
	// LastVerifiedAt 是最近一次人工验证时间，为空表示从未验证。
	LastVerifiedAt  *time.Time      `json:"last_verified_at"`
	// NextReviewAt 是下次应复核时间，为空表示无计划复核。
	NextReviewAt    *time.Time      `json:"next_review_at"`
	// SecretScanState 是敏感信息扫描结果状态（如 unchecked/clean/warning/bypassed）。
	SecretScanState string          `json:"secret_scan_state"`
	// Stale 标识文档当前是否已废弃或超过下次复核时间。
	Stale           bool            `json:"stale"`
	// EditVersion 是文档乐观锁编辑版本号，由 enrichDocMeta 从库中补齐，默认 1。
	EditVersion     int             `json:"edit_version"`
	// Locale 是文档语言区域标识，由 enrichDocMeta 从库中补齐，默认 "zh-CN"。
	Locale          string          `json:"locale"`
}

// CreateInput 是新建文档或文件夹请求。
type CreateInput struct {
	// ParentID 是目标父文件夹唯一标识，为空表示在空间根目录创建。
	ParentID    *uuid.UUID      `json:"parent_id"`
	// IsFolder 指定新建节点是否为文件夹。
	IsFolder    bool            `json:"is_folder"`
	// Title 是新建文档或文件夹标题（去除首尾空白后不能为空）。
	Title       string          `json:"title"`
	// DocType 是文档类型，为空时默认使用 "tech_doc"。
	DocType     string          `json:"doc_type"`
	// ContentMd 是初始 Markdown 正文内容。
	ContentMd   string          `json:"content_md"`
	// Frontmatter 是初始 JSON 元数据，为空时默认填充 `{}`。
	Frontmatter json.RawMessage `json:"frontmatter"`
}

// UpdateInput 是保存草稿或移动节点请求。
type UpdateInput struct {
	// Title 是可选的新标题，非空且去除空白后非空时生效。
	Title       *string         `json:"title"`
	// ContentMd 是可选的新 Markdown 正文。
	ContentMd   *string         `json:"content_md"`
	// Frontmatter 是可选的新 JSON 元数据，长度大于 0 时覆盖旧值。
	Frontmatter json.RawMessage `json:"frontmatter"`
	// Tags 是可选的新标签列表，非 nil 时替换旧标签。
	Tags             []string        `json:"tags"`
	// Status 是可选的目标状态，需符合合法状态枚举；首次切为 published 会触发敏感信息扫描。
	Status           *string         `json:"status"`
	// Visibility 是可选的文档级可见性覆盖值，空串表示清除覆盖，public 会触发敏感信息扫描。
	Visibility       *string         `json:"visibility"`
	// ExcludeFromAI 是可选的 AI 索引排除开关。
	ExcludeFromAI    *bool           `json:"exclude_from_ai"`
	// ReviewCycleDays 是可选的保鲜复核周期（0 到 3650 天，0 表示关闭）。
	ReviewCycleDays  *int32          `json:"review_cycle_days"`
	// BypassSecretScan 指示敏感信息扫描命中阻断项时是否审计放行。
	BypassSecretScan bool            `json:"bypass_secret_scan"`
	// ParentID 是移动操作时的目标父文件夹唯一标识，为空表示移动到根目录。
	ParentID         *uuid.UUID      `json:"parent_id"`
	// SortOrder 是移动或重排操作时的目标排序权重。
	SortOrder        *int32          `json:"sort_order"`
	// Move 显式指示本次请求包含节点移动语义。
	Move             bool            `json:"move"`
	// ExpectedVersion 是乐观锁期望的 edit_version，不匹配时返回 ErrVersionConflict。
	ExpectedVersion  *int            `json:"expected_version"`
}

// Tree 返回空间目录树。
func (s *Service) Tree(ctx context.Context, actor space.Actor, spaceID uuid.UUID, docType string) ([]TreeNode, error) {
	// 校验当前操作者对目标空间具有可读访问权限。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, err
	}
	// 查询空间内全部未删除的文档与文件夹记录。
	rows, err := s.rt.Queries().ListSpaceDocuments(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	// 按查询结果数量预分配输出切片，减少扩容开销。
	out := make([]TreeNode, 0, len(rows))
	// 遍历空间节点并按 docType 过滤（保留所有文件夹以维持树形结构）。
	for _, row := range rows {
		// diagram 聚合视图仅保留 mindmap 与 flowchart 文档及文件夹。
		if docType == "diagram" {
			if !row.IsFolder && row.DocType != "mindmap" && row.DocType != "flowchart" {
				continue
			}
		} else if docType != "" && docType != "roadmap" && !row.IsFolder && row.DocType != docType {
			// 指定了具体 docType（且非 roadmap 聚合视图）时，跳过类型不匹配的普通文档。
			continue
		}
		// 转换为轻量目录树节点并追加到结果切片。
		out = append(out, toTreeNode(row))
	}
	// 按 SortOrder 升序、文件夹优先、标题字典序、TreePath 字典序执行稳定排序。
	sort.SliceStable(out, func(i, j int) bool {
		// 优先比较显式排序权重。
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		// 权重相同时将文件夹排在普通文档前面。
		if out[i].IsFolder != out[j].IsFolder {
			return out[i].IsFolder
		}
		// 同为文件夹或同为文档时按标题字典序排序。
		if out[i].Title != out[j].Title {
			return out[i].Title < out[j].Title
		}
		// 标题也相同时以层级路径保证全序稳定。
		return out[i].TreePath < out[j].TreePath
	})
	// 返回排序后的目录树节点列表。
	return out, nil
}

// isValidDocType 判断文档类型是否为系统支持的类型枚举。
func isValidDocType(v string) bool {
	// 允许 rfc、tech_doc、faq、blog、mindmap、flowchart 六种文档类型。
	return v == "rfc" || v == "tech_doc" || v == "faq" || v == "blog" || v == "mindmap" || v == "flowchart"
}

// isValidVisibility 判断文档可见性取值是否为系统支持的范围枚举。
func isValidVisibility(v string) bool {
	// 复用 space 包定义的私密、内部、链接与公开四种可见性常量校验。
	return v == space.VisPrivate || v == space.VisInternal || v == space.VisLink || v == space.VisPublic
}

// Create 新建文档或文件夹。
func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, input CreateInput) (Document, error) {
	// 解析当前操作者对目标空间的访问权限及成员身份。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return Document{}, err
	}
	// 校验操作者是否具备该空间的写入权限。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return Document{}, ErrForbidden
	}
	// 去除标题首尾空白并校验非空。
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return Document{}, ErrInvalid
	}
	// 未传入文档类型时默认设为 tech_doc。
	docType := input.DocType
	if docType == "" {
		docType = "tech_doc"
	}
	// 校验文档类型是否在允许枚举内。
	if !isValidDocType(docType) {
		return Document{}, ErrInvalid
	}
	// 预先生成新节点 UUID，同时用于主键与 ltree 路径标签。
	id := uuid.New()
	// 初始化父节点路径为空串，表示空间根目录。
	parentPath := ""
	// 初始化数据库可空 parent_id 为 NULL。
	var parentID pgtype.UUID
	// 若指定了父节点，则校验其存在于同一空间且为文件夹。
	if input.ParentID != nil {
		// 查询目标父节点记录。
		parent, err := s.rt.Queries().GetDocumentByID(ctx, *input.ParentID)
		// 父节点不存在、跨空间或不是文件夹时拒绝创建。
		if err != nil || parent.SpaceID != spaceID || !parent.IsFolder {
			return Document{}, ErrInvalid
		}
		// 记录父节点的 ltree 路径与有效 UUID。
		parentPath = parent.TreePath
		parentID = pgtype.UUID{Bytes: *input.ParentID, Valid: true}
	}
	// 取请求前置元数据，若为空则回退为空 JSON 对象字面量。
	frontmatter := input.Frontmatter
	if len(frontmatter) == 0 {
		frontmatter = []byte(`{}`)
	}
	// 构造同空间 slug 查重回调，供唯一 slug 生成器使用。
	exists := func(candidate string) (bool, error) {
		return s.rt.Queries().DocumentSlugExists(ctx, dbgen.DocumentSlugExistsParams{SpaceID: spaceID, Slug: candidate})
	}
	// 带 slug 唯一冲突重试地插入新文档记录（第 3 次尝试回退到随机后缀）。
	created, err := createDocumentWithRetry(
		func(attempt int) (string, error) {
			// 第 3 次重试（attempt == 2）直接生成带随机后缀的 slug 规避并发撞名。
			if attempt == 2 {
				prefix, _ := slugBase(title)
				return randomSlug(prefix, exists)
			}
			// 前两次按常规递增规则生成唯一 slug。
			return UniqueSlugE(title, exists)
		},
		func(slug string) (dbgen.Document, error) {
			// 调用 SQLC CreateDocument 写入文档初始草稿行。
			return s.rt.Queries().CreateDocument(ctx, dbgen.CreateDocumentParams{
				ID:          id,
				SpaceID:     spaceID,
				ParentID:    parentID,
				TreePath:    JoinPath(parentPath, LabelFromID(id)),
				SortOrder:   0,
				IsFolder:    input.IsFolder,
				Slug:        slug,
				Title:       title,
				DocType:     docType,
				ContentMd:   input.ContentMd,
				Frontmatter: frontmatter,
				Tags:        []string{},
				Status:      "draft",
				OwnerID:     actor.ID,
				CreatedBy:   actor.ID,
				UpdatedBy:   actor.ID,
			})
		},
	)
	// 创建失败时原样返回错误。
	if err != nil {
		return Document{}, err
	}
	// 将数据库模型转为对外 Document 响应结构。
	out := toDocument(created)
	// 补齐 edit_version 与 locale 等扩展元数据字段。
	s.enrichDocMeta(ctx, &out)
	// 返回新建文档详情。
	return out, nil
}

// isSlugUniqueViolation 判断错误是否为 PostgreSQL 针对 slug 的唯一约束冲突（错误码 23505）。
func isSlugUniqueViolation(err error) bool {
	// 解析底层 pgconn.PgError，检查错误码是否为 23505 且约束名为空或包含 slug。
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" &&
		(pgErr.ConstraintName == "" || strings.Contains(pgErr.ConstraintName, "slug"))
}

// createDocumentWithRetry 最多尝试 3 次生成 slug 并执行插入，仅对 slug 唯一冲突重试。
func createDocumentWithRetry(
	nextSlug func(attempt int) (string, error),
	insert func(slug string) (dbgen.Document, error),
) (dbgen.Document, error) {
	// 记录最近一次 slug 冲突错误，供全部重试耗尽时包装返回。
	var lastErr error
	// 最多执行 3 次插入尝试。
	for attempt := 0; attempt < 3; attempt++ {
		// 生成本次尝试使用的候选 slug。
		slug, err := nextSlug(attempt)
		if err != nil {
			return dbgen.Document{}, err
		}
		// 执行实际插入回调。
		created, err := insert(slug)
		if err == nil {
			// 插入成功立即返回创建的文档记录。
			return created, nil
		}
		// 非 slug 唯一约束冲突直接透传错误，不再重试。
		if !isSlugUniqueViolation(err) {
			return dbgen.Document{}, err
		}
		// 保存本次冲突错误并进入下一轮重试。
		lastErr = err
	}
	// 连续 3 次冲突后返回包装了 ErrConflict 的错误。
	return dbgen.Document{}, fmt.Errorf("%w: %w", ErrConflict, lastErr)
}

// Get 返回文档详情。
func (s *Service) Get(ctx context.Context, actor space.Actor, id uuid.UUID) (Document, error) {
	// 校验文档存在且操作者拥有所属空间读取权限。
	doc, err := s.loadReadable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	// 转换为对外文档模型。
	out := toDocument(doc)
	// 从数据库补齐乐观锁版本号与语言区域等元数据。
	s.enrichDocMeta(ctx, &out)
	// 返回完整文档详情。
	return out, nil
}

// Update 保存草稿或移动节点。
func (s *Service) Update(ctx context.Context, actor space.Actor, id uuid.UUID, input UpdateInput) (Document, error) {
	// 加载目标文档并校验操作者拥有写权限。
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	// 若请求携带移动标记、目标父节点或排序权重，则先执行树移动并重新加载最新记录。
	if input.Move || input.ParentID != nil || input.SortOrder != nil {
		// 调整节点父子关系、排序权重及后代 ltree 路径。
		if err := s.move(ctx, actor, current, input); err != nil {
			return Document{}, err
		}
		// 移动完成后重新读取文档，确保后续更新基于最新状态。
		current, err = s.rt.Queries().GetDocumentByID(ctx, id)
		if err != nil {
			return Document{}, err
		}
	}
	// 默认保留原标题；传入非空且去空白后非空的新标题时才覆盖。
	title := current.Title
	if input.Title != nil && strings.TrimSpace(*input.Title) != "" {
		title = strings.TrimSpace(*input.Title)
	}
	// 默认保留原正文；显式传入 ContentMd 时覆盖（允许清空为空串）。
	content := current.ContentMd
	if input.ContentMd != nil {
		content = *input.ContentMd
	}
	// 默认保留原前置元数据；传入非空 JSON 时覆盖。
	frontmatter := current.Frontmatter
	if len(input.Frontmatter) > 0 {
		frontmatter = input.Frontmatter
	}
	// 默认保留原标签列表；显式传入非 nil 切片时整体替换。
	tags := current.Tags
	if input.Tags != nil {
		tags = input.Tags
	}
	// 默认保留原可见性，并初始化本次扫描状态为空串。
	visibility := current.Visibility
	scanState := ""
	// 处理文档级可见性变更。
	if input.Visibility != nil {
		// 非空字符串时需属于合法可见性枚举。
		if *input.Visibility != "" && !isValidVisibility(*input.Visibility) {
			return Document{}, ErrInvalid
		}
		// 切换为 public 时必须通过敏感信息扫描（或带审计标记放行）。
		if *input.Visibility == "public" {
			state, err := s.enforceSecretScan(ctx, actor, current.SpaceID, current.ID, title+"\n"+content, input.BypassSecretScan)
			if err != nil {
				return Document{}, err
			}
			// 记录本次扫描结果状态，稍后落库。
			scanState = state
		}
		// 空串将 Valid 置为 false（清空覆盖值恢复继承空间），否则写入新值。
		visibility = pgtype.Text{String: *input.Visibility, Valid: *input.Visibility != ""}
	}
	// 预先校验状态字段变更与发布时的敏感信息扫描要求。
	if input.Status != nil {
		// 去除目标状态首尾空白并校验状态枚举合法性。
		nextStatus := strings.TrimSpace(*input.Status)
		if !isValidDocStatus(nextStatus) {
			return Document{}, ErrInvalid
		}
		// 由非 published 首次切换到 published 时执行敏感信息扫描。
		if nextStatus == "published" && current.Status != "published" {
			state, err := s.enforceSecretScan(ctx, actor, current.SpaceID, current.ID, title+"\n"+content, input.BypassSecretScan)
			if err != nil {
				return Document{}, err
			}
			// 记录本次扫描状态用于后续持久化。
			scanState = state
		}
	}
	// 初始化更新后的记录引用，并判断本次是否涉及标题或正文修改。
	updated := current
	contentChanged := input.Title != nil || input.ContentMd != nil
	// 当连接池可用且涉及内容修改或传入乐观锁版本时，走带版本号校验的更新路径。
	if s.rt.Pool() != nil && (contentChanged || input.ExpectedVersion != nil) {
		// 若调用方指定了期望版本号，则先读库校验当前 edit_version 是否一致。
		if input.ExpectedVersion != nil {
			var curVer int
			if vErr := s.rt.Pool().QueryRow(ctx, `SELECT edit_version FROM documents WHERE id = $1`, current.ID).Scan(&curVer); vErr == nil && curVer != *input.ExpectedVersion {
				return Document{}, ErrVersionConflict
			}
		}
		// 接收原子更新返回的最新 edit_version。
		var nextVer int
		// 标题或正文有变动时原子递增 edit_version，并在 SQL WHERE 中复核乐观锁条件。
		if contentChanged {
			err = s.rt.Pool().QueryRow(ctx, `
				UPDATE documents
				SET title = $2, content_md = $3, frontmatter = $4, tags = $5, visibility = $6, updated_by = $7, updated_at = now(),
				    edit_version = edit_version + 1
				WHERE id = $1 AND ($8::int IS NULL OR edit_version = $8)
				RETURNING edit_version
			`, current.ID, title, content, frontmatter, tags, visibility, actor.ID, input.ExpectedVersion).Scan(&nextVer)
			// 未命中行说明并发下版本号已变化，返回版本冲突错误。
			if errors.Is(err, pgx.ErrNoRows) {
				return Document{}, ErrVersionConflict
			}
			// 其他数据库错误直接返回。
			if err != nil {
				return Document{}, err
			}
			// 重新查询完整更新后的文档行。
			updated, err = s.rt.Queries().GetDocumentByID(ctx, current.ID)
			if err != nil {
				return Document{}, err
			}
		} else {
			// 未变更标题与正文时使用 SQLC 更新元数据字段，不递增 edit_version。
			updated, err = s.rt.Queries().UpdateDocumentContent(ctx, dbgen.UpdateDocumentContentParams{
				ID:          current.ID,
				Title:       title,
				ContentMd:   content,
				Frontmatter: frontmatter,
				Tags:        tags,
				Visibility:  visibility,
				UpdatedBy:   actor.ID,
			})
			if err != nil {
				return Document{}, err
			}
		}
	} else {
		// 连接池不可用或既未改内容也未传版本号时，直接调用 SQLC 更新内容与元数据。
		updated, err = s.rt.Queries().UpdateDocumentContent(ctx, dbgen.UpdateDocumentContentParams{
			ID:          current.ID,
			Title:       title,
			ContentMd:   content,
			Frontmatter: frontmatter,
			Tags:        tags,
			Visibility:  visibility,
			UpdatedBy:   actor.ID,
		})
		if err != nil {
			return Document{}, err
		}
	}
	// 若请求包含状态变更且与当前状态不同，则同步更新文档表与向量分块表状态。
	if input.Status != nil {
		nextStatus := strings.TrimSpace(*input.Status)
		if nextStatus != current.Status {
			// 更新文档主表 status 字段。
			if _, err := s.rt.Pool().Exec(ctx, `UPDATE documents SET status = $2 WHERE id = $1`, updated.ID, nextStatus); err != nil {
				return Document{}, err
			}
			// 同步更新关联分块的 doc_status（忽略分块同步的次要错误）。
			_, _ = s.rt.Pool().Exec(ctx, `UPDATE document_chunks SET doc_status = $2 WHERE document_id = $1`, updated.ID, nextStatus)
			// 更新内存对象中的状态字段以反映最新值。
			updated.Status = nextStatus
		}
	}
	// 若本次执行了敏感信息扫描，则将扫描状态持久化到文档记录。
	if scanState != "" {
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET secret_scan_state = $2 WHERE id = $1`, updated.ID, scanState)
		updated.SecretScanState = scanState
	}
	// 若传入了保鲜复核周期，则校验并同步文档与分块的下次复核时间。
	if input.ReviewCycleDays != nil {
		updated, err = s.setReviewCycle(ctx, updated, *input.ReviewCycleDays)
		if err != nil {
			return Document{}, err
		}
	}
	// 若传入的 AI 排除标记与原值不同，则更新排除状态并清理或重排索引。
	if input.ExcludeFromAI != nil && *input.ExcludeFromAI != current.ExcludeFromAi {
		updated, err = s.setExcludeFromAI(ctx, actor, updated, *input.ExcludeFromAI)
		if err != nil {
			return Document{}, err
		}
	}
	// 转换响应模型并补齐扩展元数据。
	out := toDocument(updated)
	s.enrichDocMeta(ctx, &out)
	// 返回更新后的文档详情。
	return out, nil
}

// enrichDocMeta 从数据库补齐 Document 的 edit_version 与 locale 字段（缺省回退为 1 与 "zh-CN"）。
func (s *Service) enrichDocMeta(ctx context.Context, doc *Document) {
	// 目标指针为空时直接返回。
	if doc == nil {
		return
	}
	// 若版本号未初始化则默认设为 1。
	if doc.EditVersion == 0 {
		doc.EditVersion = 1
	}
	// 若语言区域未初始化则默认设为简体中文 zh-CN。
	if doc.Locale == "" {
		doc.Locale = "zh-CN"
	}
	// 运行时或连接池未就绪时跳过数据库查询，保留默认值。
	if s.rt == nil || s.rt.Pool() == nil {
		return
	}
	// 定义临时变量接收查询结果。
	var ver int
	var loc string
	// 从 documents 表读取最新 edit_version 与 locale（带空值兜底）。
	if err := s.rt.Pool().QueryRow(ctx, `SELECT COALESCE(edit_version, 1), COALESCE(locale, 'zh-CN') FROM documents WHERE id = $1`, doc.ID).Scan(&ver, &loc); err == nil {
		// 写入库中版本号。
		doc.EditVersion = ver
		// 仅当库中 locale 非空时覆盖默认值。
		if loc != "" {
			doc.Locale = loc
		}
	}
}

// enforceSecretScan 根据空间策略执行敏感信息扫描；命中阻断项时可依据 bypass 记录审计并放行，否则落库 warning 并返回 SecretScanError。
func (s *Service) enforceSecretScan(ctx context.Context, actor space.Actor, spaceID, docID uuid.UUID, text string, bypass bool) (string, error) {
	// 无数据库连接池时默认视为 clean 放行（便于轻量测试或降级场景）。
	if s.rt.Pool() == nil {
		return "clean", nil
	}
	// 读取目标空间的原始 JSON 设置。
	var rawSettings []byte
	if err := s.rt.Pool().QueryRow(ctx, `SELECT settings FROM spaces WHERE id = $1`, spaceID).Scan(&rawSettings); err != nil {
		return "", err
	}
	// 空间未开启敏感信息扫描策略时返回 unchecked 并直接放行。
	if !security.ParseSpacePolicy(rawSettings).SecretScanEnabled {
		return "unchecked", nil
	}
	// 对标题与正文拼接文本执行敏感信息扫描。
	res := security.Scan(text)
	// 未命中高/中危阻断项时返回 clean。
	if !res.HasBlockingFindings() {
		return "clean", nil
	}
	// 调用方显式要求审计放行时记录告警日志与安全审计事件，并返回 bypassed。
	if bypass {
		// 输出结构化告警日志，不打印敏感明文内容。
		slog.Warn("secret scan bypassed with audit", "user_id", actor.ID, "doc_id", docID, "finding_count", len(res.Findings))
		// 取操作者 ID 指针以写入审计日志 ActorID。
		aid := actor.ID
		// 记录敏感信息扫描被放行的安全审计事件。
		s.audit.Record(ctx, audit.Entry{
			ActorID:      &aid,
			ActorRole:    actor.GlobalRole,
			Category:     "security",
			Action:       "security.secret_scan_bypass",
			ResourceType: "document",
			ResourceID:   docID.String(),
			Outcome:      audit.OutcomeSuccess,
			Summary:      fmt.Sprintf("文档敏感信息扫描被审计放行（命中 %d 项）", len(res.Findings)),
			Details:      map[string]any{"finding_count": len(res.Findings), "source": "document"},
		})
		// 返回 bypassed 状态标识放行成功。
		return "bypassed", nil
	}
	// 未放行时将文档扫描状态标记为 warning（忽略更新错误以优先返回阻断结果）。
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET secret_scan_state = 'warning' WHERE id = $1`, docID)
	// 返回 warning 状态与携带扫描详情的 SecretScanError。
	return "warning", &SecretScanError{Result: res}
}

// setReviewCycle 在事务内更新文档的保鲜复核周期，并重算且同步文档与向量分块的 next_review_at。
func (s *Service) setReviewCycle(ctx context.Context, doc dbgen.Document, days int32) (dbgen.Document, error) {
	// 校验复核周期在 0 至 3650 天（约 10 年）范围内，0 表示关闭。
	if days < 0 || days > 3650 {
		return dbgen.Document{}, ErrInvalid
	}
	// 初始化待落库的周期与下次复核时间指针（默认 nil 表示清空）。
	var (
		cyclePtr *int32
		nextPtr  *time.Time
	)
	// 周期大于 0 时基于最近验证时间（若无则取当前时间）计算下次复核时间。
	if days > 0 {
		// 绑定周期值指针。
		cyclePtr = &days
		// 默认以当前时间为基准。
		base := time.Now()
		// 若文档已有最近验证时间，则以该时间作为计算基准。
		if doc.LastVerifiedAt.Valid {
			base = doc.LastVerifiedAt.Time
		}
		// 基准时间加上周期天数得到下次复核时间。
		t := base.Add(time.Duration(days) * 24 * time.Hour)
		nextPtr = &t
	}
	// 开启数据库事务以保证文档表与分块表一致更新。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return dbgen.Document{}, err
	}
	// 函数退出前若未提交则自动回滚。
	defer tx.Rollback(ctx)
	// 更新 documents 表的复核周期与下次复核时间。
	if _, err := tx.Exec(ctx, `UPDATE documents SET review_cycle_days = $2, next_review_at = $3 WHERE id = $1`, doc.ID, cyclePtr, nextPtr); err != nil {
		return dbgen.Document{}, err
	}
	// 同步更新 document_chunks 表的 doc_next_review_at 供 RAG 检索实时感知保鲜期。
	if _, err := tx.Exec(ctx, `UPDATE document_chunks SET doc_next_review_at = $2 WHERE document_id = $1`, doc.ID, nextPtr); err != nil {
		return dbgen.Document{}, err
	}
	// 提交事务。
	if err := tx.Commit(ctx); err != nil {
		return dbgen.Document{}, err
	}
	// 重新读取并返回最新文档记录。
	return s.rt.Queries().GetDocumentByID(ctx, doc.ID)
}

// Scan 对文档执行按需 Secret Scanning（不修改正文，不回传明文）。
func (s *Service) Scan(ctx context.Context, actor space.Actor, id uuid.UUID) (security.ScanResult, error) {
	// 校验文档存在且操作者拥有读取权限。
	current, err := s.loadReadable(ctx, actor, id)
	if err != nil {
		return security.ScanResult{}, err
	}
	// 对标题与正文拼接内容执行敏感信息扫描。
	res := security.Scan(current.Title + "\n" + current.ContentMd)
	// 连接池可用时将最新扫描状态回写到 documents 表。
	if s.rt.Pool() != nil {
		_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET secret_scan_state = $2 WHERE id = $1`, current.ID, res.State)
	}
	// 返回不含敏感明文的扫描结果。
	return res, nil
}

// VerifyFreshness 一键「验证仍有效」：刷新 last_verified_at、重算 next_review_at 并同步分块保鲜时间。
func (s *Service) VerifyFreshness(ctx context.Context, actor space.Actor, id uuid.UUID, reviewCycleDays *int32) (Document, error) {
	// 校验文档存在且操作者拥有写权限。
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	// 默认沿用文档当前的复核周期配置。
	cycle := current.ReviewCycleDays
	// 若调用方同时传入了新的复核周期，则校验范围并覆盖。
	if reviewCycleDays != nil {
		// 周期必须在 0 到 3650 天之间。
		if *reviewCycleDays < 0 || *reviewCycleDays > 3650 {
			return Document{}, ErrInvalid
		}
		// 传入 0 表示清除周期设置；否则设为新值。
		if *reviewCycleDays == 0 {
			cycle = pgtype.Int4{}
		} else {
			cycle = pgtype.Int4{Int32: *reviewCycleDays, Valid: true}
		}
	}
	// 取当前时间作为本次人工验证时间。
	now := time.Now()
	// 初始化可空的下次复核时间与周期指针。
	var nextPtr *time.Time
	var cyclePtr *int32
	// 启用正数复核周期时基于当前验证时间计算下次复核时间。
	if cycle.Valid && cycle.Int32 > 0 {
		v := cycle.Int32
		cyclePtr = &v
		t := now.Add(time.Duration(v) * 24 * time.Hour)
		nextPtr = &t
	}
	// 开启数据库事务原子更新文档与分块保鲜字段。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Document{}, err
	}
	// 异常退出时自动回滚事务。
	defer tx.Rollback(ctx)
	// 更新 documents 表的验证时间、复核周期、下次复核时间及更新者元数据。
	if _, err := tx.Exec(ctx, `
		UPDATE documents
		SET last_verified_at = $2, review_cycle_days = $3, next_review_at = $4, updated_by = $5, updated_at = now()
		WHERE id = $1
	`, current.ID, now, cyclePtr, nextPtr, actor.ID); err != nil {
		return Document{}, err
	}
	// 同步更新向量分块表的 doc_next_review_at。
	if _, err := tx.Exec(ctx, `UPDATE document_chunks SET doc_next_review_at = $2 WHERE document_id = $1`, current.ID, nextPtr); err != nil {
		return Document{}, err
	}
	// 提交事务。
	if err := tx.Commit(ctx); err != nil {
		return Document{}, err
	}
	// 重新读取最新文档记录。
	updated, err := s.rt.Queries().GetDocumentByID(ctx, current.ID)
	if err != nil {
		return Document{}, err
	}
	// 若所属空间为公开团队空间，触发外部缓存失效。
	s.invalidatePublicSpace(ctx, updated.SpaceID)
	// 转换并返回最新文档模型。
	return toDocument(updated), nil
}

// Deprecate 标记文档为 deprecated 并同步更新分块状态，令 RAG 立即告警。
func (s *Service) Deprecate(ctx context.Context, actor space.Actor, id uuid.UUID) (Document, error) {
	// 校验文档存在且操作者拥有写权限。
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	// 开启事务同步更新文档主表与向量分块表状态。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Document{}, err
	}
	// 未提交退出时自动回滚。
	defer tx.Rollback(ctx)
	// 将文档状态置为 deprecated 并刷新更新者与时间戳。
	if _, err := tx.Exec(ctx, `UPDATE documents SET status = 'deprecated', updated_by = $2, updated_at = now() WHERE id = $1`, current.ID, actor.ID); err != nil {
		return Document{}, err
	}
	// 同步将文档关联的向量分块标记为 deprecated，使检索回答立即发出过期警示。
	if _, err := tx.Exec(ctx, `UPDATE document_chunks SET doc_status = 'deprecated' WHERE document_id = $1`, current.ID); err != nil {
		return Document{}, err
	}
	// 提交事务。
	if err := tx.Commit(ctx); err != nil {
		return Document{}, err
	}
	// 重新读取最新文档记录。
	updated, err := s.rt.Queries().GetDocumentByID(ctx, current.ID)
	if err != nil {
		return Document{}, err
	}
	// 若所属空间为公开团队空间，触发缓存失效回调。
	s.invalidatePublicSpace(ctx, updated.SpaceID)
	// 转换并返回已废弃的文档详情。
	return toDocument(updated), nil
}

// ListStale 返回当前用户有权限访问的已过期或已废弃文档清单。
func (s *Service) ListStale(ctx context.Context, actor space.Actor) ([]StaleDocItem, error) {
	// 查询当前用户可访问空间内所有未删除、非文件夹且非他人私密的已废弃或超期未复核文档（按复核时间升序最多 100 条）。
	rows, err := s.rt.Pool().Query(ctx, `
		WITH accessible_spaces AS (
			SELECT sp.id, sp.name
			FROM spaces sp
			LEFT JOIN space_members sm ON sm.space_id = sp.id AND sm.user_id = $1
			WHERE (sp.space_type = 'personal' AND sp.owner_id = $1)
			   OR (sp.space_type = 'team' AND (sm.user_id IS NOT NULL OR sp.visibility IN ('internal', 'public')))
		)
		SELECT d.id, d.space_id, a.name, d.title, d.status, d.review_cycle_days,
		       d.last_verified_at, d.next_review_at, d.secret_scan_state
		FROM documents d
		JOIN accessible_spaces a ON a.id = d.space_id
		WHERE d.deleted_at IS NULL
		  AND d.is_folder = false
		  AND (d.visibility IS NULL OR d.visibility <> 'private' OR d.owner_id = $1)
		  AND (d.status = 'deprecated' OR (d.next_review_at IS NOT NULL AND d.next_review_at < now()))
		ORDER BY d.next_review_at ASC NULLS LAST, d.updated_at DESC
		LIMIT 100
	`, actor.ID)
	if err != nil {
		return nil, err
	}
	// 确保函数返回前关闭查询结果集以释放连接。
	defer rows.Close()

	// 初始化空切片（而非 nil），保证 JSON 序列化为 []。
	out := []StaleDocItem{}
	// 逐行扫描待复核文档记录。
	for rows.Next() {
		// 声明当前行的输出结构体。
		var item StaleDocItem
		// 按 SELECT 列顺序扫描字段。
		if err := rows.Scan(
			&item.ID, &item.SpaceID, &item.SpaceName, &item.Title, &item.Status,
			&item.ReviewCycleDays, &item.LastVerifiedAt, &item.NextReviewAt, &item.SecretScanState,
		); err != nil {
			return nil, err
		}
		// 追加到结果切片。
		out = append(out, item)
	}
	// 返回扫描结果与遍历期间可能出现的游标错误。
	return out, rows.Err()
}

// setExcludeFromAI 在事务内切换文档的 AI 索引排除开关，按需清理旧分块或重新入队向量化任务。
func (s *Service) setExcludeFromAI(ctx context.Context, actor space.Actor, current dbgen.Document, exclude bool) (dbgen.Document, error) {
	// 开启数据库事务确保分块清理、状态更新与任务入队保持原子性。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return dbgen.Document{}, err
	}
	// 未提交退出时自动回滚事务。
	defer tx.Rollback(ctx)

	// 默认将索引状态置为待重建（pending）。
	status := "pending"
	// 若排除 AI 检索，则置为 excluded 并立即删除既有向量分块。
	if exclude {
		status = "excluded"
		// 优先委托注入的 Indexer 在事务内清理分块；未注入时直接执行 DELETE SQL 兜底。
		if s.indexer != nil {
			if err := s.indexer.ClearChunksTx(ctx, tx, current.ID); err != nil {
				return dbgen.Document{}, err
			}
		} else {
			if _, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE document_id = $1`, current.ID); err != nil {
				return dbgen.Document{}, err
			}
		}
	}
	// 更新 documents 表的排除开关、索引状态并清空历史索引错误信息。
	if _, err := tx.Exec(ctx, `
		UPDATE documents
		SET exclude_from_ai = $2, index_status = $3, index_error = NULL, updated_by = $4, updated_at = now()
		WHERE id = $1
	`, current.ID, exclude, status, actor.ID); err != nil {
		return dbgen.Document{}, err
	}
	// 若恢复参与 AI 且文档当前已发布、同时注入了 Indexer，则强制重新入队向量化任务。
	if !exclude && current.Status == "published" && s.indexer != nil {
		if err := s.indexer.EnqueueTx(ctx, tx, current.ID, true); err != nil {
			return dbgen.Document{}, err
		}
	}
	// 提交事务。
	if err := tx.Commit(ctx); err != nil {
		return dbgen.Document{}, err
	}
	// 重新读取并返回更新后的文档记录。
	return s.rt.Queries().GetDocumentByID(ctx, current.ID)
}

// Delete 软删除节点及其子树。
func (s *Service) Delete(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	// 校验文档存在且操作者拥有写权限。
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return err
	}
	// 调用 SQLC SoftDeleteDocumentTree 按空间与 ltree 前缀软删除当前节点及其全部后代。
	err = s.rt.Queries().SoftDeleteDocumentTree(ctx, dbgen.SoftDeleteDocumentTreeParams{
		UpdatedBy: actor.ID,
		SpaceID:   current.SpaceID,
		TreePath:  current.TreePath,
	})
	// 软删除成功后若属公开团队空间则失效外部缓存。
	if err == nil {
		s.invalidatePublicSpace(ctx, current.SpaceID)
	}
	// 返回软删除执行错误（成功时为 nil）。
	return err
}

// TrashItem 描述回收站中的已软删除文档或文件夹。
type TrashItem struct {
	// ID 是被软删除节点的唯一标识。
	ID        uuid.UUID  `json:"id"`
	// SpaceID 是节点所属空间唯一标识。
	SpaceID   uuid.UUID  `json:"space_id"`
	// ParentID 是原父文件夹标识，为空表示原位于根目录。
	ParentID  *uuid.UUID `json:"parent_id"`
	// Title 是节点标题。
	Title     string     `json:"title"`
	// Slug 是节点被删除前保留的 URL 标识。
	Slug      string     `json:"slug"`
	// DocType 是文档类型（rfc/tech_doc/faq/blog）。
	DocType   string     `json:"doc_type"`
	// IsFolder 标识节点是否为文件夹。
	IsFolder  bool       `json:"is_folder"`
	// DeletedAt 是节点被移入回收站的软删除时间戳。
	DeletedAt time.Time  `json:"deleted_at"`
}

// ListTrash 返回指定空间回收站中已软删除的文档与文件夹。
func (s *Service) ListTrash(ctx context.Context, actor space.Actor, spaceID uuid.UUID) ([]TrashItem, error) {
	// 解析操作者对目标空间的访问权限，无权或不存在时统一返回 ErrNotFound 避免信息泄露。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return nil, ErrNotFound
	}
	// 查看回收站要求至少具备空间写权限。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return nil, ErrForbidden
	}
	// 查询空间下 deleted_at 非空的节点，按删除时间倒序最多返回 200 条。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, space_id, parent_id, title, slug, doc_type, is_folder, deleted_at
		FROM documents
		WHERE space_id = $1 AND deleted_at IS NOT NULL
		ORDER BY deleted_at DESC
		LIMIT 200
	`, spaceID)
	if err != nil {
		return nil, err
	}
	// 函数结束时关闭游标释放连接。
	defer rows.Close()
	// 初始化非 nil 空切片以便序列化为 JSON 空数组。
	out := []TrashItem{}
	// 逐行扫描回收站条目。
	for rows.Next() {
		var item TrashItem
		var parentID pgtype.UUID
		// 扫描回收站节点字段。
		if err := rows.Scan(&item.ID, &item.SpaceID, &parentID, &item.Title, &item.Slug, &item.DocType, &item.IsFolder, &item.DeletedAt); err != nil {
			return nil, err
		}
		// 将 pgtype.UUID 转换为可空 *uuid.UUID。
		item.ParentID = uuidPtr(parentID)
		// 追加到返回列表。
		out = append(out, item)
	}
	// 返回回收站清单与游标错误。
	return out, rows.Err()
}

// Restore 从回收站恢复已软删除文档及其子树，并处理同空间活跃 slug 冲突。
func (s *Service) Restore(ctx context.Context, actor space.Actor, id uuid.UUID) (Document, error) {
	// 声明用于接收目标节点恢复前元数据的变量。
	var (
		spaceID  uuid.UUID
		treePath string
		slug     string
		parentID pgtype.UUID
		deleted  *time.Time
	)
	// 直接查询目标节点（包含已软删除记录）。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, tree_path::text, slug, parent_id, deleted_at
		FROM documents WHERE id = $1
	`, id).Scan(&spaceID, &treePath, &slug, &parentID, &deleted)
	// 未找到记录时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return Document{}, ErrNotFound
	}
	// 其他查询错误原样返回。
	if err != nil {
		return Document{}, err
	}
	// 若节点当前未处于软删除状态，则幂等地按读取详情流程返回。
	if deleted == nil {
		return s.Get(ctx, actor, id)
	}
	// 校验操作者对目标空间具备访问与写权限。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return Document{}, ErrNotFound
	}
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return Document{}, ErrForbidden
	}

	// 开启事务原子执行父指针修复、slug 去冲突、子树恢复与索引入队。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Document{}, err
	}
	// 未提交退出时自动回滚。
	defer tx.Rollback(ctx)

	// 若原父节点已不存在或仍在回收站中，则将恢复节点挂回空间根目录以免成为孤儿。
	if parentID.Valid {
		var parentDeleted *time.Time
		if pErr := tx.QueryRow(ctx, `SELECT deleted_at FROM documents WHERE id = $1`, uuid.UUID(parentID.Bytes)).Scan(&parentDeleted); pErr != nil || parentDeleted != nil {
			_, _ = tx.Exec(ctx, `UPDATE documents SET parent_id = NULL WHERE id = $1`, id)
		}
	}
	// 检查同空间内是否已存在使用相同 slug 的未删除文档。
	var conflict bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM documents WHERE space_id = $1 AND slug = $2 AND deleted_at IS NULL AND id <> $3)`, spaceID, slug, id).Scan(&conflict)
	// 存在 slug 冲突时追加 -restored- 与 ID 前 6 位作为新 slug 避免唯一约束失败。
	if conflict {
		newSlug := fmt.Sprintf("%s-restored-%s", slug, id.String()[:6])
		if _, err := tx.Exec(ctx, `UPDATE documents SET slug = $2 WHERE id = $1`, id, newSlug); err != nil {
			return Document{}, err
		}
	}
	// 按 ltree 子树匹配批量清除当前节点及其后代的 deleted_at，并返回恢复节点的索引判定字段。
	rows, err := tx.Query(ctx, `
		UPDATE documents
		SET deleted_at = NULL, updated_by = $3, updated_at = now()
		WHERE space_id = $1 AND tree_path <@ $2::ltree AND deleted_at IS NOT NULL
		RETURNING id, is_folder, exclude_from_ai
	`, spaceID, treePath, actor.ID)
	if err != nil {
		return Document{}, err
	}
	// 收集需要重新触发向量化的非文件夹且未排除 AI 的文档 ID。
	var toReindex []uuid.UUID
	for rows.Next() {
		var rid uuid.UUID
		var isFolder, exclude bool
		// 扫描返回行并在失败时主动关闭游标避免连接占用。
		if err := rows.Scan(&rid, &isFolder, &exclude); err != nil {
			rows.Close()
			return Document{}, err
		}
		// 仅对普通文档且允许参与 AI 的节点入队重索引。
		if !isFolder && !exclude {
			toReindex = append(toReindex, rid)
		}
	}
	// 提前关闭结果集，避免后续在同一事务连接上执行 EnqueueTx 时发生连接忙错误。
	rows.Close()
	if err := rows.Err(); err != nil {
		return Document{}, err
	}
	// 若注入了 Indexer，则在事务内逐个为恢复文档入队向量化任务（非强制，忽略入队次要错误）。
	if s.indexer != nil {
		for _, rid := range toReindex {
			_ = s.indexer.EnqueueTx(ctx, tx, rid, false)
		}
	}
	// 提交恢复事务。
	if err := tx.Commit(ctx); err != nil {
		return Document{}, err
	}
	// 若属公开团队空间，触发外部缓存失效。
	s.invalidatePublicSpace(ctx, spaceID)
	// 重新通过 Get 返回恢复后的文档详情。
	return s.Get(ctx, actor, id)
}

// Purge 彻底删除回收站中的文档及其已软删除子树（不可逆）。
func (s *Service) Purge(ctx context.Context, actor space.Actor, id uuid.UUID) (int64, error) {
	// 声明用于接收待彻底删除节点元数据的变量。
	var (
		spaceID  uuid.UUID
		treePath string
		deleted  *time.Time
	)
	// 查询目标节点（含已软删除记录）。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT space_id, tree_path::text, deleted_at
		FROM documents WHERE id = $1
	`, id).Scan(&spaceID, &treePath, &deleted)
	// 节点不存在返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	// 其他数据库错误透传。
	if err != nil {
		return 0, err
	}
	// 仅允许彻底删除已进入回收站（deleted_at 非空）的节点，防止误删活跃文档。
	if deleted == nil {
		return 0, ErrInvalid
	}
	// 解析空间权限并要求操作者具备空间管理权限（CanManage）。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return 0, ErrNotFound
	}
	if !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return 0, ErrForbidden
	}
	// 物理删除该节点及其 ltree 子树中所有已软删除的记录。
	tag, err := s.rt.Pool().Exec(ctx, `
		DELETE FROM documents
		WHERE space_id = $1 AND tree_path <@ $2::ltree AND deleted_at IS NOT NULL
	`, spaceID, treePath)
	if err != nil {
		return 0, err
	}
	// 若属公开团队空间，触发外部缓存失效。
	s.invalidatePublicSpace(ctx, spaceID)
	// 返回实际彻底删除的行数。
	return tag.RowsAffected(), nil
}

// Publish 发布文档并在同一事务内写入 content_hash 与异步索引任务（默认执行密钥扫描）。
func (s *Service) Publish(ctx context.Context, actor space.Actor, id uuid.UUID) (Document, error) {
	// 委托 PublishWithOptions，默认不绕过敏感信息扫描阻断。
	return s.PublishWithOptions(ctx, actor, id, false)
}

// PublishWithOptions 发布文档；当公开或空间开启扫描且命中敏感信息时阻断（可显式审计放行）。
func (s *Service) PublishWithOptions(ctx context.Context, actor space.Actor, id uuid.UUID, bypassSecretScan bool) (Document, error) {
	// 校验文档存在且操作者拥有写权限。
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	// 默认沿用文档当前的敏感信息扫描状态。
	scanState := current.SecretScanState
	// 普通文档在有效可见性为 public 时，发布前必须执行敏感信息扫描检查。
	if !current.IsFolder {
		// 读取所属空间的默认可见性。
		var spaceVis string
		_ = s.rt.Pool().QueryRow(ctx, `SELECT visibility FROM spaces WHERE id = $1`, current.SpaceID).Scan(&spaceVis)
		// 计算最终生效可见性：若文档级 visibility 非空则覆盖空间级设置。
		effVis := spaceVis
		if current.Visibility.Valid && current.Visibility.String != "" {
			effVis = current.Visibility.String
		}
		// 有效可见性为公开时执行敏感信息扫描策略。
		if effVis == "public" {
			st, err := s.enforceSecretScan(ctx, actor, current.SpaceID, current.ID, current.Title+"\n"+current.ContentMd, bypassSecretScan)
			if err != nil {
				return Document{}, err
			}
			// 记录扫描结果状态待事务内落库。
			scanState = st
		}
	}
	// 开启数据库事务原子执行发布、哈希写入、扫描状态更新与异步索引入队。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Document{}, err
	}
	// 异常退出时自动回滚。
	defer tx.Rollback(ctx)
	// 获取绑定当前事务的 SQLC 查询器。
	q := s.rt.Queries().WithTx(tx)

	// 调用 SQLC PublishDocument 将文档置为已发布并记录正文 SHA-256 哈希。
	published, err := q.PublishDocument(ctx, dbgen.PublishDocumentParams{
		ID:          current.ID,
		ContentHash: pgtype.Text{String: crypto.SHA256Hex(current.ContentMd), Valid: true},
		UpdatedBy:   actor.ID,
	})
	if err != nil {
		return Document{}, err
	}
	// 默认待向量化；若被标记排除 AI 或本身是文件夹，则标记为 excluded。
	indexStatus := "pending"
	if published.ExcludeFromAi || published.IsFolder {
		indexStatus = "excluded"
	}
	// 更新索引状态、清空历史索引错误并持久化本次敏感扫描状态。
	if _, err := tx.Exec(ctx, `UPDATE documents SET index_status = $2, index_error = NULL, secret_scan_state = $3 WHERE id = $1`, published.ID, indexStatus, scanState); err != nil {
		return Document{}, err
	}
	// 需要索引且注入了 Indexer 时，在同一事务内入队异步向量化任务（非强制，按哈希判重）。
	if indexStatus == "pending" && s.indexer != nil {
		if err := s.indexer.EnqueueTx(ctx, tx, published.ID, false); err != nil {
			return Document{}, err
		}
	}
	// 提交发布事务。
	if err := tx.Commit(ctx); err != nil {
		return Document{}, err
	}
	// 同步内存对象中的状态字段，避免多一次查库。
	published.IndexStatus = indexStatus
	published.IndexError = pgtype.Text{}
	published.SecretScanState = scanState
	// 若属公开团队空间，触发外部缓存失效。
	s.invalidatePublicSpace(ctx, published.SpaceID)
	// 转换并返回已发布的文档详情。
	return toDocument(published), nil
}

// Reindex 手动重试文档向量化（Force=true 忽略哈希判重）。
func (s *Service) Reindex(ctx context.Context, actor space.Actor, id uuid.UUID) (Document, error) {
	// 校验文档存在且操作者拥有写权限。
	current, err := s.loadWritable(ctx, actor, id)
	if err != nil {
		return Document{}, err
	}
	// 文件夹或已排除 AI 的文档不允许手动触发向量化。
	if current.IsFolder || current.ExcludeFromAi {
		return Document{}, ErrInvalid
	}
	// 开启事务原子重置索引状态并入队强制重建任务。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return Document{}, err
	}
	// 未提交退出时自动回滚。
	defer tx.Rollback(ctx)
	// 将 index_status 重置为 pending 并清空 index_error。
	if _, err := tx.Exec(ctx, `UPDATE documents SET index_status = 'pending', index_error = NULL, updated_by = $2, updated_at = now() WHERE id = $1`, current.ID, actor.ID); err != nil {
		return Document{}, err
	}
	// 注入了 Indexer 时以 force=true 入队强制重新分块向量化。
	if s.indexer != nil {
		if err := s.indexer.EnqueueTx(ctx, tx, current.ID, true); err != nil {
			return Document{}, err
		}
	}
	// 提交事务。
	if err := tx.Commit(ctx); err != nil {
		return Document{}, err
	}
	// 同步内存对象状态并转换返回。
	current.IndexStatus = "pending"
	current.IndexError = pgtype.Text{}
	return toDocument(current), nil
}

// move 在事务内移动文档或文件夹节点（更新 parent_id、sort_order、tree_path）并同步改写全部后代节点的路径前缀。
func (s *Service) move(ctx context.Context, actor space.Actor, current dbgen.Document, input UpdateInput) error {
	// 初始化目标父节点路径为空串（代表根目录）与可空 parent_id。
	parentPath := ""
	var parentID pgtype.UUID
	// 若指定了目标父文件夹，则校验非自身、同空间、为文件夹且不会形成环路。
	if input.ParentID != nil {
		// 禁止将节点移动到自己下方。
		if *input.ParentID == current.ID {
			return ErrInvalid
		}
		// 查询目标父节点记录并验证存在、同空间且类型为文件夹。
		parent, err := s.rt.Queries().GetDocumentByID(ctx, *input.ParentID)
		if err != nil || parent.SpaceID != current.SpaceID || !parent.IsFolder {
			return ErrInvalid
		}
		// 禁止将节点移动到自身子树内部，避免产生目录环路。
		if strings.HasPrefix(parent.TreePath, current.TreePath+".") || parent.TreePath == current.TreePath {
			return ErrInvalid
		}
		// 记录合法父节点的路径与 UUID。
		parentPath = parent.TreePath
		parentID = pgtype.UUID{Bytes: *input.ParentID, Valid: true}
	}
	// 默认沿用原排序权重；传入 SortOrder 时覆盖。
	sortOrder := current.SortOrder
	if input.SortOrder != nil {
		sortOrder = *input.SortOrder
	}
	// 依据目标父路径与当前节点 UUID 标签计算新 ltree 路径。
	newPath := JoinPath(parentPath, LabelFromID(current.ID))
	// 开启事务原子更新当前节点及全部后代节点路径。
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	// 未提交退出时自动回滚。
	defer tx.Rollback(ctx)
	// 获取绑定当前事务的 SQLC 查询器。
	q := s.rt.Queries().WithTx(tx)
	// 更新当前节点的父节点、新路径、排序权重与更新者。
	if err := q.MoveDocument(ctx, dbgen.MoveDocumentParams{
		ID:        current.ID,
		ParentID:  parentID,
		TreePath:  newPath,
		SortOrder: sortOrder,
		UpdatedBy: actor.ID,
	}); err != nil {
		return err
	}
	// 查询原路径下的全部后代节点。
	desc, err := q.ListDocumentDescendants(ctx, dbgen.ListDocumentDescendantsParams{
		SpaceID:  current.SpaceID,
		Column2:  current.TreePath,
		ID:       current.ID,
	})
	if err != nil {
		return err
	}
	// 遍历后代节点，将旧路径前缀替换为新路径前缀并逐条持久化。
	for _, item := range desc {
		if err := q.UpdateDocumentPath(ctx, dbgen.UpdateDocumentPathParams{
			ID:       item.ID,
			TreePath: ReplacePrefix(item.TreePath, current.TreePath, newPath),
		}); err != nil {
			return err
		}
	}
	// 提交移动事务。
	return tx.Commit(ctx)
}

// loadReadable 按 ID 加载文档并校验操作者对所属空间具备读取权限；无权或不存在均统一返回 ErrNotFound。
func (s *Service) loadReadable(ctx context.Context, actor space.Actor, id uuid.UUID) (dbgen.Document, error) {
	// 查询文档记录。
	doc, err := s.rt.Queries().GetDocumentByID(ctx, id)
	if err != nil {
		// 记录不存在时转换为领域哨兵错误 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return dbgen.Document{}, ErrNotFound
		}
		// 其他数据库错误原样返回。
		return dbgen.Document{}, err
	}
	// 校验操作者对文档所属空间有访问权限，无权时返回 ErrNotFound 以避免暴露资源存在性。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, doc.SpaceID); err != nil {
		return dbgen.Document{}, ErrNotFound
	}
	// 返回校验通过的文档记录。
	return doc, nil
}

// loadWritable 加载文档并校验操作者对所属空间具备写入权限。
func (s *Service) loadWritable(ctx context.Context, actor space.Actor, id uuid.UUID) (dbgen.Document, error) {
	// 先执行可读性加载与基础存在性校验。
	doc, err := s.loadReadable(ctx, actor, id)
	if err != nil {
		return dbgen.Document{}, err
	}
	// 重新解析空间对象与成员身份用于写权限判定。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, doc.SpaceID)
	if err != nil {
		return dbgen.Document{}, err
	}
	// 无写权限时返回 ErrForbidden。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return dbgen.Document{}, ErrForbidden
	}
	// 返回校验通过的文档记录。
	return doc, nil
}

// toTreeNode 将 SQLC 空间文档列表行转换为轻量目录树节点结构。
func toTreeNode(row dbgen.ListSpaceDocumentsRow) TreeNode {
	// 映射目录树展示所需的轻量字段，并将 pgtype.UUID 转为 *uuid.UUID。
	return TreeNode{
		ID:        row.ID,
		ParentID:  uuidPtr(row.ParentID),
		Title:     row.Title,
		Slug:      row.Slug,
		DocType:   row.DocType,
		IsFolder:  row.IsFolder,
		Status:    row.Status,
		SortOrder: row.SortOrder,
		TreePath:  row.TreePath,
	}
}

// toDocument 将 SQLC 文档模型转换为对外 Document 响应结构，并计算当前是否过期（Stale）。
func toDocument(doc dbgen.Document) Document {
	// 转换可空文档级可见性字段。
	var visibility *string
	if doc.Visibility.Valid {
		visibility = &doc.Visibility.String
	}
	// 转换前置元数据，空字节时默认使用 `{}`。
	frontmatter := json.RawMessage(doc.Frontmatter)
	if len(frontmatter) == 0 {
		frontmatter = json.RawMessage(`{}`)
	}
	// 转换可空索引错误信息字段。
	var indexError *string
	if doc.IndexError.Valid {
		indexError = &doc.IndexError.String
	}
	// 转换可空保鲜复核周期字段。
	var reviewCycle *int32
	if doc.ReviewCycleDays.Valid {
		v := doc.ReviewCycleDays.Int32
		reviewCycle = &v
	}
	// 转换可空最近人工验证时间字段。
	var lastVerified *time.Time
	if doc.LastVerifiedAt.Valid {
		t := doc.LastVerifiedAt.Time
		lastVerified = &t
	}
	// 转换可空下次复核时间字段。
	var nextReview *time.Time
	if doc.NextReviewAt.Valid {
		t := doc.NextReviewAt.Time
		nextReview = &t
	}
	// 状态为 deprecated 或下次复核时间已早于当前时刻时判定为过期（stale）。
	stale := doc.Status == "deprecated" || (nextReview != nil && nextReview.Before(time.Now()))
	// 组装并返回完整的 Document 响应结构（EditVersion 与 Locale 由 enrichDocMeta 补充）。
	return Document{
		ID:              doc.ID,
		SpaceID:         doc.SpaceID,
		ParentID:        uuidPtr(doc.ParentID),
		Title:           doc.Title,
		Slug:            doc.Slug,
		DocType:         doc.DocType,
		IsFolder:        doc.IsFolder,
		ContentMd:       doc.ContentMd,
		Frontmatter:     frontmatter,
		Tags:            doc.Tags,
		Status:          doc.Status,
		Visibility:      visibility,
		OwnerID:         doc.OwnerID,
		ExcludeFromAI:   doc.ExcludeFromAi,
		IndexStatus:     doc.IndexStatus,
		IndexError:      indexError,
		ReviewCycleDays: reviewCycle,
		LastVerifiedAt:  lastVerified,
		NextReviewAt:    nextReview,
		SecretScanState: doc.SecretScanState,
		Stale:           stale,
	}
}

// StartFreshnessMonitor 启动轻量定时保鲜巡检协程，对齐过期元数据并记录待复核文档数量。
func (s *Service) StartFreshnessMonitor(ctx context.Context) {
	// 启动后台 goroutine 执行延迟首检与每 6 小时一次的周期巡检。
	go func() {
		// 启动后延迟 1 分钟再进行首次巡检，期间若上下文取消则立即退出。
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
		// 执行首次保鲜度元数据对齐巡检。
		s.reconcileFreshness(ctx)
		// 创建每 6 小时触发一次的定时器并在协程退出时释放。
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		// 持续监听上下文取消与定时触发信号。
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// 周期性执行分块保鲜元数据对齐与过期统计。
				s.reconcileFreshness(ctx)
			}
		}
	}()
}

// reconcileFreshness 将 documents 表的状态与下次复核时间同步到滞后的 document_chunks，并记录待复核文档数量。
func (s *Service) reconcileFreshness(ctx context.Context) {
	// 运行时未创建、未就绪或无连接池时跳过巡检。
	if s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	// 仅更新状态或下次复核时间与主表不一致的向量分块，减少无效写放大。
	if _, err := s.rt.Pool().Exec(ctx, `
		UPDATE document_chunks c
		SET doc_status = d.status, doc_next_review_at = d.next_review_at
		FROM documents d
		WHERE c.document_id = d.id
		  AND (c.doc_status IS DISTINCT FROM d.status OR c.doc_next_review_at IS DISTINCT FROM d.next_review_at)
	`); err != nil {
		// 同步失败时仅记录告警日志，不中断后台巡检协程。
		slog.Warn("freshness chunk sync failed", "err", err)
	}
	// 统计当前未删除普通文档中已废弃或超期未复核的文档总数。
	var staleCount int64
	if err := s.rt.Pool().QueryRow(ctx, `
		SELECT COUNT(*) FROM documents
		WHERE deleted_at IS NULL AND is_folder = false
		  AND (status = 'deprecated' OR (next_review_at IS NOT NULL AND next_review_at < now()))
	`).Scan(&staleCount); err == nil && staleCount > 0 {
		// 存在待复核文档时输出巡检汇总日志。
		slog.Info("freshness check completed", "stale_docs", staleCount)
	}
}

// isValidDocStatus 判断文档状态字符串是否为系统支持的生命周期状态枚举。
func isValidDocStatus(status string) bool {
	// 仅允许草稿、审阅中、已批准、已发布、已废弃五种状态。
	switch status {
	case "draft", "in_review", "approved", "published", "deprecated":
		return true
	}
	// 其余取值均视为非法状态。
	return false
}

// uuidPtr 将可空的 pgtype.UUID 转换为标准库 *uuid.UUID 指针，无效值返回 nil。
func uuidPtr(value pgtype.UUID) *uuid.UUID {
	// 数据库值为 NULL 时返回 nil。
	if !value.Valid {
		return nil
	}
	// 拷贝字节数组构造 uuid.UUID 并返回其地址。
	id := uuid.UUID(value.Bytes)
	return &id
}
