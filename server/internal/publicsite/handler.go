// Package publicsite 提供公开站点 SSR、加密分享页、订阅源、嵌入搜索挂件及匿名 AI 问答能力。
package publicsite

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/rag/chunker"
	"github.com/synapwiki/synapwiki/server/internal/share"
	"github.com/synapwiki/synapwiki/server/internal/version"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

// cacheEntry 表示公开站内存 LRU 缓存中的单个响应条目。
type cacheEntry struct {
	// key 为缓存唯一键（如 llms:{slug}:{host} 或 doc:{slug}:{docSlug}:{lang}）。
	key string
	// body 为已渲染或已生成的响应体原始字节。
	body []byte
	// expiresAt 为缓存条目过期时间点。
	expiresAt time.Time
}

// maxPublicCacheEntries 限制公开站内存 LRU 缓存的最大条目数，防止内存无界增长。
const maxPublicCacheEntries = 128

// Handler 使用 Go html/template + Goldmark 提供公开博客/文档/FAQ SSR、加密分享与 /llms.txt。
// 注：本机未装 templ CLI，先采用标准库 html/template 零依赖直出，保留共享语义变量与 Zero-FOUC 脚本。
type Handler struct {
	// rt 为运行时依赖容器，提供数据库连接池与就绪状态。
	rt *runtime.Runtime
	// cfg 为服务端配置项（例如用于校验分享会话的 JWTSecret）。
	cfg config.Config
	// store 为附件底层对象存储接口，用于读取公开空间附件。
	store storage.Store
	// models 为大模型配置服务，供公开分享匿名问答解析默认对话模型。
	models *modelcfg.Service
	// askLimiter 为基于客户端 IP 的匿名问答限流器。
	askLimiter *middleware.RateLimiter
	// tokenGuard 为公开站匿名问答每日 Token 总量熔断守卫器。
	tokenGuard *middleware.DailyTokenGuard
	// md 为启用了 GFM 表格扩展的 Goldmark Markdown 渲染器。
	md goldmark.Markdown
	// cacheMu 保护 cache 与 cacheList 的并发访问。
	cacheMu sync.Mutex
	// cache 保存缓存键到 LRU 链表节点的映射。
	cache map[string]*list.Element
	// cacheList 维护按最近访问顺序排列的 LRU 双向链表（队头最新、队尾最旧）。
	cacheList *list.List
}

// NewHandler 创建公开站处理器。
func NewHandler(rt *runtime.Runtime, cfg config.Config, store storage.Store) *Handler {
	// 初始化运行时依赖、限流器、每日 Token 守卫、Markdown 渲染器与内存 LRU 缓存。
	return &Handler{
		rt:         rt,
		cfg:        cfg,
		store:      store,
		askLimiter: middleware.NewRateLimiter(10, time.Minute),
		tokenGuard: middleware.NewDailyTokenGuard(parsePublicDailyTokenCap()),
		md:         goldmark.New(goldmark.WithExtensions(extension.Table)),
		cache:      map[string]*list.Element{},
		cacheList:  list.New(),
	}
}

// SetAskDeps 注入公开分享匿名问答所需模型服务（默认关闭，仅当 share_links.allow_ai_qa = true 时允许）。
func (h *Handler) SetAskDeps(models *modelcfg.Service) {
	// 保存模型配置服务引用。
	h.models = models
}

// getCached 从内存 LRU 缓存读取未过期的响应体，命中时将该节点移至队头。
func (h *Handler) getCached(key string) ([]byte, bool) {
	// 加锁保护缓存映射与链表操作。
	h.cacheMu.Lock()
	// 方法返回前释放锁。
	defer h.cacheMu.Unlock()
	// 链表尚未初始化时视为未命中。
	if h.cacheList == nil {
		return nil, false
	}
	// 按键查找缓存节点。
	elem, ok := h.cache[key]
	// 不存在则返回未命中。
	if !ok {
		return nil, false
	}
	// 取出节点内存储的缓存条目。
	ent := elem.Value.(*cacheEntry)
	// 若已过期则从链表与映射中惰性剔除。
	if time.Now().After(ent.expiresAt) {
		h.cacheList.Remove(elem)
		delete(h.cache, key)
		return nil, false
	}
	// 命中后移至链表头部以更新 LRU 热度。
	h.cacheList.MoveToFront(elem)
	// 返回缓存字节与命中标记。
	return ent.body, true
}

// setCached 写入或更新公开站内存 LRU 缓存，并在超过容量上限时淘汰最久未使用的队尾条目。
func (h *Handler) setCached(key string, body []byte, ttl time.Duration) {
	// 加锁保护缓存映射与链表写入。
	h.cacheMu.Lock()
	// 方法返回前释放锁。
	defer h.cacheMu.Unlock()
	// 若映射未初始化则惰性创建。
	if h.cache == nil {
		h.cache = map[string]*list.Element{}
	}
	// 若双向链表未初始化则惰性创建。
	if h.cacheList == nil {
		h.cacheList = list.New()
	}
	// 键已存在时原地更新内容与过期时间，并移到队头。
	if elem, ok := h.cache[key]; ok {
		ent := elem.Value.(*cacheEntry)
		ent.body = body
		ent.expiresAt = time.Now().Add(ttl)
		h.cacheList.MoveToFront(elem)
		return
	}
	// 新条目插入链表头部并写入哈希索引。
	elem := h.cacheList.PushFront(&cacheEntry{key: key, body: body, expiresAt: time.Now().Add(ttl)})
	h.cache[key] = elem
	// 当条目数超过上限时循环淘汰队尾最久未使用节点。
	for h.cacheList.Len() > maxPublicCacheEntries {
		// 获取队尾节点。
		tail := h.cacheList.Back()
		// 队尾为空时安全跳出循环。
		if tail == nil {
			break
		}
		// 移除链表节点并同步删除映射键。
		h.cacheList.Remove(tail)
		delete(h.cache, tail.Value.(*cacheEntry).key)
	}
}

// InvalidateSpace 主动失效指定公开空间的 SSR / llms.txt 缓存。
func (h *Handler) InvalidateSpace(slug string) {
	// 去除空间 slug 首尾空白。
	slug = strings.TrimSpace(slug)
	// 空 slug 无需清理直接返回。
	if slug == "" {
		return
	}
	// 加锁遍历并删除匹配前缀的缓存项。
	h.cacheMu.Lock()
	// 方法返回前释放锁。
	defer h.cacheMu.Unlock()
	// 链表未初始化时直接返回。
	if h.cacheList == nil {
		return
	}
	// 构造 llms.txt 与单文档 SSR 的缓存键前缀。
	llmsPrefix := "llms:" + slug + ":"
	docPrefix := "doc:" + slug + ":"
	// 遍历整条链表逐项检查并移除属于该空间的条目。
	for elem := h.cacheList.Front(); elem != nil; {
		// 先保存后继节点，避免删除当前节点后断链。
		next := elem.Next()
		// 读取条目缓存键。
		key := elem.Value.(*cacheEntry).key
		// 匹配前缀则同时从链表和映射中移除。
		if strings.HasPrefix(key, llmsPrefix) || strings.HasPrefix(key, docPrefix) {
			h.cacheList.Remove(elem)
			delete(h.cache, key)
		}
		// 前进到下一个节点。
		elem = next
	}
}

// InvalidateAll 清空全部公开站缓存。
func (h *Handler) InvalidateAll() {
	// 加锁重置缓存映射和链表。
	h.cacheMu.Lock()
	// 方法返回前释放锁。
	defer h.cacheMu.Unlock()
	// 替换为空映射以释放旧引用。
	h.cache = map[string]*list.Element{}
	// 若链表已创建则清空所有节点。
	if h.cacheList != nil {
		h.cacheList.Init()
	}
}

// publicDoc 表示从数据库中加载的已发布公开文档记录。
type publicDoc struct {
	// ID 为文档主键 UUID。
	ID uuid.UUID
	// Slug 为文档路径别名。
	Slug string
	// Title 为文档标题。
	Title string
	// DocType 为文档类型（如 doc、blog、faq）。
	DocType string
	// ContentMd 为文档原始 Markdown 内容（可能包含 frontmatter）。
	ContentMd string
	// PublishedAt 为文档发布时间；nil 表示未记录具体发布时间。
	PublishedAt *time.Time
}

// 预编译正则表达式集合，用于品牌色校验与公开站双向链接解析。
var (
	// reBrandHex 严格匹配 #RRGGBB 形式的 6 位十六进制颜色值。
	reBrandHex = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	// rePubWikiLink 匹配 [[目标]] 或 [[目标|显示文本]] 形式的 Wiki 内部链接。
	rePubWikiLink = regexp.MustCompile(`\[\[([^\[\]\n|]{1,120})(?:\|([^\[\]\n]{1,120}))?\]\]`)
)

// sanitizeBrandAccent 仅放行严格 6 位十六进制颜色，防止 CSS 注入。
func sanitizeBrandAccent(raw string) string {
	// 去除颜色值首尾空白。
	trimmed := strings.TrimSpace(raw)
	// 校验符合 #RRGGBB 格式时原样返回。
	if reBrandHex.MatchString(trimmed) {
		return trimmed
	}
	// 不符合格式时返回空字符串以忽略自定义颜色。
	return ""
}

// sanitizeLogoURL 仅允许 https:// 或站内 /p/、/api/v1/assets/ 安全路径作为空间 Logo。
func sanitizeLogoURL(raw string) string {
	// 去除 URL 首尾空白。
	u := strings.TrimSpace(raw)
	// 仅放行安全协议或站内受控资源路径。
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "/p/") || strings.HasPrefix(u, "/api/v1/assets/") {
		return u
	}
	// 其他来源统一拒绝并返回空字符串。
	return ""
}

// resolvePublicWikiLinks 仅将 [[Title]] 替换为当前空间已发布的公开文档链接，避免泄露私有文档标题或 slug。
func resolvePublicWikiLinks(md, spaceSlug string, pubDocs []publicDoc) string {
	// 缺少空间标识或无公开文档时无需替换，直接返回原文。
	if spaceSlug == "" || len(pubDocs) == 0 {
		return md
	}
	// 构建标题和 slug（小写去空白）到公开文档 slug 的查找表。
	byTitle := map[string]string{}
	// 将每篇公开文档的标题与 slug 都写入查找表。
	for _, d := range pubDocs {
		byTitle[strings.ToLower(strings.TrimSpace(d.Title))] = d.Slug
		byTitle[strings.ToLower(strings.TrimSpace(d.Slug))] = d.Slug
	}
	// 扫描并替换所有匹配 [[...]] 语法的片段。
	return rePubWikiLink.ReplaceAllStringFunc(md, func(raw string) string {
		// 提取目标名称与可选显示文本分组。
		m := rePubWikiLink.FindStringSubmatch(raw)
		// 捕获组不足时保留原始文本。
		if len(m) < 2 {
			return raw
		}
		// 去除目标名首尾空白。
		target := strings.TrimSpace(m[1])
		// 默认使用目标名作为显示文本。
		label := target
		// 若指定了非空别名（竖线后部分），则覆盖显示文本。
		if len(m) >= 3 && strings.TrimSpace(m[2]) != "" {
			label = strings.TrimSpace(m[2])
		}
		// 仅当目标存在于当前空间公开文档中时渲染为 Markdown 链接。
		if slug, ok := byTitle[strings.ToLower(target)]; ok {
			return fmt.Sprintf("[%s](/p/%s/%s)", label, spaceSlug, slug)
		}
		// 未命中公开文档时剥离双括号仅保留纯文本标签。
		return label
	})
}

// publicSpace 表示公开团队空间的基础信息与品牌外观配置。
type publicSpace struct {
	// ID 为空间主键 UUID。
	ID uuid.UUID
	// Slug 为空间公开访问路径别名。
	Slug string
	// Name 为空间展示名称。
	Name string
	// Description 为空间简介；数据库中为 NULL 时置为空字符串。
	Description string
	// DefaultView 为公开站默认视图模式（如 faq 或列表视图）。
	DefaultView string
	// BrandAccent 为校验后的 6 位十六进制品牌强调色；无效或未设置时为空。
	BrandAccent string
	// BrandLogo 为校验后的空间 Logo 安全 URL；无效或未设置时为空。
	BrandLogo string
}

// SpaceRoutes 挂载 /p/{slug}/* 路由。
func (h *Handler) SpaceRoutes() http.Handler {
	// 创建 chi 子路由器。
	r := chi.NewRouter()
	// 注册精简版 llms.txt 索引路由。
	r.Get("/{slug}/llms.txt", h.ServeLLMsTxt)
	// 注册全文版 llms-full.txt 路由。
	r.Get("/{slug}/llms-full.txt", h.ServeLLMsFullTxt)
	// 注册 RSS 2.0 订阅源路由。
	r.Get("/{slug}/rss.xml", h.ServeRSS)
	// 注册 Atom 1.0 订阅源路由。
	r.Get("/{slug}/atom.xml", h.ServeAtom)
	// 注册可嵌入搜索挂件脚本路由。
	r.Get("/{slug}/widget.js", h.ServeWidgetJS)
	// 注册挂件只读 JSON 检索接口。
	r.Get("/{slug}/search", h.ServePublicSearch)
	// 注册技术博客列表页路由。
	r.Get("/{slug}/blog", h.ServeBlogIndex)
	// 注册公开空间附件元信息路由（须写在下载路由之前）。
	r.Get("/{slug}/assets/{id}/meta", h.ServePublicAssetMeta)
	// 注册公开空间附件读取路由。
	r.Get("/{slug}/assets/{id}", h.ServePublicAsset)
	// 注册无尾斜杠的空间首页路由。
	r.Get("/{slug}", h.ServeSpaceIndex)
	// 注册带尾斜杠的空间首页路由。
	r.Get("/{slug}/", h.ServeSpaceIndex)
	// 注册单文档 SSR 页面路由。
	r.Get("/{slug}/{docSlug}", h.ServeDoc)
	// 注册按 locale 区分的单文档 SSR 页面路由。
	r.Get("/{slug}/{locale}/{docSlug}", h.ServeDocByLocale)
	// 返回组装好的子路由器。
	return r
}

// ShareRoutes 挂载 /s/{token} 路由。
func (h *Handler) ShareRoutes() http.Handler {
	// 创建 chi 子路由器。
	r := chi.NewRouter()
	// 注册分享附件元信息与下载路由，须写在分享页路由之前。
	r.Get("/{token}/assets/{id}/meta", h.ServeShareAssetMeta)
	r.Get("/{token}/assets/{id}", h.ServeShareAsset)
	// 注册分享页访问路由。
	r.Get("/{token}", h.ServeShare)
	// 返回组装好的子路由器。
	return r
}

// loadPublicSpace 按 slug 加载公开团队空间及其安全校验后的品牌配置。
func (h *Handler) loadPublicSpace(r *http.Request, slug string) (publicSpace, bool) {
	// 声明空间结构体与可空描述及品牌配置临时变量。
	var sp publicSpace
	var desc *string
	var accent, logo string
	// 查询 space_type 为 team 且 visibility 为 public 的空间记录。
	err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT id, slug, name, description, default_view,
		       COALESCE(settings->>'brand_accent', ''),
		       COALESCE(settings->>'brand_logo', '')
		FROM spaces
		WHERE slug = $1 AND space_type = 'team' AND visibility = 'public'
	`, slug).Scan(&sp.ID, &sp.Slug, &sp.Name, &desc, &sp.DefaultView, &accent, &logo)
	// 未找到或查询异常时返回零值与 false。
	if err != nil {
		return publicSpace{}, false
	}
	// 描述非 NULL 时解引用赋值。
	if desc != nil {
		sp.Description = *desc
	}
	// 对品牌强调色执行 hex 白名单校验。
	sp.BrandAccent = sanitizeBrandAccent(accent)
	// 对品牌 Logo URL 执行协议与路径白名单校验。
	sp.BrandLogo = sanitizeLogoURL(logo)
	// 返回公开空间数据与成功标记。
	return sp, true
}

// loadPublicDocs 查询指定空间内所有未删除、非文件夹、已发布且可见性为 public 的文档列表。
func (h *Handler) loadPublicDocs(r *http.Request, spaceID uuid.UUID) ([]publicDoc, error) {
	// 按发布时间倒序、目录路径及排序值升序查询公开文档。
	rows, err := h.rt.Pool().Query(r.Context(), `
		SELECT id, slug, title, doc_type, content_md, published_at
		FROM documents
		WHERE space_id = $1
		  AND deleted_at IS NULL
		  AND is_folder = false
		  AND status = 'published'
		  AND (visibility IS NULL OR visibility = 'public')
		ORDER BY published_at DESC NULLS LAST, tree_path, sort_order
	`, spaceID)
	// 查询出错时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 确保返回前关闭游标释放连接。
	defer rows.Close()

	// 初始化结果切片。
	out := []publicDoc{}
	// 逐行扫描查询结果。
	for rows.Next() {
		var d publicDoc
		// 扫描单行字段到 publicDoc 结构体，失败则返回错误。
		if err := rows.Scan(&d.ID, &d.Slug, &d.Title, &d.DocType, &d.ContentMd, &d.PublishedAt); err != nil {
			return nil, err
		}
		// 追加已扫描文档到结果集。
		out = append(out, d)
	}
	// 返回文档列表及游标遍历期间可能发生的错误。
	return out, rows.Err()
}

// BuildLLMsTxt 按行业规范生成精简结构化索引。
func BuildLLMsTxt(sp publicSpace, docs []publicDoc, baseURL string) string {
	// 创建字符串构建器拼接 Markdown 文本。
	var b strings.Builder
	// 写入一级标题（空间名）。
	fmt.Fprintf(&b, "# %s\n\n", sp.Name)
	// 若存在空间简介，则以引用块形式输出。
	if sp.Description != "" {
		fmt.Fprintf(&b, "> %s\n\n", sp.Description)
	}
	// 输出全文版 llms-full.txt 地址与文档列表标题。
	fmt.Fprintf(&b, "Full text: %s/p/%s/llms-full.txt\n\n## Documents\n\n", strings.TrimRight(baseURL, "/"), sp.Slug)
	// 逐篇输出文档标题、公开链接与文档类型。
	for _, d := range docs {
		fmt.Fprintf(&b, "- [%s](%s/p/%s/%s) (%s)\n", d.Title, strings.TrimRight(baseURL, "/"), sp.Slug, d.Slug, d.DocType)
	}
	// 返回完整索引文本。
	return b.String()
}

// BuildLLMsFullTxt 拼接公开已发布全文 Markdown。
func BuildLLMsFullTxt(sp publicSpace, docs []publicDoc) string {
	// 创建字符串构建器拼接全部文档正文。
	var b strings.Builder
	// 写入一级标题（空间名）。
	fmt.Fprintf(&b, "# %s\n\n", sp.Name)
	// 逐篇剥离 frontmatter 后以分隔线和二级标题拼接正文。
	for _, d := range docs {
		_, _, body := chunker.ParseFrontmatter(d.ContentMd)
		fmt.Fprintf(&b, "---\n\n## %s\n\n%s\n\n", d.Title, strings.TrimSpace(body))
	}
	// 返回合并后的全文 Markdown。
	return b.String()
}

// computeETag 计算字节切片的 SHA-256 摘要并截取前 8 字节作为强 ETag 字符串。
func computeETag(data []byte) string {
	// 计算原始数据的 SHA-256 哈希。
	sum := sha256.Sum256(data)
	// 取前 8 字节编码为十六进制并包裹双引号返回。
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

// ServeLLMsTxt 处理 /p/{slug}/llms.txt 请求，带 30 秒内存缓存与 ETag 协商缓存。
func (h *Handler) ServeLLMsTxt(w http.ResponseWriter, r *http.Request) {
	// 读取空间 slug 路由参数。
	slug := chi.URLParam(r, "slug")
	// 构造包含 Host 的缓存键以隔离不同域名的绝对链接。
	cacheKey := "llms:" + slug + ":" + r.Host
	// 命中缓存时直接通过 ETag 逻辑返回响应。
	if body, ok := h.getCached(cacheKey); ok {
		serveWithETag(w, r, "text/plain; charset=utf-8", body)
		return
	}
	// 未命中缓存时加载公开空间。
	sp, ok := h.loadPublicSpace(r, slug)
	// 空间不存在或未公开时返回 404。
	if !ok {
		http.NotFound(w, r)
		return
	}
	// 查询公开文档列表。
	docs, err := h.loadPublicDocs(r, sp.ID)
	// 数据库查询失败时返回 500。
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// 根据 TLS 状态推断链接协议。
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	// 生成 llms.txt 文本并转为字节切片。
	body := []byte(BuildLLMsTxt(sp, docs, scheme+"://"+r.Host))
	// 写入内存缓存并设置 30 秒 TTL。
	h.setCached(cacheKey, body, 30*time.Second)
	// 通过 ETag 机制写出纯文本响应。
	serveWithETag(w, r, "text/plain; charset=utf-8", body)
}

// estimateReadMinutes 按每分钟 400 个 Unicode 字符粗略估算阅读所需分钟数（最少 1 分钟）。
func estimateReadMinutes(md string) int {
	// 统计 Markdown 字符数（兼容中英文）。
	n := len([]rune(md))
	// 向上取整计算分钟数。
	mins := (n + 399) / 400
	// 至少返回 1 分钟。
	if mins < 1 {
		return 1
	}
	// 返回估算分钟数。
	return mins
}

// ServeBlogIndex 渲染公开空间下的技术博客专栏列表页（/p/{slug}/blog）。
func (h *Handler) ServeBlogIndex(w http.ResponseWriter, r *http.Request) {
	// 加载并校验公开空间。
	sp, ok := h.loadPublicSpace(r, chi.URLParam(r, "slug"))
	// 空间不存在或未公开时返回 404。
	if !ok {
		http.NotFound(w, r)
		return
	}
	// 查询该空间全部已发布公开文档。
	docs, err := h.loadPublicDocs(r, sp.ID)
	// 数据库查询失败时返回 500。
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// blogPost 表示博客列表模板所需的单篇文章摘要视图模型。
	type blogPost struct {
		// Slug 为文章路径别名。
		Slug string
		// Title 为文章标题。
		Title string
		// Excerpt 为去除井号并截断后的正文摘要。
		Excerpt string
		// Date 为 YYYY-MM-DD 格式的发布日期；无发布时间时为空。
		Date string
		// ReadMinutes 为估算的阅读分钟数。
		ReadMinutes int
	}
	// 初始化博客文章切片。
	posts := []blogPost{}
	// 筛选 doc_type 为 blog 的文档并构造摘要卡片数据。
	for _, d := range docs {
		// 跳过非博客类型文档。
		if d.DocType != "blog" {
			continue
		}
		// 剥离 frontmatter 提取正文。
		_, _, body := chunker.ParseFrontmatter(d.ContentMd)
		// 去除 Markdown 标题井号与首尾空白形成纯文本摘要。
		plain := strings.TrimSpace(strings.ReplaceAll(body, "#", ""))
		// 按 Unicode 码点安全切分。
		runes := []rune(plain)
		// 摘要超过 160 个字符时截断并追加省略号。
		if len(runes) > 160 {
			plain = string(runes[:160]) + "…"
		}
		// 初始化发布日期字符串。
		date := ""
		// 存在发布时间时格式化为 YYYY-MM-DD。
		if d.PublishedAt != nil {
			date = d.PublishedAt.Format("2006-01-02")
		}
		// 追加组装好的文章摘要项。
		posts = append(posts, blogPost{
			Slug:        d.Slug,
			Title:       d.Title,
			Excerpt:     plain,
			Date:        date,
			ReadMinutes: estimateReadMinutes(body),
		})
	}
	// 使用博客列表模板渲染 HTML 响应。
	renderTemplate(w, blogTmpl, map[string]any{"Space": sp, "Posts": posts, "AccentCSS": accentStyle(sp.BrandAccent), "T": getPublicTexts(resolvePublicLocale(r))})
}

// accentStyle 将经过白名单校验的十六进制品牌色包装为安全的 CSS 变量覆盖规则。
func accentStyle(hexColor string) template.CSS {
	// 再次执行安全校验避免未清洗输入注入样式表。
	safe := sanitizeBrandAccent(hexColor)
	// 无有效颜色时返回空 CSS。
	if safe == "" {
		return ""
	}
	// 覆写默认、暗色与亮色主题下的 --accent 变量。
	return template.CSS(":root,html[data-mode=dark],html[data-mode=light]{--accent:" + safe + "}")
}

// templateFuncs 注册供公开站所有 HTML 模板调用的辅助函数映射。
var templateFuncs = template.FuncMap{
	// appVersionLabel 返回规范化带 v 前缀的应用版本标签；版本为空时返回空串。
	"appVersionLabel": func() string {
		// 去除版本号首尾空白。
		v := strings.TrimSpace(version.Current)
		// 未设置版本号时返回空串。
		if v == "" {
			return ""
		}
		// 已有 v 前缀时直接返回。
		if strings.HasPrefix(v, "v") {
			return v
		}
		// 否则补充 v 前缀后返回。
		return "v" + v
	},
}

// siteFooterHTML 为公开站与分享页共用的页脚模板片段。
const siteFooterHTML = `<footer class="site-footer">SynapWiki{{with appVersionLabel}} {{.}}{{end}}</footer>`

// blogTmpl 为公开空间博客列表页的预编译 HTML 模板。
var blogTmpl = template.Must(template.New("blog").Funcs(templateFuncs).Parse(baseStyleAndHead + `<title>{{.Space.Name}} · {{.T.BlogTitleSuffix}}</title>{{if .AccentCSS}}<style>{{.AccentCSS}}</style>{{end}}</head><body>
<header><a href="/p/{{.Space.Slug}}">← {{.Space.Name}}</a><a class="pill" href="/p/{{.Space.Slug}}/rss.xml">RSS</a><a class="pill-lite" href="/p/{{.Space.Slug}}/atom.xml">Atom</a>` + langToggleBtn + modeToggleBtn + `</header>
<main><h1>{{.Space.Name}} · {{.T.BlogHeadingSuffix}}</h1>
{{range .Posts}}
<article class="post-card">
  <h2><a href="/p/{{$.Space.Slug}}/{{.Slug}}">{{.Title}}</a></h2>
  <p class="muted">{{if .Date}}{{.Date}} · {{end}}{{$.T.ReadMinutesPrefix}}{{.ReadMinutes}}{{$.T.ReadMinutesSuffix}}</p>
  <p>{{.Excerpt}}</p>
</article>
{{else}}<p class="muted">{{.T.NoBlogPosts}}</p>{{end}}
</main>` + siteFooterHTML + `</body></html>`))

// ServeLLMsFullTxt 处理 /p/{slug}/llms-full.txt 请求并返回全部公开文档拼接后的 Markdown 全文。
func (h *Handler) ServeLLMsFullTxt(w http.ResponseWriter, r *http.Request) {
	// 读取空间 slug 路由参数。
	slug := chi.URLParam(r, "slug")
	// 加载并校验公开团队空间。
	sp, ok := h.loadPublicSpace(r, slug)
	// 空间不存在或未公开时返回 404。
	if !ok {
		http.NotFound(w, r)
		return
	}
	// 查询空间下所有已发布公开文档。
	docs, err := h.loadPublicDocs(r, sp.ID)
	// 数据库查询失败时返回 500。
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// 拼接全文 Markdown 并转为字节切片。
	body := []byte(BuildLLMsFullTxt(sp, docs))
	// 携带 ETag 协商缓存头写出 Markdown 响应。
	serveWithETag(w, r, "text/markdown; charset=utf-8", body)
}

// serveWithETag 设置内容类型、缓存头与 ETag，并在 If-None-Match 命中时返回 304。
func serveWithETag(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	// 基于响应体计算强 ETag。
	etag := computeETag(body)
	// 设置响应内容类型。
	w.Header().Set("Content-Type", contentType)
	// 允许公共缓存 60 秒。
	w.Header().Set("Cache-Control", "public, max-age=60")
	// 写入 ETag 响应头。
	w.Header().Set("ETag", etag)
	// 客户端缓存仍有效时返回 304 Not Modified 且不发送响应体。
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	// 返回 200 并写出响应体（忽略写入错误）。
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}


// ServeSpaceIndex 渲染公开团队空间首页（支持普通文档列表与 FAQ 折叠视图）。
func (h *Handler) ServeSpaceIndex(w http.ResponseWriter, r *http.Request) {
	// 读取空间 slug 路由参数。
	slug := chi.URLParam(r, "slug")
	// 加载并校验公开空间。
	sp, ok := h.loadPublicSpace(r, slug)
	// 空间不存在或未公开时返回 404。
	if !ok {
		http.NotFound(w, r)
		return
	}
	// 查询空间下所有已发布公开文档。
	docs, err := h.loadPublicDocs(r, sp.ID)
	// 数据库查询失败时返回 500。
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// faqItem 表示 FAQ 视图模式下单条问答折叠项的模板数据。
	type faqItem struct {
		// Slug 为对应文档路径别名。
		Slug string
		// Title 为折叠项标题。
		Title string
		// Body 为渲染后的安全 HTML 正文。
		Body template.HTML
	}
	// 仅在默认视图为 faq 时预渲染所有文档正文作为折叠内容。
	var faqs []faqItem
	needPreview := false
	texts := getPublicTexts(resolvePublicLocale(r))
	if sp.DefaultView == "faq" {
		for _, d := range docs {
			_, _, body := chunker.ParseFrontmatter(d.ContentMd)
			atts := h.listDocumentAttachments(r, sp.ID, d.ID)
			if h.hasNonImageAttachment(r, sp.ID, body, atts) {
				needPreview = true
			}
			htmlBody := string(h.renderMD(body, sp.Slug)) + renderAttachmentSection(atts, "/p/"+sp.Slug+"/assets/", texts.DownloadAttachment, texts.AttachmentsHeading)
			faqs = append(faqs, faqItem{Slug: d.Slug, Title: d.Title, Body: template.HTML(htmlBody)})
		}
	}
	data := map[string]any{
		"Space":     sp,
		"Docs":      docs,
		"FAQs":      faqs,
		"IsFAQ":     sp.DefaultView == "faq",
		"PreviewJS": template.HTML(previewScriptTag(needPreview)),
		"AccentCSS": accentStyle(sp.BrandAccent),
		"T":         texts,
	}
	// 使用空间首页模板输出 HTML 响应。
	renderTemplate(w, indexTmpl, data)
}

// ServeDoc 渲染公开空间内的单篇文档页面（/p/{slug}/{docSlug}），带 30 秒渲染结果缓存。
func (h *Handler) ServeDoc(w http.ResponseWriter, r *http.Request) {
	// 读取空间 slug 与文档 slug 路由参数。
	slug := chi.URLParam(r, "slug")
	docSlug := chi.URLParam(r, "docSlug")
	// 根据请求头与 Cookie 解析界面语言。
	locale := resolvePublicLocale(r)
	// 加载对应语言文案。
	texts := getPublicTexts(locale)
	// 先加载公开空间与文档，再用附件指纹构造缓存键，避免附件变更后仍命中旧 HTML。
	sp, ok := h.loadPublicSpace(r, slug)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var d publicDoc
	err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT id, slug, title, doc_type, content_md, published_at
		FROM documents
		WHERE space_id = $1 AND slug = $2
		  AND deleted_at IS NULL AND is_folder = false
		  AND status = 'published'
		  AND (visibility IS NULL OR visibility = 'public')
	`, sp.ID, docSlug).Scan(&d.ID, &d.Slug, &d.Title, &d.DocType, &d.ContentMd, &d.PublishedAt)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	atts := h.listDocumentAttachments(r, sp.ID, d.ID)
	cacheKey := "doc:" + slug + ":" + docSlug + ":" + texts.Lang + ":" + attachmentsFingerprint(atts)
	if cached, hit := h.getCached(cacheKey); hit {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Add("Vary", "Accept-Language")
		w.Header().Add("Vary", "Cookie")
		_, _ = w.Write(cached)
		return
	}
	docs, _ := h.loadPublicDocs(r, sp.ID)
	_, _, body := chunker.ParseFrontmatter(d.ContentMd)
	body = resolvePublicWikiLinks(body, sp.Slug, docs)
	needPreview := h.hasNonImageAttachment(r, sp.ID, body, atts)
	data := map[string]any{
		"Space":        sp,
		"Doc":          d,
		"Docs":         docs,
		"Body":         h.renderMD(body, sp.Slug),
		"Attachments":  template.HTML(renderAttachmentSection(atts, "/p/"+sp.Slug+"/assets/", texts.DownloadAttachment, texts.AttachmentsHeading)),
		"PreviewJS":    template.HTML(previewScriptTag(needPreview)),
		"AccentCSS":    accentStyle(sp.BrandAccent),
		"T":            texts,
	}
	// 先渲染到内存缓冲区以便写入缓存后再输出给客户端。
	var buf bytes.Buffer
	if err := docTmpl.Execute(&buf, data); err == nil {
		// 缓存渲染完成的 HTML 30 秒。
		h.setCached(cacheKey, buf.Bytes(), 30*time.Second)
		// 设置 HTML 类型、防嗅探与语言缓存变化头。
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Add("Vary", "Accept-Language")
		w.Header().Add("Vary", "Cookie")
		// 写出已渲染 HTML 内容（忽略写入错误）。
		_, _ = w.Write(buf.Bytes())
		return
	}
	// 缓冲渲染失败时回退直接向响应写入器执行模板渲染。
	renderTemplate(w, docTmpl, data)
}

// ServeShare 处理 /s/{token} 分享链接页面请求，支持密码保护门禁与可选匿名 AI 问答区域。
func (h *Handler) ServeShare(w http.ResponseWriter, r *http.Request) {
	// 读取分享令牌路由参数。
	token := chi.URLParam(r, "token")
	// 加载当前请求语言对应的文案。
	texts := getPublicTexts(resolvePublicLocale(r))
	// 声明用于扫描 share_links 表的字段变量。
	var (
		targetType string     // 分享目标类型（document 或其他即 space）。
		targetID   uuid.UUID  // 分享目标主键 UUID。
		passHash   *string    // 访问密码哈希；为空或 nil 表示无需密码。
		allowAIQA  bool       // 是否开启分享页 AI 问答功能。
		expiresAt  *time.Time // 链接过期时间；nil 表示永久有效。
		revokedAt  *time.Time // 链接撤销时间；非 nil 表示已撤销。
	)
	// 按令牌查询分享链接记录。
	err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT target_type, target_id, password_hash, allow_ai_qa, expires_at, revoked_at
		FROM share_links WHERE token = $1
	`, token).Scan(&targetType, &targetID, &passHash, &allowAIQA, &expiresAt, &revokedAt)
	// 记录不存在、已撤销或已过期时返回 404 错误提示。
	if err != nil || revokedAt != nil || (expiresAt != nil && expiresAt.Before(time.Now())) {
		http.Error(w, texts.ShareNotFound, http.StatusNotFound)
		return
	}

	// 若设置了访问密码，则验证分享会话凭证；未通过时展示密码输入页。
	if passHash != nil && *passHash != "" {
		// 优先读取自定义请求头中的会话凭证。
		session := r.Header.Get("X-Share-Session")
		// 请求头为空时回退读取以令牌前 8 位命名的 Cookie。
		if session == "" {
			// 读取 Cookie 并忽略缺失错误。
			if c, cErr := r.Cookie("sw_share_" + token[:min(len(token), 8)]); cErr == nil {
				session = c.Value
			}
		}
		// 校验会话签名失败时渲染密码验证表单页。
		if !share.VerifyShareSession(h.cfg.JWTSecret, token, session) {
			renderTemplate(w, passwordTmpl, map[string]any{"Token": token, "T": texts})
			return
		}
	}

	// 声明待展示内容的标题与 Markdown 正文。
	var title, content string
	// 单文档分享分支：读取未删除文档的标题与内容。
	var spaceID uuid.UUID
	if targetType == "document" {
		if err := h.rt.Pool().QueryRow(r.Context(), `SELECT space_id, title, content_md FROM documents WHERE id = $1 AND deleted_at IS NULL`, targetID).Scan(&spaceID, &title, &content); err != nil {
			http.NotFound(w, r)
			return
		}
	} else {
		if err := h.rt.Pool().QueryRow(r.Context(), `SELECT name, COALESCE(description, '') FROM spaces WHERE id = $1`, targetID).Scan(&title, &content); err != nil {
			http.NotFound(w, r)
			return
		}
		spaceID = targetID
	}
	_, _, body := chunker.ParseFrontmatter(content)
	var atts []publicAttachment
	needPreview := false
	attachHTML := ""
	if targetType == "document" {
		atts = h.listDocumentAttachments(r, spaceID, targetID)
		needPreview = h.hasNonImageAttachment(r, spaceID, body, atts)
		attachHTML = renderAttachmentSection(atts, "/s/"+token+"/assets/", texts.DownloadAttachment, texts.AttachmentsHeading)
	} else {
		needPreview = h.hasNonImageAttachment(r, spaceID, body, nil)
	}
	renderTemplate(w, shareTmpl, map[string]any{
		"Title":       title,
		"Body":        h.renderMDShare(body, token),
		"Token":       token,
		"AllowAIQA":   allowAIQA,
		"Attachments": template.HTML(attachHTML),
		"PreviewJS":   template.HTML(previewScriptTag(needPreview)),
		"T":           texts,
	})
}

// renderMD 将 Markdown 转换为 HTML，并在公开空间上下文中将内部附件路径重写为公开附件路径。
func (h *Handler) renderMD(md, publicSpaceSlug string) template.HTML {
	if publicSpaceSlug != "" {
		md = strings.ReplaceAll(md, "/api/v1/assets/", "/p/"+publicSpaceSlug+"/assets/")
	}
	var buf bytes.Buffer
	_ = h.md.Convert([]byte(md), &buf)
	return template.HTML(buf.String())
}

// renderMDShare 将分享正文中的站内附件路径重写为当前分享令牌可访问的地址。
func (h *Handler) renderMDShare(md, token string) template.HTML {
	md = strings.ReplaceAll(md, "/api/v1/assets/", "/s/"+token+"/assets/")
	var buf bytes.Buffer
	_ = h.md.Convert([]byte(md), &buf)
	return template.HTML(buf.String())
}

// renderTemplate 设置统一的 HTML 安全响应头并执行给定模板。
func renderTemplate(w http.ResponseWriter, tmpl *template.Template, data any) {
	// 设置 HTML 内容类型与 UTF-8 字符集。
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// 禁止浏览器 MIME 类型嗅探。
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// 声明响应受 Accept-Language 与 Cookie 影响，便于代理正确缓存。
	w.Header().Add("Vary", "Accept-Language")
	w.Header().Add("Vary", "Cookie")
	// 执行模板并直接写出到响应流（忽略写入错误）。
	_ = tmpl.Execute(w, data)
}

// min 返回两个整数中较小的一个。
func min(a, b int) int {
	// a 小于 b 时返回 a。
	if a < b {
		return a
	}
	// 否则返回 b。
	return b
}

// langToggleBtn 定义顶部导航栏中用于切换中英文 Cookie 并刷新页面的按钮 HTML 片段。
const langToggleBtn = `<button type="button" class="mode-btn" title="{{.T.LangToggleTitle}}" onclick="document.cookie='locale={{.T.NextLang}};path=/;max-age=31536000;samesite=lax';location.reload()">{{.T.LangToggle}}</button>`

// modeToggleBtn 定义顶部导航栏中用于切换明暗主题并持久化到 Cookie 的按钮 HTML 片段。
const modeToggleBtn = `<button type="button" class="mode-btn" onclick="var r=document.documentElement;var n=r.dataset.mode==='light'?'dark':'light';r.dataset.mode=n;document.cookie='mode='+n+';path=/;max-age=31536000;samesite=lax'">{{.T.ModeToggle}}</button>`

// baseStyleAndHead 定义所有公开站与分享页共用的 HTML 头部、Zero-FOUC 主题初始化脚本与基础 CSS。
const baseStyleAndHead = `<!DOCTYPE html><html lang="{{.T.Lang}}" data-mode="dark" data-preset="midnight"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" type="image/png" href="/favicon.png"><link rel="apple-touch-icon" sizes="180x180" href="/apple-touch-icon.png">
<script>(function(){try{var c=document.cookie.match(/(?:^|; )mode=([^;]*)/);var p=document.cookie.match(/(?:^|; )preset=([^;]*)/);var m=(c&&decodeURIComponent(c[1]))||'dark';if(m==='system'){m=matchMedia('(prefers-color-scheme:dark)').matches?'dark':'light'}document.documentElement.dataset.mode=m==='light'?'light':'dark';document.documentElement.dataset.preset=(p&&decodeURIComponent(p[1]))||'midnight'}catch(e){}})();</script>
<style>
:root,html[data-mode=dark]{--bg:#0f141e;--surface:#161d2b;--border:#2a3548;--text:#e2e8f0;--muted:#94a3b8;--accent:#3b82f6}
html[data-mode=light]{--bg:#f8fafc;--surface:#fff;--border:#e2e8f0;--text:#0f172a;--muted:#64748b;--accent:#2563eb}
body{margin:0;background:var(--bg);color:var(--text);font-family:system-ui,"PingFang SC",sans-serif;line-height:1.7}
header{display:flex;align-items:center;gap:12px;padding:12px 24px;background:var(--surface);border-bottom:1px solid var(--border)}
header a{color:var(--text);text-decoration:none;font-weight:600}
main{max-width:900px;margin:28px auto;padding:0 20px}
pre{background:var(--surface);border:1px solid var(--border);padding:12px;border-radius:8px;overflow-x:auto}
table{border-collapse:collapse;display:block;overflow-x:auto}th,td{border:1px solid var(--border);padding:6px 10px}
.list a,.post-card{display:block;padding:14px 16px;margin:10px 0;background:var(--surface);border:1px solid var(--border);border-radius:10px;color:var(--text);text-decoration:none}
.list a:hover,.post-card:hover{border-color:var(--accent)}
.post-card h2{margin:0 0 6px;font-size:18px}.post-card h2 a{color:var(--accent);text-decoration:none}
details{background:var(--surface);border:1px solid var(--border);border-radius:10px;padding:10px 14px;margin:10px 0}
.muted{color:var(--muted);font-size:13px}.pill{margin-left:auto;font-size:12px;color:var(--accent);text-decoration:none}.pill-lite{font-size:12px;color:var(--accent);text-decoration:none}
.mode-btn{background:var(--bg);color:var(--text);border:1px solid var(--border);border-radius:6px;padding:4px 10px;font-size:12px;cursor:pointer;white-space:nowrap}
img{max-width:100%;border-radius:8px}
.pub-attachments{margin:24px 0;padding:14px 16px;background:var(--surface);border:1px solid var(--border);border-radius:10px}
.pub-attachments h2{margin:0 0 10px;font-size:16px}
.pub-attachments ul{margin:0;padding:0;list-style:none;display:grid;gap:8px}
.pub-attachment{display:flex;flex-wrap:wrap;gap:8px;align-items:center}
.pub-attachment a{color:var(--accent)}
a[href*="/assets/"]{color:var(--accent);word-break:break-all}
button{background:var(--accent);color:#fff;border:0;border-radius:8px;padding:8px 14px;cursor:pointer}
input{background:var(--bg);color:var(--text);border:1px solid var(--border);border-radius:8px;padding:8px 12px;width:100%;box-sizing:border-box}
.site-footer{max-width:900px;margin:32px auto 24px;padding:12px 20px 0;border-top:1px solid var(--border);color:var(--muted);font-size:12px;text-align:center;font-variant-numeric:tabular-nums}
</style>`

// indexTmpl 为公开空间首页（文档列表/FAQ 视图）的预编译 HTML 模板。
var indexTmpl = template.Must(template.New("index").Funcs(templateFuncs).Parse(baseStyleAndHead + `<title>{{.Space.Name}} - SynapWiki</title>{{if .AccentCSS}}<style>{{.AccentCSS}}</style>{{end}}</head><body>
<header><a href="/p/{{.Space.Slug}}" style="display:inline-flex;align-items:center;gap:8px">{{if .Space.BrandLogo}}<img src="{{.Space.BrandLogo}}" alt="" style="width:24px;height:24px;border-radius:6px;object-fit:contain">{{end}}{{.Space.Name}}</a><a class="pill" href="/p/{{.Space.Slug}}/blog">{{.T.BlogNav}}</a><a class="pill-lite" href="/p/{{.Space.Slug}}/llms.txt">/llms.txt</a>` + langToggleBtn + modeToggleBtn + `</header>
<main><h1>{{.Space.Name}}</h1>{{if .Space.Description}}<p class="muted">{{.Space.Description}}</p>{{end}}
{{if .IsFAQ}}{{range .FAQs}}<details><summary><strong>{{.Title}}</strong></summary>{{.Body}}</details>{{end}}
{{else}}<div class="list">{{range .Docs}}<a href="/p/{{$.Space.Slug}}/{{.Slug}}"><strong>{{.Title}}</strong> <span class="muted">· {{.DocType}}</span></a>{{else}}<p class="muted">{{.T.NoPublicDocs}}</p>{{end}}</div>{{end}}
</main>{{if .PreviewJS}}{{.PreviewJS}}{{end}}` + siteFooterHTML + `</body></html>`))

// docTmpl 为公开空间单篇文档页面的预编译 HTML 模板。
var docTmpl = template.Must(template.New("doc").Funcs(templateFuncs).Parse(baseStyleAndHead + `<title>{{.Doc.Title}} - {{.Space.Name}}</title><meta name="description" content="{{.Doc.Title}}">{{if .AccentCSS}}<style>{{.AccentCSS}}</style>{{end}}</head><body>
<header><a href="/p/{{.Space.Slug}}" style="display:inline-flex;align-items:center;gap:8px">{{if .Space.BrandLogo}}<img src="{{.Space.BrandLogo}}" alt="" style="width:24px;height:24px;border-radius:6px;object-fit:contain">{{end}}← {{.Space.Name}}</a><a class="pill" href="/p/{{.Space.Slug}}/llms-full.txt">/llms-full.txt</a>` + langToggleBtn + modeToggleBtn + `</header>
<main><article><h1>{{.Doc.Title}}</h1>{{.Body}}{{.Attachments}}</article></main>{{if .PreviewJS}}{{.PreviewJS}}{{end}}` + siteFooterHTML + `</body></html>`))

// shareTmpl 为加密/公开分享内容展示页（含可选匿名 AI 问答表单）的预编译 HTML 模板。
var shareTmpl = template.Must(template.New("share").Funcs(templateFuncs).Parse(baseStyleAndHead + `<title>{{.Title}} - {{.T.ShareTitle}}</title></head><body>
<header><strong>{{.T.ShareTitle}}</strong><span style="margin-left:auto"></span>` + langToggleBtn + modeToggleBtn + `</header>
<main><article><h1>{{.Title}}</h1>{{.Body}}{{.Attachments}}</article>
{{if .AllowAIQA}}<section style="margin-top:28px;padding:16px;background:var(--surface);border:1px solid var(--border);border-radius:12px">
<h3 style="margin:0 0 8px">{{.T.ShareAIHeading}}</h3>
<form id="sw-ask" style="display:flex;gap:8px"><input id="sw-q" placeholder="{{.T.ShareAIPlaceholder}}" required><button type="submit">{{.T.ShareAISubmit}}</button></form>
<div id="sw-a" style="margin-top:10px;white-space:pre-wrap;font-size:14px"></div>
<script>document.getElementById('sw-ask').addEventListener('submit',async function(ev){ev.preventDefault();var out=document.getElementById('sw-a');out.textContent='{{.T.ShareAILoading}}';var r=await fetch('/api/v1/public/shares/{{.Token}}/ask',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({question:document.getElementById('sw-q').value})});var j=await r.json().catch(function(){return null});if(!r.ok){out.textContent=(j&&j.error&&j.error.message)||'{{.T.ShareAIError}}';return}out.textContent=(j&&j.data&&j.data.answer)||''});</script>
</section>{{end}}</main>{{if .PreviewJS}}{{.PreviewJS}}{{end}}` + siteFooterHTML + `</body></html>`))

// passwordTmpl 为受密码保护分享链接的访问密码校验表单模板。
var passwordTmpl = template.Must(template.New("pwd").Funcs(templateFuncs).Parse(baseStyleAndHead + `<title>{{.T.PwdTitle}}</title></head><body>
<header><strong>{{.T.PwdHeader}}</strong><span style="margin-left:auto"></span>` + langToggleBtn + `</header>
<main style="max-width:400px"><h1>{{.T.PwdHeading}}</h1>
<form id="f"><input id="p" type="password" placeholder="{{.T.PwdPlaceholder}}" required><p id="e" style="color:#f87171"></p><button type="submit">{{.T.PwdSubmit}}</button></form>
<script>document.getElementById('f').addEventListener('submit',async function(ev){ev.preventDefault();var r=await fetch('/api/v1/public/shares/{{.Token}}/verify',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({password:document.getElementById('p').value})});if(r.ok){location.reload()}else{document.getElementById('e').textContent='{{.T.PwdError}}'}});</script>
</main>` + siteFooterHTML + `</body></html>`))
