package publicsite

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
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

type cacheEntry struct {
	body      []byte
	expiresAt time.Time
}

// Handler 使用 Go html/template + Goldmark 提供公开博客/文档/FAQ SSR、加密分享与 /llms.txt。
// 注：本机未装 templ CLI，先采用标准库 html/template 零依赖直出，保留共享语义变量与 Zero-FOUC 脚本。
type Handler struct {
	rt         *runtime.Runtime
	cfg        config.Config
	store      storage.Store
	models     *modelcfg.Service
	askLimiter *middleware.RateLimiter
	tokenGuard *middleware.DailyTokenGuard
	md         goldmark.Markdown
	cacheMu    sync.RWMutex
	cache      map[string]cacheEntry
}

// NewHandler 创建公开站处理器。
func NewHandler(rt *runtime.Runtime, cfg config.Config, store storage.Store) *Handler {
	return &Handler{
		rt:         rt,
		cfg:        cfg,
		store:      store,
		askLimiter: middleware.NewRateLimiter(10, time.Minute),
		tokenGuard: middleware.NewDailyTokenGuard(parsePublicDailyTokenCap()),
		md:         goldmark.New(goldmark.WithExtensions(extension.Table)),
		cache:      map[string]cacheEntry{},
	}
}

// SetAskDeps 注入公开分享匿名问答所需模型服务（默认关闭，仅当 share_links.allow_ai_qa = true 时允许）。
func (h *Handler) SetAskDeps(models *modelcfg.Service) {
	h.models = models
}

func (h *Handler) getCached(key string) ([]byte, bool) {
	h.cacheMu.RLock()
	defer h.cacheMu.RUnlock()
	ent, ok := h.cache[key]
	if !ok || time.Now().After(ent.expiresAt) {
		return nil, false
	}
	return ent.body, true
}

func (h *Handler) setCached(key string, body []byte, ttl time.Duration) {
	h.cacheMu.Lock()
	defer h.cacheMu.Unlock()
	if len(h.cache) > 128 {
		h.cache = map[string]cacheEntry{}
	}
	h.cache[key] = cacheEntry{body: body, expiresAt: time.Now().Add(ttl)}
}

type publicDoc struct {
	ID          uuid.UUID
	Slug        string
	Title       string
	DocType     string
	ContentMd   string
	PublishedAt *time.Time
}

var (
	reBrandHex    = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	rePubWikiLink = regexp.MustCompile(`\[\[([^\[\]\n|]{1,120})(?:\|([^\[\]\n]{1,120}))?\]\]`)
)

// sanitizeBrandAccent 仅放行严格 6 位十六进制颜色，防止 CSS 注入。
func sanitizeBrandAccent(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if reBrandHex.MatchString(trimmed) {
		return trimmed
	}
	return ""
}

// sanitizeLogoURL 仅允许 https:// 或站内 /p/、/api/v1/assets/ 安全路径作为空间 Logo。
func sanitizeLogoURL(raw string) string {
	u := strings.TrimSpace(raw)
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "/p/") || strings.HasPrefix(u, "/api/v1/assets/") {
		return u
	}
	return ""
}

// resolvePublicWikiLinks 仅将 [[Title]] 替换为当前空间已发布的公开文档链接，避免泄露私有文档标题或 slug。
func resolvePublicWikiLinks(md, spaceSlug string, pubDocs []publicDoc) string {
	if spaceSlug == "" || len(pubDocs) == 0 {
		return md
	}
	byTitle := map[string]string{}
	for _, d := range pubDocs {
		byTitle[strings.ToLower(strings.TrimSpace(d.Title))] = d.Slug
		byTitle[strings.ToLower(strings.TrimSpace(d.Slug))] = d.Slug
	}
	return rePubWikiLink.ReplaceAllStringFunc(md, func(raw string) string {
		m := rePubWikiLink.FindStringSubmatch(raw)
		if len(m) < 2 {
			return raw
		}
		target := strings.TrimSpace(m[1])
		label := target
		if len(m) >= 3 && strings.TrimSpace(m[2]) != "" {
			label = strings.TrimSpace(m[2])
		}
		if slug, ok := byTitle[strings.ToLower(target)]; ok {
			return fmt.Sprintf("[%s](/p/%s/%s)", label, spaceSlug, slug)
		}
		return label
	})
}

type publicSpace struct {
	ID          uuid.UUID
	Slug        string
	Name        string
	Description string
	DefaultView string
	BrandAccent string
	BrandLogo   string
}

// SpaceRoutes 挂载 /p/{slug}/* 路由。
func (h *Handler) SpaceRoutes() http.Handler {
	r := chi.NewRouter()
	r.Get("/{slug}/llms.txt", h.ServeLLMsTxt)
	r.Get("/{slug}/llms-full.txt", h.ServeLLMsFullTxt)
	r.Get("/{slug}/rss.xml", h.ServeRSS)
	r.Get("/{slug}/atom.xml", h.ServeAtom)
	r.Get("/{slug}/blog", h.ServeBlogIndex)
	r.Get("/{slug}/assets/{id}", h.ServePublicAsset)
	r.Get("/{slug}", h.ServeSpaceIndex)
	r.Get("/{slug}/", h.ServeSpaceIndex)
	r.Get("/{slug}/{docSlug}", h.ServeDoc)
	return r
}

// ShareRoutes 挂载 /s/{token} 路由。
func (h *Handler) ShareRoutes() http.Handler {
	r := chi.NewRouter()
	r.Get("/{token}", h.ServeShare)
	return r
}

func (h *Handler) loadPublicSpace(r *http.Request, slug string) (publicSpace, bool) {
	var sp publicSpace
	var desc *string
	var accent, logo string
	err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT id, slug, name, description, default_view,
		       COALESCE(settings->>'brand_accent', ''),
		       COALESCE(settings->>'brand_logo', '')
		FROM spaces
		WHERE slug = $1 AND space_type = 'team' AND visibility = 'public'
	`, slug).Scan(&sp.ID, &sp.Slug, &sp.Name, &desc, &sp.DefaultView, &accent, &logo)
	if err != nil {
		return publicSpace{}, false
	}
	if desc != nil {
		sp.Description = *desc
	}
	sp.BrandAccent = sanitizeBrandAccent(accent)
	sp.BrandLogo = sanitizeLogoURL(logo)
	return sp, true
}

func (h *Handler) loadPublicDocs(r *http.Request, spaceID uuid.UUID) ([]publicDoc, error) {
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
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []publicDoc{}
	for rows.Next() {
		var d publicDoc
		if err := rows.Scan(&d.ID, &d.Slug, &d.Title, &d.DocType, &d.ContentMd, &d.PublishedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// BuildLLMsTxt 按行业规范生成精简结构化索引。
func BuildLLMsTxt(sp publicSpace, docs []publicDoc, baseURL string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", sp.Name)
	if sp.Description != "" {
		fmt.Fprintf(&b, "> %s\n\n", sp.Description)
	}
	fmt.Fprintf(&b, "Full text: %s/p/%s/llms-full.txt\n\n## Documents\n\n", strings.TrimRight(baseURL, "/"), sp.Slug)
	for _, d := range docs {
		fmt.Fprintf(&b, "- [%s](%s/p/%s/%s) (%s)\n", d.Title, strings.TrimRight(baseURL, "/"), sp.Slug, d.Slug, d.DocType)
	}
	return b.String()
}

// BuildLLMsFullTxt 拼接公开已发布全文 Markdown。
func BuildLLMsFullTxt(sp publicSpace, docs []publicDoc) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", sp.Name)
	for _, d := range docs {
		_, _, body := chunker.ParseFrontmatter(d.ContentMd)
		fmt.Fprintf(&b, "---\n\n## %s\n\n%s\n\n", d.Title, strings.TrimSpace(body))
	}
	return b.String()
}

func computeETag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

func (h *Handler) ServeLLMsTxt(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	cacheKey := "llms:" + slug + ":" + r.Host
	if body, ok := h.getCached(cacheKey); ok {
		serveWithETag(w, r, "text/plain; charset=utf-8", body)
		return
	}
	sp, ok := h.loadPublicSpace(r, slug)
	if !ok {
		http.NotFound(w, r)
		return
	}
	docs, err := h.loadPublicDocs(r, sp.ID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	body := []byte(BuildLLMsTxt(sp, docs, scheme+"://"+r.Host))
	h.setCached(cacheKey, body, 30*time.Second)
	serveWithETag(w, r, "text/plain; charset=utf-8", body)
}

func estimateReadMinutes(md string) int {
	n := len([]rune(md))
	mins := (n + 399) / 400
	if mins < 1 {
		return 1
	}
	return mins
}

// ServeBlogIndex 渲染公开空间下的技术博客专栏列表页（/p/{slug}/blog）。
func (h *Handler) ServeBlogIndex(w http.ResponseWriter, r *http.Request) {
	sp, ok := h.loadPublicSpace(r, chi.URLParam(r, "slug"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	docs, err := h.loadPublicDocs(r, sp.ID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	type blogPost struct {
		Slug        string
		Title       string
		Excerpt     string
		Date        string
		ReadMinutes int
	}
	posts := []blogPost{}
	for _, d := range docs {
		if d.DocType != "blog" {
			continue
		}
		_, _, body := chunker.ParseFrontmatter(d.ContentMd)
		plain := strings.TrimSpace(strings.ReplaceAll(body, "#", ""))
		runes := []rune(plain)
		if len(runes) > 160 {
			plain = string(runes[:160]) + "…"
		}
		date := ""
		if d.PublishedAt != nil {
			date = d.PublishedAt.Format("2006-01-02")
		}
		posts = append(posts, blogPost{
			Slug:        d.Slug,
			Title:       d.Title,
			Excerpt:     plain,
			Date:        date,
			ReadMinutes: estimateReadMinutes(body),
		})
	}
	renderTemplate(w, blogTmpl, map[string]any{"Space": sp, "Posts": posts, "AccentCSS": accentStyle(sp.BrandAccent)})
}

func accentStyle(hexColor string) template.CSS {
	safe := sanitizeBrandAccent(hexColor)
	if safe == "" {
		return ""
	}
	return template.CSS(":root,html[data-mode=dark],html[data-mode=light]{--accent:" + safe + "}")
}

var templateFuncs = template.FuncMap{
	"appVersionLabel": func() string {
		v := strings.TrimSpace(version.Current)
		if v == "" {
			return ""
		}
		if strings.HasPrefix(v, "v") {
			return v
		}
		return "v" + v
	},
}

const siteFooterHTML = `<footer class="site-footer">SynapWiki{{with appVersionLabel}} {{.}}{{end}}</footer>`

var blogTmpl = template.Must(template.New("blog").Funcs(templateFuncs).Parse(baseStyleAndHead + `<title>{{.Space.Name}} · 技术博客</title>{{if .AccentCSS}}<style>{{.AccentCSS}}</style>{{end}}</head><body>
<header><a href="/p/{{.Space.Slug}}">← {{.Space.Name}}</a><a class="pill" href="/p/{{.Space.Slug}}/rss.xml">RSS</a><a class="pill-lite" href="/p/{{.Space.Slug}}/atom.xml">Atom</a>` + modeToggleBtn + `</header>
<main><h1>{{.Space.Name}} · 技术博客专栏</h1>
{{range .Posts}}
<article class="post-card">
  <h2><a href="/p/{{$.Space.Slug}}/{{.Slug}}">{{.Title}}</a></h2>
  <p class="muted">{{if .Date}}{{.Date}} · {{end}}约 {{.ReadMinutes}} 分钟阅读</p>
  <p>{{.Excerpt}}</p>
</article>
{{else}}<p class="muted">暂无已发布的公开博客文章。</p>{{end}}
</main>` + siteFooterHTML + `</body></html>`))

func (h *Handler) ServeLLMsFullTxt(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	sp, ok := h.loadPublicSpace(r, slug)
	if !ok {
		http.NotFound(w, r)
		return
	}
	docs, err := h.loadPublicDocs(r, sp.ID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	body := []byte(BuildLLMsFullTxt(sp, docs))
	serveWithETag(w, r, "text/markdown; charset=utf-8", body)
}

func serveWithETag(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	etag := computeETag(body)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// ServePublicAsset 仅允许读取公开空间内已存在的附件。
func (h *Handler) ServePublicAsset(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	sp, ok := h.loadPublicSpace(r, slug)
	if !ok {
		http.NotFound(w, r)
		return
	}
	assetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var storageKey, contentType string
	var assetSpaceID uuid.UUID
	if err := h.rt.Pool().QueryRow(r.Context(), `SELECT space_id, storage_key, content_type FROM attachments WHERE id = $1`, assetID).Scan(&assetSpaceID, &storageKey, &contentType); err != nil || assetSpaceID != sp.ID {
		http.NotFound(w, r)
		return
	}
	rc, detected, err := h.store.Open(storageKey)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer rc.Close()
	if contentType == "" {
		contentType = detected
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = io.Copy(w, rc)
}

func (h *Handler) ServeSpaceIndex(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	sp, ok := h.loadPublicSpace(r, slug)
	if !ok {
		http.NotFound(w, r)
		return
	}
	docs, err := h.loadPublicDocs(r, sp.ID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	type faqItem struct {
		Slug  string
		Title string
		Body  template.HTML
	}
	var faqs []faqItem
	if sp.DefaultView == "faq" {
		for _, d := range docs {
			_, _, body := chunker.ParseFrontmatter(d.ContentMd)
			faqs = append(faqs, faqItem{Slug: d.Slug, Title: d.Title, Body: h.renderMD(body, sp.Slug)})
		}
	}
	data := map[string]any{
		"Space":     sp,
		"Docs":      docs,
		"FAQs":      faqs,
		"IsFAQ":     sp.DefaultView == "faq",
		"AccentCSS": accentStyle(sp.BrandAccent),
	}
	renderTemplate(w, indexTmpl, data)
}

func (h *Handler) ServeDoc(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	docSlug := chi.URLParam(r, "docSlug")
	cacheKey := "doc:" + slug + ":" + docSlug
	if body, ok := h.getCached(cacheKey); ok {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(body)
		return
	}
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
	docs, _ := h.loadPublicDocs(r, sp.ID)
	_, _, body := chunker.ParseFrontmatter(d.ContentMd)
	body = resolvePublicWikiLinks(body, sp.Slug, docs)
	data := map[string]any{
		"Space":     sp,
		"Doc":       d,
		"Docs":      docs,
		"Body":      h.renderMD(body, sp.Slug),
		"AccentCSS": accentStyle(sp.BrandAccent),
	}
	var buf bytes.Buffer
	if err := docTmpl.Execute(&buf, data); err == nil {
		h.setCached(cacheKey, buf.Bytes(), 30*time.Second)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(buf.Bytes())
		return
	}
	renderTemplate(w, docTmpl, data)
}

func (h *Handler) ServeShare(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	var (
		targetType string
		targetID   uuid.UUID
		passHash   *string
		allowAIQA  bool
		expiresAt  *time.Time
		revokedAt  *time.Time
	)
	err := h.rt.Pool().QueryRow(r.Context(), `
		SELECT target_type, target_id, password_hash, allow_ai_qa, expires_at, revoked_at
		FROM share_links WHERE token = $1
	`, token).Scan(&targetType, &targetID, &passHash, &allowAIQA, &expiresAt, &revokedAt)
	if err != nil || revokedAt != nil || (expiresAt != nil && expiresAt.Before(time.Now())) {
		http.Error(w, "分享链接不存在或已过期", http.StatusNotFound)
		return
	}

	if passHash != nil && *passHash != "" {
		session := r.Header.Get("X-Share-Session")
		if session == "" {
			if c, cErr := r.Cookie("sw_share_" + token[:min(len(token), 8)]); cErr == nil {
				session = c.Value
			}
		}
		if !share.VerifyShareSession(h.cfg.JWTSecret, token, session) {
			renderTemplate(w, passwordTmpl, map[string]any{"Token": token})
			return
		}
	}

	var title, content string
	if targetType == "document" {
		if err := h.rt.Pool().QueryRow(r.Context(), `SELECT title, content_md FROM documents WHERE id = $1 AND deleted_at IS NULL`, targetID).Scan(&title, &content); err != nil {
			http.NotFound(w, r)
			return
		}
	} else {
		if err := h.rt.Pool().QueryRow(r.Context(), `SELECT name, COALESCE(description, '') FROM spaces WHERE id = $1`, targetID).Scan(&title, &content); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	_, _, body := chunker.ParseFrontmatter(content)
	renderTemplate(w, shareTmpl, map[string]any{"Title": title, "Body": h.renderMD(body, ""), "Token": token, "AllowAIQA": allowAIQA})
}

func (h *Handler) renderMD(md, publicSpaceSlug string) template.HTML {
	if publicSpaceSlug != "" {
		md = strings.ReplaceAll(md, "/api/v1/assets/", "/p/"+publicSpaceSlug+"/assets/")
	}
	var buf bytes.Buffer
	_ = h.md.Convert([]byte(md), &buf)
	return template.HTML(buf.String())
}

func renderTemplate(w http.ResponseWriter, tmpl *template.Template, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = tmpl.Execute(w, data)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

const modeToggleBtn = `<button type="button" class="mode-btn" onclick="var r=document.documentElement;var n=r.dataset.mode==='light'?'dark':'light';r.dataset.mode=n;document.cookie='mode='+n+';path=/;max-age=31536000;samesite=lax'">亮/暗</button>`

const baseStyleAndHead = `<!DOCTYPE html><html lang="zh-CN" data-mode="dark" data-preset="midnight"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" type="image/png" href="/favicon.png"><link rel="apple-touch-icon" sizes="180x180" href="/apple-touch-icon.png">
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
.mode-btn{background:var(--bg);color:var(--text);border:1px solid var(--border);border-radius:6px;padding:4px 10px;font-size:12px;cursor:pointer}
img{max-width:100%;border-radius:8px}
button{background:var(--accent);color:#fff;border:0;border-radius:8px;padding:8px 14px;cursor:pointer}
input{background:var(--bg);color:var(--text);border:1px solid var(--border);border-radius:8px;padding:8px 12px;width:100%;box-sizing:border-box}
.site-footer{max-width:900px;margin:32px auto 24px;padding:12px 20px 0;border-top:1px solid var(--border);color:var(--muted);font-size:12px;text-align:center;font-variant-numeric:tabular-nums}
</style>`

var indexTmpl = template.Must(template.New("index").Funcs(templateFuncs).Parse(baseStyleAndHead + `<title>{{.Space.Name}} - SynapWiki</title>{{if .AccentCSS}}<style>{{.AccentCSS}}</style>{{end}}</head><body>
<header><a href="/p/{{.Space.Slug}}" style="display:inline-flex;align-items:center;gap:8px">{{if .Space.BrandLogo}}<img src="{{.Space.BrandLogo}}" alt="" style="width:24px;height:24px;border-radius:6px;object-fit:contain">{{end}}{{.Space.Name}}</a><a class="pill" href="/p/{{.Space.Slug}}/blog">博客</a><a class="pill-lite" href="/p/{{.Space.Slug}}/llms.txt">/llms.txt</a>` + modeToggleBtn + `</header>
<main><h1>{{.Space.Name}}</h1>{{if .Space.Description}}<p class="muted">{{.Space.Description}}</p>{{end}}
{{if .IsFAQ}}{{range .FAQs}}<details><summary><strong>{{.Title}}</strong></summary>{{.Body}}</details>{{end}}
{{else}}<div class="list">{{range .Docs}}<a href="/p/{{$.Space.Slug}}/{{.Slug}}"><strong>{{.Title}}</strong> <span class="muted">· {{.DocType}}</span></a>{{else}}<p class="muted">暂无已发布公开文档。</p>{{end}}</div>{{end}}
</main>` + siteFooterHTML + `</body></html>`))

var docTmpl = template.Must(template.New("doc").Funcs(templateFuncs).Parse(baseStyleAndHead + `<title>{{.Doc.Title}} - {{.Space.Name}}</title><meta name="description" content="{{.Doc.Title}}">{{if .AccentCSS}}<style>{{.AccentCSS}}</style>{{end}}</head><body>
<header><a href="/p/{{.Space.Slug}}" style="display:inline-flex;align-items:center;gap:8px">{{if .Space.BrandLogo}}<img src="{{.Space.BrandLogo}}" alt="" style="width:24px;height:24px;border-radius:6px;object-fit:contain">{{end}}← {{.Space.Name}}</a><a class="pill" href="/p/{{.Space.Slug}}/llms-full.txt">/llms-full.txt</a>` + modeToggleBtn + `</header>
<main><article><h1>{{.Doc.Title}}</h1>{{.Body}}</article></main>` + siteFooterHTML + `</body></html>`))

var shareTmpl = template.Must(template.New("share").Funcs(templateFuncs).Parse(baseStyleAndHead + `<title>{{.Title}} - SynapWiki 分享</title></head><body>
<header><strong>SynapWiki 分享</strong><span style="margin-left:auto"></span>` + modeToggleBtn + `</header>
<main><article><h1>{{.Title}}</h1>{{.Body}}</article>
{{if .AllowAIQA}}<section style="margin-top:28px;padding:16px;background:var(--surface);border:1px solid var(--border);border-radius:12px">
<h3 style="margin:0 0 8px">AI 问答（仅基于本分享内容）</h3>
<form id="sw-ask" style="display:flex;gap:8px"><input id="sw-q" placeholder="输入问题…" required><button type="submit">提问</button></form>
<div id="sw-a" style="margin-top:10px;white-space:pre-wrap;font-size:14px"></div>
<script>document.getElementById('sw-ask').addEventListener('submit',async function(ev){ev.preventDefault();var out=document.getElementById('sw-a');out.textContent='检索与生成中…';var r=await fetch('/api/v1/public/shares/{{.Token}}/ask',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({question:document.getElementById('sw-q').value})});var j=await r.json().catch(function(){return null});if(!r.ok){out.textContent=(j&&j.error&&j.error.message)||'问答失败或已达限额';return}out.textContent=(j&&j.data&&j.data.answer)||''});</script>
</section>{{end}}</main>` + siteFooterHTML + `</body></html>`))

var passwordTmpl = template.Must(template.New("pwd").Funcs(templateFuncs).Parse(baseStyleAndHead + `<title>需要访问密码 - SynapWiki</title></head><body>
<header><strong>SynapWiki 加密分享</strong></header>
<main style="max-width:400px"><h1>输入访问密码</h1>
<form id="f"><input id="p" type="password" placeholder="访问密码" required><p id="e" style="color:#f87171"></p><button type="submit">验证并查看</button></form>
<script>document.getElementById('f').addEventListener('submit',async function(ev){ev.preventDefault();var r=await fetch('/api/v1/public/shares/{{.Token}}/verify',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({password:document.getElementById('p').value})});if(r.ok){location.reload()}else{document.getElementById('e').textContent='密码错误或链接已失效'}});</script>
</main>` + siteFooterHTML + `</body></html>`))
