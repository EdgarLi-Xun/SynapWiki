// Package rss 提供外部 RSS/Atom 订阅管理、SSRF 防护抓取、XML 转 Markdown 与定时轮询入库服务及 HTTP 处理器。
package rss

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/importer"
	"github.com/synapwiki/synapwiki/server/internal/inbox"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// RSS 拉取体积与单次解析条目上限常量。
const (
	// maxFeedBytes 单次抓取 RSS/Atom 响应体的最大允许字节数（4 MiB）。
	maxFeedBytes = 4 << 20
	// maxFeedItems 单次解析并处理的最大条目数量上限。
	maxFeedItems = 20
)

// RSS 订阅领域哨兵错误定义。
var (
	// ErrNotFound 目标订阅或所属空间不存在或对当前操作者不可见。
	ErrNotFound = errors.New("subscription not found")
	// ErrForbidden 当前操作者缺少目标空间的管理权限。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 订阅名称、目标类型、公网 URL 等输入参数不合法。
	ErrInvalid = errors.New("invalid subscription")
)

// Subscription 表示一条外部 RSS/Atom 订阅记录。
type Subscription struct {
	// ID 订阅记录主键 UUID。
	ID uuid.UUID `json:"id"`
	// SpaceID 订阅归属的目标空间 ID。
	SpaceID uuid.UUID `json:"space_id"`
	// Name 订阅展示名称。
	Name string `json:"name"`
	// FeedURL 外部 RSS/Atom 源地址（须为公网 http/https URL）。
	FeedURL string `json:"feed_url"`
	// TargetKind 抓取消耗目标类型，取值为 doc_draft（文档草稿）或 inbox（收件箱条目）。
	TargetKind string `json:"target_kind"` // doc_draft | inbox
	// PollIntervalMinutes 定时轮询间隔（单位：分钟；创建/更新时最小 15 分钟）。
	PollIntervalMinutes int `json:"poll_interval_minutes"`
	// Enabled 是否启用自动轮询抓取。
	Enabled bool `json:"enabled"`
	// LastPolledAt 最近一次执行抓取的时间；从未抓取时为 nil。
	LastPolledAt *time.Time `json:"last_polled_at"`
	// LastError 最近一次抓取失败的错误摘要；成功抓取后置为 nil。
	LastError *string `json:"last_error"`
	// CreatedBy 创建该订阅的用户 ID（后台轮询按此用户实时权限执行）。
	CreatedBy uuid.UUID `json:"created_by"`
	// CreatedAt 订阅创建时间。
	CreatedAt time.Time `json:"created_at"`
}

// FeedEntry 描述解析出的单条 RSS/Atom 条目。
type FeedEntry struct {
	// Hash 基于条目标识（GUID/ID/链接/标题）计算的 SHA-256 十六进制去重摘要。
	Hash string
	// Title 条目标题（缺省时回退为链接地址）。
	Title string
	// Link 条目原文链接地址；缺失时为空字符串。
	Link string
	// ContentMd 由 HTML 正文或摘要转换得到的 Markdown 内容。
	ContentMd string
}

// xmlRSS 定义 RSS 2.0 XML 解码结构。
type xmlRSS struct {
	// Channel 对应 RSS 文档的 channel 根节点。
	Channel struct {
		// Items channel 下的 item 条目列表。
		Items []struct {
			// Title 条目标题元素。
			Title string `xml:"title"`
			// Link 条目链接元素。
			Link string `xml:"link"`
			// GUID 条目全局唯一标识元素。
			GUID string `xml:"guid"`
			// Description 条目简要描述或 HTML 摘要元素。
			Description string `xml:"description"`
			// Content RSS content:encoded 扩展命名空间中的完整 HTML 正文。
			Content string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
		} `xml:"item"`
	} `xml:"channel"`
}

// xmlAtom 定义 Atom 1.0 XML 解码结构。
type xmlAtom struct {
	// Entries Atom 文档根下的 entry 条目列表。
	Entries []struct {
		// ID 条目唯一标识元素。
		ID string `xml:"id"`
		// Title 条目标题元素。
		Title string `xml:"title"`
		// Summary 条目摘要元素。
		Summary string `xml:"summary"`
		// Content 条目完整正文元素。
		Content string `xml:"content"`
		// Links 条目关联链接集合，通过 rel 属性区分主链接。
		Links []struct {
			// Href 链接目标地址属性。
			Href string `xml:"href,attr"`
			// Rel 链接关系属性（如空字符串或 alternate）。
			Rel string `xml:"rel,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

// ParseFeedXML 纯 Go 解析 RSS 2.0 或 Atom 1.0 XML，并将条目正文转为干净 Markdown。
func ParseFeedXML(data []byte, limit int) ([]FeedEntry, error) {
	// 非正数条目上限回退为默认值。
	if limit <= 0 {
		limit = maxFeedItems
	}
	// 优先尝试按 RSS 2.0 格式解码。
	var rssDoc xmlRSS
	// 若 RSS 解码成功且包含至少一条 item 则逐条提取。
	if err := xml.Unmarshal(data, &rssDoc); err == nil && len(rssDoc.Channel.Items) > 0 {
		// 按条数与上限的较小值预分配输出切片。
		out := make([]FeedEntry, 0, minInt(len(rssDoc.Channel.Items), limit))
		// 遍历 RSS item 节点。
		for _, it := range rssDoc.Channel.Items {
			// 达到数量上限后提前结束解析。
			if len(out) >= limit {
				break
			}
			// 清理标题与链接首尾空白。
			title := strings.TrimSpace(it.Title)
			link := strings.TrimSpace(it.Link)
			// 按 GUID -> Link -> Title 优先级构造去重标识键。
			key := strings.TrimSpace(it.GUID)
			if key == "" {
				key = link
			}
			if key == "" {
				key = title
			}
			// 无法形成任何标识键的空条目直接跳过。
			if key == "" {
				continue
			}
			// 优先使用 content:encoded 正文；为空时回退使用 description。
			rawBody := it.Content
			if strings.TrimSpace(rawBody) == "" {
				rawBody = it.Description
			}
			// 将原始 HTML 片段清洗并转换为 Markdown 文本。
			_, md := importer.HTMLToMarkdown(rawBody, title)
			// 缺省标题时使用原文链接占位。
			if title == "" {
				title = link
			}
			// 写入条目去重哈希、标题、链接与 Markdown 正文。
			out = append(out, FeedEntry{
				Hash:      crypto.SHA256Hex(key),
				Title:     title,
				Link:      link,
				ContentMd: md,
			})
		}
		// 返回解析得到的 RSS 条目列表。
		return out, nil
	}

	// RSS 格式不匹配或为空时，继续尝试按 Atom 1.0 格式解码。
	var atomDoc xmlAtom
	// 若 Atom 解码成功且包含至少一条 entry 则逐条提取。
	if err := xml.Unmarshal(data, &atomDoc); err == nil && len(atomDoc.Entries) > 0 {
		// 按条数与上限较小值预分配输出切片。
		out := make([]FeedEntry, 0, minInt(len(atomDoc.Entries), limit))
		// 遍历 Atom entry 节点。
		for _, e := range atomDoc.Entries {
			// 达到上限立即停止解析。
			if len(out) >= limit {
				break
			}
			// 选择首个 rel 为空或 alternate 的非空链接作为主链接。
			link := ""
			for _, l := range e.Links {
				if l.Rel == "" || l.Rel == "alternate" {
					link = strings.TrimSpace(l.Href)
					if link != "" {
						break
					}
				}
			}
			// 清理标题首尾空白。
			title := strings.TrimSpace(e.Title)
			// 按 ID -> Link -> Title 优先级确定去重键。
			key := strings.TrimSpace(e.ID)
			if key == "" {
				key = link
			}
			if key == "" {
				key = title
			}
			// 三者均为空时跳过该无效条目。
			if key == "" {
				continue
			}
			// 优先采用 content 正文；为空时回退为 summary。
			rawBody := e.Content
			if strings.TrimSpace(rawBody) == "" {
				rawBody = e.Summary
			}
			// 将 HTML 内容转换为 Markdown 文本。
			_, md := importer.HTMLToMarkdown(rawBody, title)
			// 缺省标题时用链接填充。
			if title == "" {
				title = link
			}
			// 追加规范化后的 Atom 条目。
			out = append(out, FeedEntry{
				Hash:      crypto.SHA256Hex(key),
				Title:     title,
				Link:      link,
				ContentMd: md,
			})
		}
		// 返回解析得到的 Atom 条目列表。
		return out, nil
	}
	// 既非有效非空 RSS 也非有效非空 Atom，返回不支持错误。
	return nil, errors.New("unsupported or empty rss/atom feed")
}

// minInt 返回两个整数中的较小值。
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Service 管理外部 RSS/Atom 订阅与后台定时抓取（全程走 SSRF 防护客户端）。
type Service struct {
	// rt 运行时依赖，提供数据库连接池与就绪状态。
	rt *runtime.Runtime
	// spaces 空间服务，用于校验订阅所在空间的访问、写入与管理权限。
	spaces *space.Service
	// docs 文档服务，用于在 target_kind 为 doc_draft 时创建博客文档。
	docs *doc.Service
	// inbox 收件箱服务，用于在 target_kind 为 inbox 时投递条目。
	inbox *inbox.Service
}

// NewService 创建 RSS 订阅业务服务实例。
func NewService(rt *runtime.Runtime, spaces *space.Service, docs *doc.Service, ib *inbox.Service) *Service {
	// 注入运行时、空间、文档与收件箱依赖。
	return &Service{rt: rt, spaces: spaces, docs: docs, inbox: ib}
}

// List 查询指定空间下的全部 RSS/Atom 订阅列表（按创建时间倒序）。
func (s *Service) List(ctx context.Context, actor space.Actor, spaceID uuid.UUID) ([]Subscription, error) {
	// 校验当前操作者是否具备目标空间访问权；无权统一返回 ErrNotFound 防止存在性泄露。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return nil, ErrNotFound
	}
	// 查询该空间下全部订阅记录。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, space_id, name, feed_url, target_kind, poll_interval_minutes, enabled, last_polled_at, last_error, created_by, created_at
		FROM rss_subscriptions WHERE space_id = $1 ORDER BY created_at DESC
	`, spaceID)
	// SQL 执行失败时向上返回错误。
	if err != nil {
		return nil, err
	}
	// 结束前关闭结果集释放连接。
	defer rows.Close()
	// 初始化非 nil 空切片确保无数据时返回空数组。
	out := []Subscription{}
	// 逐行扫描订阅记录。
	for rows.Next() {
		sub, err := scanSub(rows)
		// 任一行扫描出错时立即返回。
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	// 返回订阅列表及潜在的游标错误。
	return out, rows.Err()
}

// CreateInput 定义新增 RSS/Atom 订阅的请求参数。
type CreateInput struct {
	// Name 订阅名称（去除空白后必填）。
	Name string `json:"name"`
	// FeedURL 订阅源 URL（须通过公网地址校验）。
	FeedURL string `json:"feed_url"`
	// TargetKind 入库目标类型：doc_draft（默认）或 inbox。
	TargetKind string `json:"target_kind"`
	// PollIntervalMinutes 轮询间隔分钟数（小于 15 时自动回退为 180）。
	PollIntervalMinutes int `json:"poll_interval_minutes"`
}

// Create 在指定空间下创建一条新的 RSS/Atom 订阅。
func (s *Service) Create(ctx context.Context, actor space.Actor, spaceID uuid.UUID, in CreateInput) (Subscription, error) {
	// 解析并校验操作者对目标空间的访问身份。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	if err != nil {
		return Subscription{}, ErrNotFound
	}
	// 创建订阅需要空间管理权限。
	if !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return Subscription{}, ErrForbidden
	}
	// 清理并校验订阅名称非空。
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Subscription{}, ErrInvalid
	}
	// 对订阅地址执行 SSRF 防护校验，仅放行公网 http/https URL。
	if _, err := importer.ValidatePublicURL(ctx, in.FeedURL); err != nil {
		return Subscription{}, ErrInvalid
	}
	// 规范化目标类型，未指定时默认为文档草稿。
	target := strings.TrimSpace(in.TargetKind)
	if target == "" {
		target = "doc_draft"
	}
	// 仅允许 doc_draft 或 inbox 两种目标类型。
	if target != "doc_draft" && target != "inbox" {
		return Subscription{}, ErrInvalid
	}
	// 限制最小轮询间隔为 15 分钟；过小或未传时回退为默认 180 分钟。
	interval := in.PollIntervalMinutes
	if interval < 15 {
		interval = 180
	}
	// 插入新订阅记录并返回完整持久化字段。
	row := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO rss_subscriptions (space_id, name, feed_url, target_kind, poll_interval_minutes, created_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, space_id, name, feed_url, target_kind, poll_interval_minutes, enabled, last_polled_at, last_error, created_by, created_at
	`, spaceID, name, strings.TrimSpace(in.FeedURL), target, interval, actor.ID)
	// 扫描并返回新创建的订阅对象。
	return scanSub(row)
}

// UpdateInput 定义更新 RSS/Atom 订阅的可选字段（nil 表示保持原值不变）。
type UpdateInput struct {
	// Name 可选的新订阅名称；非 nil 且去除空白后非空时生效。
	Name *string `json:"name"`
	// TargetKind 可选的新目标类型；仅 doc_draft 或 inbox 合法值生效。
	TargetKind *string `json:"target_kind"`
	// PollIntervalMinutes 可选的新轮询间隔（分钟）；仅不小于 15 时生效。
	PollIntervalMinutes *int `json:"poll_interval_minutes"`
	// Enabled 可选的启用开关状态。
	Enabled *bool `json:"enabled"`
}

// Update 修改已有 RSS/Atom 订阅的配置项。
func (s *Service) Update(ctx context.Context, actor space.Actor, id uuid.UUID, in UpdateInput) (Subscription, error) {
	// 加载目标订阅并校验当前操作者具备其所属空间管理权限。
	sub, err := s.loadManageable(ctx, actor, id)
	if err != nil {
		return Subscription{}, err
	}
	// 按需更新非空订阅名称。
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		sub.Name = strings.TrimSpace(*in.Name)
	}
	// 按需更新合法的目标类型。
	if in.TargetKind != nil && (*in.TargetKind == "doc_draft" || *in.TargetKind == "inbox") {
		sub.TargetKind = *in.TargetKind
	}
	// 按需更新不小于 15 分钟的轮询间隔。
	if in.PollIntervalMinutes != nil && *in.PollIntervalMinutes >= 15 {
		sub.PollIntervalMinutes = *in.PollIntervalMinutes
	}
	// 按需更新启停开关。
	if in.Enabled != nil {
		sub.Enabled = *in.Enabled
	}
	// 持久化变更并刷新 updated_at 时间戳，同时返回最新记录。
	row := s.rt.Pool().QueryRow(ctx, `
		UPDATE rss_subscriptions
		SET name = $2, target_kind = $3, poll_interval_minutes = $4, enabled = $5, updated_at = now()
		WHERE id = $1
		RETURNING id, space_id, name, feed_url, target_kind, poll_interval_minutes, enabled, last_polled_at, last_error, created_by, created_at
	`, id, sub.Name, sub.TargetKind, sub.PollIntervalMinutes, sub.Enabled)
	// 扫描并返回更新后的订阅记录。
	return scanSub(row)
}

// Delete 删除指定的 RSS/Atom 订阅记录。
func (s *Service) Delete(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	// 校验订阅存在且当前用户具有管理权限。
	if _, err := s.loadManageable(ctx, actor, id); err != nil {
		return err
	}
	// 从数据库删除指定订阅记录。
	_, err := s.rt.Pool().Exec(ctx, `DELETE FROM rss_subscriptions WHERE id = $1`, id)
	// 返回删除执行结果。
	return err
}

// PollNow 手动触发一次订阅抓取并按 hash 去重落库。
func (s *Service) PollNow(ctx context.Context, actor space.Actor, id uuid.UUID) (int, error) {
	// 校验订阅存在且当前操作者有管理权限。
	sub, err := s.loadManageable(ctx, actor, id)
	if err != nil {
		return 0, err
	}
	// 调用内部抓取流程以当前操作者权限导入新条目。
	return s.pollSubscription(ctx, sub, actor)
}

// pollSubscription 使用 SSRF 防护客户端拉取指定订阅源、解析 XML 并按条目哈希去重入库。
func (s *Service) pollSubscription(ctx context.Context, sub Subscription, actor space.Actor) (int, error) {
	// 抓取前再次校验公网 URL，防止 DNS 重绑定或历史脏数据越权访问内网。
	if _, err := importer.ValidatePublicURL(ctx, sub.FeedURL); err != nil {
		// 记录面向用户的安全提示错误。
		s.recordError(ctx, sub.ID, "仅允许公网 http/https 订阅地址")
		return 0, ErrInvalid
	}
	// 创建带 15 秒超时与 SSRF 防护拨号器的 HTTP 客户端。
	cli := importer.NewSafeHTTPClient(15 * time.Second)
	// 构造绑定上下文的 HTTP GET 请求。
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sub.FeedURL, nil)
	if err != nil {
		// 记录请求构造失败信息。
		s.recordError(ctx, sub.ID, "构造请求失败")
		return 0, err
	}
	// 设置明确的 User-Agent 便于订阅源站点识别。
	req.Header.Set("User-Agent", "SynapWiki-RSS/0.1")
	// 发起外部 HTTP 拉取请求。
	resp, err := cli.Do(req)
	if err != nil {
		// 网络错误或 SSRF 拦截时记录拉取失败。
		s.recordError(ctx, sub.ID, "拉取订阅源失败")
		return 0, err
	}
	// 确保函数返回前关闭响应体释放连接。
	defer resp.Body.Close()
	// 校验远端返回状态码是否位于 2xx 成功区间。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// 格式化包含 HTTP 状态码的错误信息并落库。
		msg := fmt.Sprintf("订阅源返回 HTTP %d", resp.StatusCode)
		s.recordError(ctx, sub.ID, msg)
		return 0, errors.New(msg)
	}
	// 限制最大读取字节数为 maxFeedBytes，防止超大响应导致内存耗尽。
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBytes))
	if err != nil {
		// 响应体读取失败时记录错误。
		s.recordError(ctx, sub.ID, "读取订阅内容失败")
		return 0, err
	}
	// 将 XML 响应体解析为最多 maxFeedItems 条标准化条目。
	entries, err := ParseFeedXML(body, maxFeedItems)
	if err != nil {
		// 格式不支持或 XML 损坏时记录解析错误。
		s.recordError(ctx, sub.ID, "解析 RSS/Atom 内容失败")
		return 0, err
	}
	// 统计本次成功新增导入的条目数。
	imported := 0
	// 逐条去重并投递至收件箱或文档草稿。
	for _, entry := range entries {
		// 查询去重表判断当前订阅下是否已入库相同哈希条目。
		var exists bool
		_ = s.rt.Pool().QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM rss_ingested_items WHERE subscription_id = $1 AND item_hash = $2)
		`, sub.ID, entry.Hash).Scan(&exists)
		// 已存在的条目直接跳过以实现幂等抓取。
		if exists {
			continue
		}
		// 取出转换后的 Markdown 正文。
		md := entry.ContentMd
		// 存在原文链接时在正文顶部追加引用来源说明。
		if entry.Link != "" {
			md = fmt.Sprintf("> 来源：[%s](%s)\n\n%s", sub.Name, entry.Link, md)
		}
		// 根据目标类型选择写入收件箱或创建空间文档。
		if sub.TargetKind == "inbox" && s.inbox != nil {
			// 投递至创建者/操作者收件箱并打上 rss 标签；单条失败跳过不影响后续条目。
			if _, err := s.inbox.Create(ctx, actor.ID, fmt.Sprintf("**%s**\n\n%s", entry.Title, md), []string{"rss"}, ""); err != nil {
				continue
			}
		} else if s.docs != nil {
			// 以 blog 类型在目标空间创建文档草稿。
			created, err := s.docs.Create(ctx, actor, sub.SpaceID, doc.CreateInput{
				Title:     entry.Title,
				DocType:   "blog",
				ContentMd: md,
			})
			// 单条文档创建失败时跳过该条目继续处理其余条目。
			if err != nil {
				continue
			}
			// 标记新建文档来源类型为外部 url。
			_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET source_type = 'url' WHERE id = $1`, created.ID)
		}
		// 写入去重记录，使用 ON CONFLICT 防止并发抓取重复插入报错。
		_, _ = s.rt.Pool().Exec(ctx, `
			INSERT INTO rss_ingested_items (subscription_id, item_hash, title, link)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (subscription_id, item_hash) DO NOTHING
		`, sub.ID, entry.Hash, entry.Title, entry.Link)
		// 累加本次实际导入计数。
		imported++
	}
	// 整个抓取流程顺利结束，刷新最近抓取时间并清空上次错误信息。
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE rss_subscriptions SET last_polled_at = now(), last_error = NULL WHERE id = $1`, sub.ID)
	// 返回本次新导入条目数量。
	return imported, nil
}

// recordError 记录订阅最近一次抓取时间戳与失败原因。
func (s *Service) recordError(ctx context.Context, id uuid.UUID, msg string) {
	// 更新 last_polled_at 与 last_error 字段（忽略写入错误以避免掩盖主流程错误）。
	_, _ = s.rt.Pool().Exec(ctx, `UPDATE rss_subscriptions SET last_polled_at = now(), last_error = $2 WHERE id = $1`, id, msg)
}

// loadManageable 查询订阅记录并校验当前操作者是否具备其所属空间的管理权限。
func (s *Service) loadManageable(ctx context.Context, actor space.Actor, id uuid.UUID) (Subscription, error) {
	// 按主键查询订阅元数据。
	row := s.rt.Pool().QueryRow(ctx, `
		SELECT id, space_id, name, feed_url, target_kind, poll_interval_minutes, enabled, last_polled_at, last_error, created_by, created_at
		FROM rss_subscriptions WHERE id = $1
	`, id)
	// 扫描订阅记录；不存在时 scanSub 会转换为 ErrNotFound。
	sub, err := scanSub(row)
	if err != nil {
		return Subscription{}, err
	}
	// 校验操作者对订阅所属空间的访问身份。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, sub.SpaceID)
	if err != nil {
		return Subscription{}, ErrNotFound
	}
	// 校验操作者是否拥有管理权限（禁止普通成员篡改或删除订阅）。
	if !space.CanManage(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		return Subscription{}, ErrForbidden
	}
	// 校验通过，返回可管理的订阅对象。
	return sub, nil
}

// StartPoller 启动后台协程，每 15 分钟检查到期的 RSS 订阅并按创建者真实权限执行同步。
func (s *Service) StartPoller(ctx context.Context) {
	// 在独立 goroutine 中运行后台定时轮询循环。
	go func() {
		// 启动后延迟 2 分钟再执行首次扫描，避免影响服务冷启动性能。
		select {
		case <-ctx.Done():
			// 上下文已取消则直接退出协程。
			return
		case <-time.After(2 * time.Minute):
		}
		// 首次触发到期订阅检查。
		s.pollDue(ctx)
		// 创建周期为 15 分钟的定时器。
		ticker := time.NewTicker(15 * time.Minute)
		// 协程退出时停止定时器释放资源。
		defer ticker.Stop()
		// 持续监听取消信号与定时触发事件。
		for {
			select {
			case <-ctx.Done():
				// 收到停机信号时优雅退出轮询循环。
				return
			case <-ticker.C:
				// 每隔 15 分钟执行一次到期订阅拉取。
				s.pollDue(ctx)
			}
		}
	}()
}

// pollDue 查询最多 10 条已启用且到期的订阅，并按订阅创建者实时角色与空间写权限执行抓取。
func (s *Service) pollDue(ctx context.Context) {
	// 运行时尚未初始化或数据库未就绪时跳过本轮轮询。
	if s.rt == nil || !s.rt.IsReady() || s.rt.Pool() == nil {
		return
	}
	// 查询已启用且从未抓取或已达到轮询间隔的订阅（单批最多 10 条）。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, space_id, name, feed_url, target_kind, poll_interval_minutes, enabled, last_polled_at, last_error, created_by, created_at
		FROM rss_subscriptions
		WHERE enabled = true
		  AND (last_polled_at IS NULL OR last_polled_at <= now() - make_interval(mins => poll_interval_minutes))
		LIMIT 10
	`)
	// 查询失败仅记录告警日志并结束本轮。
	if err != nil {
		slog.Warn("rss poll query failed", "err", err)
		return
	}
	// 先将全部待抓取订阅读入内存，尽快归还数据库连接。
	subs := []Subscription{}
	for rows.Next() {
		// 跳过单行扫描异常记录以免阻断其余订阅。
		if sub, err := scanSub(rows); err == nil {
			subs = append(subs, sub)
		}
	}
	// 关闭查询结果集释放连接池槽位。
	rows.Close()
	// 逐条以订阅创建者的实时权限执行抓取同步。
	for _, sub := range subs {
		// 实时查询订阅创建者的当前全局角色。
		var role string
		if err := s.rt.Pool().QueryRow(ctx, `SELECT global_role FROM users WHERE id = $1`, sub.CreatedBy).Scan(&role); err != nil {
			// 创建者账号已被删除时记录错误并跳过。
			s.recordError(ctx, sub.ID, "订阅创建者已不存在")
			continue
		}
		// 构造创建者权限主体。
		actor := space.Actor{ID: sub.CreatedBy, GlobalRole: role}
		// 实时校验创建者对目标空间的访问与写入权限。
		sp, member, err := s.spaces.ResolveAccess(ctx, actor, sub.SpaceID)
		if err != nil || !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
			// 创建者失去写权限时停止代为抓取并写入错误状态。
			s.recordError(ctx, sub.ID, "订阅创建者无目标空间写权限")
			continue
		}
		// 执行单条订阅抓取；失败时记录告警日志但不中断同批其余订阅。
		if _, err := s.pollSubscription(ctx, sub, actor); err != nil {
			slog.Warn("rss subscription poll failed", "sub_id", sub.ID, "err", err)
		}
	}
}

// scanner 抽象单行与多行扫描接口，便于 scanSub 同时兼容 Row 与 Rows。
type scanner interface{ Scan(dest ...any) error }

// scanSub 从数据库行中按固定列顺序扫描一条 Subscription 记录。
func scanSub(row scanner) (Subscription, error) {
	// 声明待填充的订阅结构体。
	var sub Subscription
	// 按 SELECT / RETURNING 列顺序读取全部字段。
	err := row.Scan(
		&sub.ID, &sub.SpaceID, &sub.Name, &sub.FeedURL, &sub.TargetKind,
		&sub.PollIntervalMinutes, &sub.Enabled, &sub.LastPolledAt, &sub.LastError,
		&sub.CreatedBy, &sub.CreatedAt,
	)
	// 未命中记录时映射为领域错误 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return Subscription{}, ErrNotFound
	}
	// 返回扫描结果与原始错误（若无则为 nil）。
	return sub, err
}

// Handler 暴露 RSS 订阅管理与手动触发抓取的 HTTP 接口。
type Handler struct {
	// svc RSS 订阅业务服务。
	svc *Service
	// audit 可选的审计日志服务，用于记录创建与删除事件。
	audit *audit.Service
}

// NewHandler 创建 RSS HTTP 处理器实例。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// SetAudit 注入可选的审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) { h.audit = svc }

// actorFrom 从请求上下文提取当前已认证用户并转换为 space.Actor。
func actorFrom(r *http.Request) space.Actor {
	// 读取中间件注入的登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 映射用户 ID 与全局角色。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// List 处理查询空间下 RSS 订阅列表的 HTTP 请求。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 非法 UUID 返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用业务服务查询该空间的订阅列表。
	items, err := h.svc.List(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		// 统一映射领域错误到 HTTP 状态码。
		writeErr(w, r, err)
		return
	}
	// 按请求语言翻译落库的最近错误摘要后再返回。
	localizeSubscriptions(r, items)
	// 返回 HTTP 200 与订阅数组。
	httpx.Data(w, http.StatusOK, items)
}

// localizeSubscriptions 按请求语言翻译订阅列表中的 last_error。
func localizeSubscriptions(r *http.Request, items []Subscription) {
	for i := range items {
		if items[i].LastError != nil {
			translated := httpx.TranslateUserMessage(r, *items[i].LastError)
			items[i].LastError = &translated
		}
	}
}

// localizeSubscription 按请求语言翻译单条订阅的 last_error。
func localizeSubscription(r *http.Request, sub Subscription) Subscription {
	if sub.LastError != nil {
		translated := httpx.TranslateUserMessage(r, *sub.LastError)
		sub.LastError = &translated
	}
	return sub
}

// Create 处理在空间下新增 RSS 订阅的 HTTP 请求并记录审计日志。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的空间 UUID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 空间标识格式错误时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 解码 JSON 请求体为创建参数。
	var in CreateInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// 请求体 JSON 非法时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 执行订阅创建业务逻辑。
	sub, err := h.svc.Create(r.Context(), actorFrom(r), spaceID, in)
	if err != nil {
		// 映射领域错误为对应 HTTP 响应。
		writeErr(w, r, err)
		return
	}
	// 记录创建 RSS 订阅的成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "rss.create",
		ResourceType: "rss_subscription",
		ResourceID:   sub.ID.String(),
		ResourceName: sub.Name,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "新增 RSS 订阅 " + sub.Name,
	})
	// 返回 HTTP 201 及新创建的订阅对象。
	httpx.Data(w, http.StatusCreated, localizeSubscription(r, sub))
}

// Update 处理更新指定 RSS 订阅配置的 HTTP 请求。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的订阅 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 订阅标识非法时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "订阅标识无效")
		return
	}
	// 解码 JSON 请求体为更新参数。
	var in UpdateInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// 请求体非法时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务服务更新订阅记录。
	sub, err := h.svc.Update(r.Context(), actorFrom(r), id, in)
	if err != nil {
		// 映射错误状态码并输出错误响应。
		writeErr(w, r, err)
		return
	}
	// 返回 HTTP 200 与更新后的订阅对象。
	httpx.Data(w, http.StatusOK, localizeSubscription(r, sub))
}

// Delete 处理删除指定 RSS 订阅的 HTTP 请求并记录审计日志。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的订阅 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 订阅标识无效时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "订阅标识无效")
		return
	}
	// 执行删除操作并检查权限或存在性错误。
	if err := h.svc.Delete(r.Context(), actorFrom(r), id); err != nil {
		// 映射错误为对应 HTTP 响应。
		writeErr(w, r, err)
		return
	}
	// 记录删除 RSS 订阅的成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "rss.delete",
		ResourceType: "rss_subscription",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除 RSS 订阅",
	})
	// 返回操作成功标识。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// PollNow 处理手动立即触发指定 RSS 订阅抓取的 HTTP 请求。
func (h *Handler) PollNow(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的订阅 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 订阅标识无效时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "订阅标识无效")
		return
	}
	// 调用业务服务执行即时抓取并获得新导入条目数。
	count, err := h.svc.PollNow(r.Context(), actorFrom(r), id)
	if err != nil {
		// 映射领域或抓取错误到 HTTP 响应。
		writeErr(w, r, err)
		return
	}
	// 返回本次新导入条目统计。
	httpx.Data(w, http.StatusOK, map[string]any{"imported_count": count})
}

// writeErr 将 RSS 领域错误映射为统一的 HTTP 错误响应。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	// 按错误类型选择对应的状态码与对外错误码。
	switch {
	case errors.Is(err, ErrNotFound):
		// 订阅或空间不存在或不可见时返回 404。
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "订阅或空间不存在")
	case errors.Is(err, ErrForbidden):
		// 缺少空间管理权限时返回 403。
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "需要空间管理权限")
	case errors.Is(err, ErrInvalid):
		// 输入参数或 URL 校验失败时返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "订阅名称、目标类型或公网 URL 无效")
	default:
		// 其余未预期错误记录内部日志并返回 502 Bad Gateway。
		slog.Error("rss error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadGateway, "RSS_FAILED", "订阅拉取失败")
	}
}
