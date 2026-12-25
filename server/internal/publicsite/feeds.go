package publicsite

import (
	"encoding/xml"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	Description string    `xml:"description"`
	Items       []rssItem `xml:"item"`
}

type rssItem struct {
	Title   string `xml:"title"`
	Link    string `xml:"link"`
	GUID    string `xml:"guid"`
	PubDate string `xml:"pubDate,omitempty"`
}

type atomFeed struct {
	XMLName xml.Name    `xml:"feed"`
	XMLNS   string      `xml:"xmlns,attr"`
	Title   string      `xml:"title"`
	ID      string      `xml:"id"`
	Updated string      `xml:"updated"`
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	Title   string   `xml:"title"`
	ID      string   `xml:"id"`
	Link    atomLink `xml:"link"`
	Updated string   `xml:"updated"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
}

// BuildRSSXML 生成标准 RSS 2.0 XML（仅含公开已发布文档）。
func BuildRSSXML(baseURL string, sp publicSpace, docs []publicDoc) ([]byte, error) {
	items := make([]rssItem, 0, len(docs))
	for _, d := range docs {
		link := strings.TrimRight(baseURL, "/") + "/p/" + sp.Slug + "/" + d.Slug
		pub := ""
		if d.PublishedAt != nil {
			pub = d.PublishedAt.UTC().Format(time.RFC1123Z)
		}
		items = append(items, rssItem{Title: d.Title, Link: link, GUID: d.ID.String(), PubDate: pub})
	}
	feed := rssFeed{
		Version: "2.0",
		Channel: rssChannel{
			Title:       sp.Name,
			Link:        strings.TrimRight(baseURL, "/") + "/p/" + sp.Slug,
			Description: sp.Description,
			Items:       items,
		},
	}
	raw, err := xml.MarshalIndent(feed, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), raw...), nil
}

// BuildAtomXML 生成标准 Atom 1.0 XML。
func BuildAtomXML(baseURL string, sp publicSpace, docs []publicDoc) ([]byte, error) {
	entries := make([]atomEntry, 0, len(docs))
	updated := time.Now().UTC().Format(time.RFC3339)
	for i, d := range docs {
		ts := updated
		if d.PublishedAt != nil {
			ts = d.PublishedAt.UTC().Format(time.RFC3339)
			if i == 0 {
				updated = ts
			}
		}
		link := strings.TrimRight(baseURL, "/") + "/p/" + sp.Slug + "/" + d.Slug
		entries = append(entries, atomEntry{Title: d.Title, ID: link, Link: atomLink{Href: link}, Updated: ts})
	}
	feed := atomFeed{
		XMLNS:   "http://www.w3.org/2005/Atom",
		Title:   sp.Name,
		ID:      strings.TrimRight(baseURL, "/") + "/p/" + sp.Slug,
		Updated: updated,
		Entries: entries,
	}
	raw, err := xml.MarshalIndent(feed, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), raw...), nil
}

func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (h *Handler) ServeRSS(w http.ResponseWriter, r *http.Request) {
	sp, ok := h.loadPublicSpace(r, chi.URLParam(r, "slug"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	docs, err := h.loadPublicDocs(r, sp.ID)
	if err != nil {
		http.Error(w, "failed to load docs", http.StatusInternalServerError)
		return
	}
	raw, err := BuildRSSXML(requestBaseURL(r), sp, docs)
	if err != nil {
		http.Error(w, "xml error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	_, _ = w.Write(raw)
}

func (h *Handler) ServeAtom(w http.ResponseWriter, r *http.Request) {
	sp, ok := h.loadPublicSpace(r, chi.URLParam(r, "slug"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	docs, err := h.loadPublicDocs(r, sp.ID)
	if err != nil {
		http.Error(w, "failed to load docs", http.StatusInternalServerError)
		return
	}
	raw, err := BuildAtomXML(requestBaseURL(r), sp, docs)
	if err != nil {
		http.Error(w, "xml error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
	_, _ = w.Write(raw)
}

// CustomDomainMiddleware 将已绑定 spaces.settings.custom_domain 的公网域名路由到对应公开站。
func (h *Handler) CustomDomainMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.rt == nil || !h.rt.IsReady() || h.rt.Pool() == nil {
			next.ServeHTTP(w, r)
			return
		}
		host := strings.ToLower(strings.Split(r.Host, ":")[0])
		if host == "" || host == "localhost" || host == "127.0.0.1" || strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/p/") || strings.HasPrefix(r.URL.Path, "/s/") || r.URL.Path == "/healthz" || r.URL.Path == "/mcp" {
			next.ServeHTTP(w, r)
			return
		}
		var slug string
		err := h.rt.Pool().QueryRow(r.Context(), `
			SELECT slug FROM spaces
			WHERE space_type = 'team' AND visibility = 'public'
			  AND lower(COALESCE(settings->>'custom_domain', '')) = $1
			LIMIT 1
		`, host).Scan(&slug)
		if err != nil || slug == "" {
			next.ServeHTTP(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		if r.URL.Path == "/" {
			r2.URL.Path = "/p/" + slug
		} else {
			r2.URL.Path = "/p/" + slug + r.URL.Path
		}
		next.ServeHTTP(w, r2)
	})
}
