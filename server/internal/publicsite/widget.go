// widget.go 实现可嵌入第三方的只读搜索挂件脚本、公开文档 JSON 检索及多语言文档 SSR 渲染。

package publicsite

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/synapwiki/synapwiki/server/internal/rag/chunker"
)

// ServeWidgetJS 返回可嵌入任意文档/产品的轻量只读搜索挂件脚本（/p/{slug}/widget.js）。
func (h *Handler) ServeWidgetJS(w http.ResponseWriter, r *http.Request) {
	// 从路由参数读取目标公开空间 slug。
	slug := chi.URLParam(r, "slug")
	// 加载并校验空间是否公开存在。
	sp, ok := h.loadPublicSpace(r, slug)
	// 空间不存在或未公开时返回 404。
	if !ok {
		http.NotFound(w, r)
		return
	}
	// 计算当前请求对应的站外访问基础 URL。
	base := requestBaseURL(r)
	// 读取空间配置的品牌强调色。
	accent := sp.BrandAccent
	// 未配置有效强调色时使用默认蓝色。
	if accent == "" {
		accent = "#3b82f6"
	}
	// 根据请求语言偏好加载挂件按钮、占位符与状态文案。
	texts := getPublicTexts(resolvePublicLocale(r))
	// 使用 %q 安全转义各动态字符串，拼装自包含的立即执行挂件脚本（IIFE）。
	js := fmt.Sprintf(`(function(){
  if(document.getElementById('sw-widget-root'))return;
  var base=%q,slug=%q,accent=%q,title=%q;
  var root=document.createElement('div');root.id='sw-widget-root';
  root.style.cssText='position:fixed;right:20px;bottom:20px;z-index:2147483000;font-family:system-ui,sans-serif;';
  var btn=document.createElement('button');btn.textContent=%q;
  btn.style.cssText='background:'+accent+';color:#fff;border:0;border-radius:999px;padding:10px 16px;font-size:13px;font-weight:600;cursor:pointer;box-shadow:0 8px 24px rgba(0,0,0,.22);';
  var panel=document.createElement('div');
  panel.style.cssText='display:none;position:absolute;right:0;bottom:52px;width:320px;max-height:420px;overflow:auto;background:#111827;color:#f3f4f6;border:1px solid #374151;border-radius:12px;padding:12px;box-shadow:0 16px 40px rgba(0,0,0,.35);';
  var hdr=document.createElement('div');hdr.style.cssText='display:flex;justify-content:space-between;align-items:center;margin-bottom:8px;font-size:13px;font-weight:600;';
  var ht=document.createElement('span');ht.textContent=title;
  var link=document.createElement('a');link.href=base+'/p/'+slug;link.target='_blank';link.rel='noopener noreferrer';link.textContent=%q;link.style.cssText='color:'+accent+';font-size:12px;text-decoration:none;';
  hdr.appendChild(ht);hdr.appendChild(link);
  var inp=document.createElement('input');inp.type='search';inp.placeholder=%q;
  inp.style.cssText='width:100%%;box-sizing:border-box;padding:7px 10px;border-radius:8px;border:1px solid #4b5563;background:#0b1120;color:#f3f4f6;font-size:13px;margin-bottom:8px;';
  var list=document.createElement('div');list.style.cssText='display:grid;gap:6px;';
  panel.appendChild(hdr);panel.appendChild(inp);panel.appendChild(list);
  root.appendChild(panel);root.appendChild(btn);document.body.appendChild(root);
  btn.onclick=function(){panel.style.display=panel.style.display==='none'?'block':'none';if(panel.style.display==='block')inp.focus();};
  var timer=null;
  inp.oninput=function(){
    clearTimeout(timer);
    var q=inp.value.trim();
    timer=setTimeout(function(){
      if(!q){list.textContent='';return;}
      fetch(base+'/p/'+slug+'/search?q='+encodeURIComponent(q)).then(function(r){return r.json();}).then(function(d){
        list.textContent='';
        var items=(d&&d.items)||[];
        if(!items.length){var p=document.createElement('div');p.textContent=%q;p.style.cssText='color:#9ca3af;font-size:12px;';list.appendChild(p);return;}
        items.forEach(function(it){
          var a=document.createElement('a');a.href=base+it.url;a.target='_blank';a.rel='noopener noreferrer';
          a.style.cssText='display:block;padding:8px;border-radius:8px;background:#1f2937;color:#f3f4f6;text-decoration:none;font-size:12.5px;';
          a.textContent=it.title;list.appendChild(a);
        });
      }).catch(function(){list.textContent=%q;});
    },220);
  };
})();`, base, sp.Slug, accent, sp.Name, texts.WidgetOpenBtn, texts.WidgetOpenSite, texts.WidgetPlaceholder, texts.WidgetNoResults, texts.WidgetFailed)
	// 设置 JavaScript MIME 类型与 UTF-8 编码。
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	// 允许任意第三方站点跨域加载此挂件脚本。
	w.Header().Set("Access-Control-Allow-Origin", "*")
	// 允许浏览器与 CDN 缓存 5 分钟。
	w.Header().Set("Cache-Control", "public, max-age=300")
	// 提示缓存按语言请求头区分响应版本。
	w.Header().Add("Vary", "Accept-Language")
	// 提示缓存按 Cookie（locale）区分响应版本。
	w.Header().Add("Vary", "Cookie")
	// 写出挂件脚本文本（忽略写入错误）。
	_, _ = w.Write([]byte(js))
}

// ServePublicSearch 为公开站挂件提供仅限 public + published 文档的只读 JSON 检索。
func (h *Handler) ServePublicSearch(w http.ResponseWriter, r *http.Request) {
	// 从路由参数读取公开空间 slug。
	slug := chi.URLParam(r, "slug")
	// 加载并校验公开空间。
	sp, ok := h.loadPublicSpace(r, slug)
	// 空间不存在或未公开时返回 404。
	if !ok {
		http.NotFound(w, r)
		return
	}
	// 读取查询词参数，去除首尾空白并转小写以便不区分大小写匹配。
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	// 加载空间下所有公开且已发布的文档。
	docs, err := h.loadPublicDocs(r, sp.ID)
	// 数据库查询失败时返回 500。
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// hit 表示返回给挂件的单条检索命中记录。
	type hit struct {
		// Title 为文档标题。
		Title string `json:"title"`
		// Slug 为文档路径别名。
		Slug string `json:"slug"`
		// URL 为文档公开访问相对路径。
		URL string `json:"url"`
		// DocType 为文档类型（如 doc、blog、faq）。
		DocType string `json:"doc_type"`
	}
	// 初始化空切片确保无结果时 JSON 序列化为 [] 而非 null。
	items := []hit{}
	// 顺序扫描公开文档执行标题与正文子串匹配。
	for _, d := range docs {
		// 若提供了查询词，则过滤掉标题和正文均未命中的文档。
		if q != "" {
			if !strings.Contains(strings.ToLower(d.Title), q) && !strings.Contains(strings.ToLower(d.ContentMd), q) {
				continue
			}
		}
		// 将命中文档转换为响应条目并加入列表。
		items = append(items, hit{
			Title:   d.Title,
			Slug:    d.Slug,
			URL:     "/p/" + sp.Slug + "/" + d.Slug,
			DocType: d.DocType,
		})
		// 单次检索最多返回 12 条结果以控制挂件面板高度与体积。
		if len(items) >= 12 {
			break
		}
	}
	// 设置 JSON 响应类型与 UTF-8 字符集。
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// 允许任意第三方站点跨域调用公开只读检索接口。
	w.Header().Set("Access-Control-Allow-Origin", "*")
	// 将命中条目列表编码为 JSON 响应体（忽略编码错误）。
	_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
}

// ServeDocByLocale 按 locale 渲染公开文档（/p/{slug}/{locale}/{docSlug}）。
func (h *Handler) ServeDocByLocale(w http.ResponseWriter, r *http.Request) {
	// 读取空间 slug、语言代码与文档 slug 路由参数。
	slug := chi.URLParam(r, "slug")
	locale := strings.TrimSpace(chi.URLParam(r, "locale"))
	docSlug := chi.URLParam(r, "docSlug")
	// 加载并校验公开团队空间。
	sp, ok := h.loadPublicSpace(r, slug)
	// 空间不存在或未公开时返回 404。
	if !ok {
		http.NotFound(w, r)
		return
	}
	// 声明目标文档结构体。
	var d publicDoc
	// 精确按空间、slug、locale 查询未删除、非文件夹且已发布公开的文档。
	err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT id, slug, title, doc_type, content_md, published_at
		FROM documents
		WHERE space_id = $1 AND slug = $2 AND locale = $3
		  AND deleted_at IS NULL AND is_folder = false
		  AND status = 'published'
		  AND (visibility IS NULL OR visibility = 'public')
	`, sp.ID, docSlug, locale).Scan(&d.ID, &d.Slug, &d.Title, &d.DocType, &d.ContentMd, &d.PublishedAt)
	// 未找到匹配文档或查询出错时返回 404。
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// 加载空间内其余公开文档，用于解析正文中的 [[WikiLink]] 内部链接（忽略失败以保证主文档可渲染）。
	docs, _ := h.loadPublicDocs(r, sp.ID)
	// 剥离文档 frontmatter 提取纯 Markdown 正文。
	_, _, body := chunker.ParseFrontmatter(d.ContentMd)
	// 将正文中的双向链接仅解析到已发布的公开文档。
	body = resolvePublicWikiLinks(body, sp.Slug, docs)
	// 优先按路由指定的 locale 选择界面文案。
	texts := getPublicTexts(locale)
	// 若路径 locale 非受支持语言，则回退按请求头/Cookie 解析语言。
	if normalizePublicLocale(locale) == "" {
		texts = getPublicTexts(resolvePublicLocale(r))
	}
	atts := h.listDocumentAttachments(r, sp.ID, d.ID)
	needPreview := h.hasNonImageAttachment(r, sp.ID, body, atts)
	// 组装文档模板渲染数据。
	data := map[string]any{
		"Space":       sp,
		"Doc":         d,
		"Docs":        docs,
		"Body":        h.renderMD(body, sp.Slug),
		"Attachments": template.HTML(renderAttachmentSection(atts, "/p/"+sp.Slug+"/assets/", texts.DownloadAttachment, texts.AttachmentsHeading)),
		"PreviewJS":   template.HTML(previewScriptTag(needPreview)),
		"AccentCSS":   accentStyle(sp.BrandAccent),
		"T":           texts,
	}
	// 使用共享文档模板输出 HTML 响应。
	renderTemplate(w, docTmpl, data)
}
