package app

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/synapwiki/synapwiki/server/internal/asset"
	"github.com/synapwiki/synapwiki/server/internal/auth"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/exporter"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/importer"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/publicsite"
	"github.com/synapwiki/synapwiki/server/internal/rag/qa"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/roadmap"
	"github.com/synapwiki/synapwiki/server/internal/share"
	"github.com/synapwiki/synapwiki/server/internal/space"
	"github.com/synapwiki/synapwiki/server/internal/webui"
)

// Handlers 聚合路由层各领域处理器。
type Handlers struct {
	Auth       *auth.Handler
	Space      *space.Handler
	Doc        *doc.Handler
	Asset      *asset.Handler
	Model      *modelcfg.Handler
	Search     *retriever.Handler
	QA         *qa.Handler
	Roadmap    *roadmap.Handler
	Import     *importer.Handler
	Export     *exporter.Handler
	Share      *share.Handler
	PublicSite *publicsite.Handler
}

// NewRouter 组装 API、公开站 SSR、MCP 占位与内嵌 SPA。
func NewRouter(cfg config.Config, rt *runtime.Runtime, h Handlers) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Recoverer)
	r.Use(requestLogger)

	ready := func() bool { return rt != nil && rt.IsReady() }

	r.Get("/healthz", handleHealthz)
	r.Get("/api/v1/setup/status", h.Auth.SetupStatus)
	r.Post("/api/v1/setup/db/test", h.Auth.SetupDBTest)
	r.Post("/api/v1/setup/db/save", h.Auth.SetupDBSave)
	r.With(middleware.RequireRuntimeReady(ready)).Post("/api/v1/setup/init", h.Auth.SetupInit)

	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireRuntimeReady(ready))
		r.Post("/api/v1/auth/login", h.Auth.Login)
		r.Post("/api/v1/auth/logout", h.Auth.Logout)
		r.Post("/api/v1/auth/refresh", h.Auth.Refresh)
		r.Post("/api/v1/auth/register", h.Auth.Register)
		r.Post("/api/v1/public/shares/{token}/verify", h.Share.VerifyPublic)

		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireJWT(cfg.JWTSecret))
			r.With(middleware.RequireAdmin).Post("/api/v1/auth/invites", h.Auth.CreateInvite)
			r.Get("/api/v1/users/me", h.Auth.Me)
			r.Patch("/api/v1/users/me/preferences", h.Auth.UpdatePreferences)
			r.Get("/api/v1/spaces", h.Space.List)
			r.Post("/api/v1/spaces", h.Space.Create)
			r.Patch("/api/v1/spaces/{id}", h.Space.Update)
			r.Post("/api/v1/spaces/{id}/members", h.Space.AddMember)
			r.Delete("/api/v1/spaces/{id}/members/{userId}", h.Space.RemoveMember)
			r.Get("/api/v1/spaces/{id}/tree", h.Doc.Tree)
			r.Post("/api/v1/spaces/{id}/documents", h.Doc.Create)
			r.Post("/api/v1/spaces/{id}/import/files", h.Import.ImportFiles)
			r.Post("/api/v1/spaces/{id}/import/url", h.Import.ImportURL)
			r.Post("/api/v1/spaces/{id}/import/git", h.Import.ImportGit)
			r.Post("/api/v1/spaces/{id}/export", h.Export.ExportSpace)
			r.Get("/api/v1/spaces/{id}/roadmaps", h.Roadmap.ListBySpace)
			r.Post("/api/v1/spaces/{id}/roadmaps", h.Roadmap.Create)
			r.Get("/api/v1/roadmaps/{id}", h.Roadmap.Get)
			r.Patch("/api/v1/roadmaps/{id}", h.Roadmap.Update)
			r.Delete("/api/v1/roadmaps/{id}", h.Roadmap.Delete)
			r.Post("/api/v1/roadmaps/{id}/stages", h.Roadmap.CreateStage)
			r.Delete("/api/v1/roadmaps/{id}/stages/{stageId}", h.Roadmap.DeleteStage)
			r.Post("/api/v1/roadmaps/{id}/nodes", h.Roadmap.CreateNode)
			r.Delete("/api/v1/roadmaps/{id}/nodes/{nodeId}", h.Roadmap.DeleteNode)
			r.Put("/api/v1/roadmaps/{id}/nodes/{nodeId}/progress", h.Roadmap.SetProgress)
			r.Get("/api/v1/checkins", h.Roadmap.ListCheckins)
			r.Post("/api/v1/checkins", h.Roadmap.CreateCheckin)
			r.Get("/api/v1/documents/{id}", h.Doc.Get)
			r.Patch("/api/v1/documents/{id}", h.Doc.Update)
			r.Delete("/api/v1/documents/{id}", h.Doc.Delete)
			r.Post("/api/v1/documents/{id}/publish", h.Doc.Publish)
			r.Post("/api/v1/documents/{id}/reindex", h.Doc.Reindex)
			r.Get("/api/v1/documents/{id}/export", h.Export.ExportDocument)
			r.Get("/api/v1/share-links", h.Share.List)
			r.Post("/api/v1/share-links", h.Share.Create)
			r.Delete("/api/v1/share-links/{id}", h.Share.Delete)
			r.Post("/api/v1/assets", h.Asset.Upload)
			r.Get("/api/v1/assets/{id}", h.Asset.Get)
			r.Get("/api/v1/models", h.Model.List)
			r.Get("/api/v1/models/presets", h.Model.Presets)
			r.Post("/api/v1/search", h.Search.Search)
			r.Get("/api/v1/qa/conversations", h.QA.ListConversations)
			r.Post("/api/v1/qa/conversations", h.QA.CreateConversation)
			r.Delete("/api/v1/qa/conversations/{id}", h.QA.DeleteConversation)
			r.Get("/api/v1/qa/conversations/{id}/messages", h.QA.ListMessages)
			r.Post("/api/v1/qa/conversations/{id}/messages", h.QA.Ask)
			r.Post("/api/v1/qa/messages/{id}/feedback", h.QA.Feedback)
			r.Post("/api/v1/ai/assist", h.QA.Assist)
			r.Group(func(r chi.Router) {
				r.Use(middleware.RequireAdmin)
				r.Post("/api/v1/models", h.Model.Create)
				r.Patch("/api/v1/models/{id}", h.Model.Update)
				r.Delete("/api/v1/models/{id}", h.Model.Delete)
				r.Post("/api/v1/models/{id}/test", h.Model.Test)
			})
		})
	})

	r.With(middleware.RequireRuntimeReady(ready)).Mount("/p", h.PublicSite.SpaceRoutes())
	r.With(middleware.RequireRuntimeReady(ready)).Mount("/s", h.PublicSite.ShareRoutes())
	r.With(middleware.RequireRuntimeReady(ready)).HandleFunc("/mcp", handleMCPPlaceholder)
	r.Handle("/*", spaHandler())
	return r
}

func handleHealthz(w http.ResponseWriter, r *http.Request) {
	httpx.Data(w, http.StatusOK, map[string]any{"status": "ok"})
}

func handleMCPPlaceholder(w http.ResponseWriter, r *http.Request) {
	httpx.Error(w, r, http.StatusNotImplemented, "MCP_NOT_IMPLEMENTED", "MCP server is not implemented yet")
}

func spaHandler() http.Handler {
	dist, err := fs.Sub(webui.DistFS, "dist")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(dist))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" || r.URL.Path == "/healthz" ||
			strings.HasPrefix(r.URL.Path, "/p/") || r.URL.Path == "/p" ||
			strings.HasPrefix(r.URL.Path, "/s/") || r.URL.Path == "/s" {
			http.NotFound(w, r)
			return
		}
		reqPath := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if reqPath == "" || reqPath == "." {
			serveIndex(w, r, dist)
			return
		}
		f, err := dist.Open(reqPath)
		if err != nil {
			serveIndex(w, r, dist)
			return
		}
		_ = f.Close()
		fileServer.ServeHTTP(w, r)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, dist fs.FS) {
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/"
	http.ServeFileFS(w, r2, dist, "index.html")
}

func requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := chimw.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		slog.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", ww.Status(),
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", httpx.RequestIDFrom(r),
		)
	})
}

// DecodeJSON 便于测试读取响应。
func DecodeJSON(raw []byte, dest any) error {
	return json.Unmarshal(raw, dest)
}
