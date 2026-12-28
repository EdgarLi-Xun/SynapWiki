// feeds.go 实现公开站 RSS 2.0 / Atom 1.0 订阅源生成与自定义域名路由重写中间件。

package publicsite

import (
	"encoding/xml"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// rssFeed 表示 RSS 2.0 订阅源的根 XML 节点。
type rssFeed struct {
	// XMLName 指定根节点标签名为 rss。
	XMLName xml.Name `xml:"rss"`
	// Version 为 RSS 规范版本号属性（固定输出 "2.0"）。
	Version string `xml:"version,attr"`
	// Channel 为订阅源频道主体信息。
	Channel rssChannel `xml:"channel"`
}

// rssChannel 表示 RSS 2.0 订阅源中的 channel 节点。
type rssChannel struct {
	// Title 为公开空间名称。
	Title string `xml:"title"`
	// Link 为公开空间首页绝对 URL。
	Link string `xml:"link"`
	// Description 为公开空间简介文本。
	Description string `xml:"description"`
	// Items 为订阅源下的文档条目列表。
	Items []rssItem `xml:"item"`
}

// rssItem 表示 RSS 2.0 订阅源中的单条文档 item 节点。
type rssItem struct {
	// Title 为文档标题。
	Title string `xml:"title"`
	// Link 为文档公开访问绝对 URL。
	Link string `xml:"link"`
	// GUID 为文档唯一标识（使用文档 UUID 字符串）。
	GUID string `xml:"guid"`
	// PubDate 为 RFC1123Z 格式的发布时间；未记录发布时间时省略。
	PubDate string `xml:"pubDate,omitempty"`
}

// atomFeed 表示 Atom 1.0 订阅源的根 feed XML 节点。
type atomFeed struct {
	// XMLName 指定根节点标签名为 feed。
	XMLName xml.Name `xml:"feed"`
	// XMLNS 为 Atom 1.0 命名空间 URI 属性。
	XMLNS string `xml:"xmlns,attr"`
	// Title 为公开空间名称。
	Title string `xml:"title"`
	// ID 为公开空间首页绝对 URL，作为订阅源全局唯一标识。
	ID string `xml:"id"`
	// Updated 为 RFC3339 格式的订阅源最近更新时间。
	Updated string `xml:"updated"`
	// Entries 为订阅源下的文档条目列表。
	Entries []atomEntry `xml:"entry"`
}

// atomEntry 表示 Atom 1.0 订阅源中的单条文档 entry 节点。
type atomEntry struct {
	// Title 为文档标题。
	Title string `xml:"title"`
	// ID 为文档公开访问绝对 URL，作为条目唯一标识。
	ID string `xml:"id"`
	// Link 为文档链接元素。
	Link atomLink `xml:"link"`
	// Updated 为 RFC3339 格式的条目更新时间。
	Updated string `xml:"updated"`
}

// atomLink 表示 Atom 1.0 条目中的 link 元素。
type atomLink struct {
	// Href 为目标链接绝对 URL 属性。
	Href string `xml:"href,attr"`
}

// BuildRSSXML 生成标准 RSS 2.0 XML（仅含公开已发布文档）。
func BuildRSSXML(baseURL string, sp publicSpace, docs []publicDoc) ([]byte, error) {
	// 预分配 RSS 条目切片，容量与文档数量一致。
	items := make([]rssItem, 0, len(docs))
	// 遍历公开文档并构造对应的 RSS 条目。
	for _, d := range docs {
		// 拼接去除末尾斜杠的基础地址与文档路径。
		link := strings.TrimRight(baseURL, "/") + "/p/" + sp.Slug + "/" + d.Slug
		// 初始化发布时间字符串。
		pub := ""
		// 若存在发布时间，则转为 UTC 并按 RFC1123Z 格式化。
		if d.PublishedAt != nil {
			pub = d.PublishedAt.UTC().Format(time.RFC1123Z)
		}
		// 追加当前文档对应的 RSS 条目。
		items = append(items, rssItem{Title: d.Title, Link: link, GUID: d.ID.String(), PubDate: pub})
	}
	// 组装完整的 RSS 2.0 根结构体。
	feed := rssFeed{
		Version: "2.0",
		Channel: rssChannel{
			Title:       sp.Name,
			Link:        strings.TrimRight(baseURL, "/") + "/p/" + sp.Slug,
			Description: sp.Description,
			Items:       items,
		},
	}
	// 将结构体序列化为带双空格缩进的 XML 字节切片。
	raw, err := xml.MarshalIndent(feed, "", "  ")
	// 序列化失败时向上返回错误。
	if err != nil {
		return nil, err
	}
	// 在输出前拼接标准 XML 声明头。
	return append([]byte(xml.Header), raw...), nil
}

// BuildAtomXML 生成标准 Atom 1.0 XML。
func BuildAtomXML(baseURL string, sp publicSpace, docs []publicDoc) ([]byte, error) {
	// 预分配 Atom 条目切片，容量与文档数量一致。
	entries := make([]atomEntry, 0, len(docs))
	// 默认将当前 UTC 时间（RFC3339）作为订阅源更新时间兜底。
	updated := time.Now().UTC().Format(time.RFC3339)
	// 遍历公开文档生成 Atom 条目并取首篇发布时间作为源更新时间。
	for i, d := range docs {
		// 初始化条目时间为当前源更新时间。
		ts := updated
		// 若文档具备发布时间，则按 UTC RFC3339 格式化。
		if d.PublishedAt != nil {
			ts = d.PublishedAt.UTC().Format(time.RFC3339)
			// 首篇文档（已按发布时间倒序）的发布时间更新为整份 feed 的 updated。
			if i == 0 {
				updated = ts
			}
		}
		// 拼接文档公开访问绝对 URL。
		link := strings.TrimRight(baseURL, "/") + "/p/" + sp.Slug + "/" + d.Slug
		// 追加 Atom 条目。
		entries = append(entries, atomEntry{Title: d.Title, ID: link, Link: atomLink{Href: link}, Updated: ts})
	}
	// 组装完整的 Atom 1.0 根结构体。
	feed := atomFeed{
		XMLNS:   "http://www.w3.org/2005/Atom",
		Title:   sp.Name,
		ID:      strings.TrimRight(baseURL, "/") + "/p/" + sp.Slug,
		Updated: updated,
		Entries: entries,
	}
	// 将结构体序列化为带双空格缩进的 XML。
	raw, err := xml.MarshalIndent(feed, "", "  ")
	// 序列化失败时返回错误。
	if err != nil {
		return nil, err
	}
	// 前置标准 XML 声明头后返回。
	return append([]byte(xml.Header), raw...), nil
}

// requestBaseURL 根据当前请求的 TLS 状态、反向代理协议头与 Host 拼装基础 URL。
func requestBaseURL(r *http.Request) string {
	// 默认使用 http 协议。
	scheme := "http"
	// 若连接启用了 TLS 或前置代理标记为 https，则切换为 https。
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	// 返回不含尾部斜杠的基础 URL。
	return scheme + "://" + r.Host
}

// ServeRSS 处理 /p/{slug}/rss.xml 请求并输出公开空间的 RSS 2.0 订阅源。
func (h *Handler) ServeRSS(w http.ResponseWriter, r *http.Request) {
	// 加载路由参数对应的公开团队空间。
	sp, ok := h.loadPublicSpace(r, chi.URLParam(r, "slug"))
	// 空间不存在或未公开时返回 404。
	if !ok {
		http.NotFound(w, r)
		return
	}
	// 查询该空间下所有已发布的公开文档。
	docs, err := h.loadPublicDocs(r, sp.ID)
	// 数据库查询失败时返回 500。
	if err != nil {
		http.Error(w, "failed to load docs", http.StatusInternalServerError)
		return
	}
	// 构建 RSS 2.0 XML 内容。
	raw, err := BuildRSSXML(requestBaseURL(r), sp, docs)
	// XML 序列化失败时返回 500。
	if err != nil {
		http.Error(w, "xml error", http.StatusInternalServerError)
		return
	}
	// 设置 RSS 标准 MIME 类型与 UTF-8 字符集。
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	// 写出 XML 响应体（忽略客户端断开等写入错误）。
	_, _ = w.Write(raw)
}

// ServeAtom 处理 /p/{slug}/atom.xml 请求并输出公开空间的 Atom 1.0 订阅源。
func (h *Handler) ServeAtom(w http.ResponseWriter, r *http.Request) {
	// 加载路由参数对应的公开团队空间。
	sp, ok := h.loadPublicSpace(r, chi.URLParam(r, "slug"))
	// 空间不存在或未公开时返回 404。
	if !ok {
		http.NotFound(w, r)
		return
	}
	// 查询该空间下所有已发布的公开文档。
	docs, err := h.loadPublicDocs(r, sp.ID)
	// 数据库查询失败时返回 500。
	if err != nil {
		http.Error(w, "failed to load docs", http.StatusInternalServerError)
		return
	}
	// 构建 Atom 1.0 XML 内容。
	raw, err := BuildAtomXML(requestBaseURL(r), sp, docs)
	// XML 序列化失败时返回 500。
	if err != nil {
		http.Error(w, "xml error", http.StatusInternalServerError)
		return
	}
	// 设置 Atom 标准 MIME 类型与 UTF-8 字符集。
	w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
	// 写出 XML 响应体（忽略写入错误）。
	_, _ = w.Write(raw)
}

// CustomDomainMiddleware 将已绑定 spaces.settings.custom_domain 的公网域名路由到对应公开站。
func (h *Handler) CustomDomainMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 运行时未就绪或连接池为空时直接放行。
		if h.rt == nil || !h.rt.IsReady() || h.rt.Pool() == nil {
			next.ServeHTTP(w, r)
			return
		}
		// 去除端口号并转小写提取规范化域名。
		host := strings.ToLower(strings.Split(r.Host, ":")[0])
		// 跳过空域名、本机回环地址以及系统保留路由前缀。
		if host == "" || host == "localhost" || host == "127.0.0.1" || strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/p/") || strings.HasPrefix(r.URL.Path, "/s/") || r.URL.Path == "/healthz" || r.URL.Path == "/mcp" || isPublicStaticAssetPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		// 声明匹配的公开空间 slug。
		var slug string
		// 在公开团队空间中按 custom_domain 不区分大小写匹配域名。
		err := h.rt.Pool().QueryRow(r.Context(), `
			SELECT slug FROM spaces
			WHERE space_type = 'team' AND visibility = 'public'
			  AND lower(COALESCE(settings->>'custom_domain', '')) = $1
			LIMIT 1
		`, host).Scan(&slug)
		// 未找到绑定空间或查询异常时直接按原路径透传。
		if err != nil || slug == "" {
			next.ServeHTTP(w, r)
			return
		}
		// 克隆请求对象以避免修改调用方持有的原始 URL 状态。
		r2 := r.Clone(r.Context())
		// 根路径直接重写到空间公开站首页。
		if r.URL.Path == "/" {
			r2.URL.Path = "/p/" + slug
		} else {
			// 非根路径前置 /p/{slug} 后交给后续路由分发。
			r2.URL.Path = "/p/" + slug + r.URL.Path
		}
		// 使用重写后的请求继续执行后续处理器。
		next.ServeHTTP(w, r2)
	})
}
