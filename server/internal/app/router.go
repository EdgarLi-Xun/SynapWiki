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
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/rag/qa"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/space"
	"github.com/synapwiki/synapwiki/server/internal/webui"
)

// NewRouter 组装 API、MCP 占位与内嵌 SPA。
func NewRouter(cfg config.Config, rt *runtime.Runtime, authHandler *auth.Handler, spaceHandler *space.Handler, docHandler *doc.Handler, assetHandler *asset.Handler, modelHandler *modelcfg.Handler, searchHandler *retriever.Handler, qaHandler *qa.Handler) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Recoverer)
	r.Use(requestLogger)

	ready := func() bool { return rt != nil && rt.IsReady() }

	r.Get("/healthz", handleHealthz)
	r.Get("/api/v1/setup/status", authHandler.SetupStatus)
	r.Post("/api/v1/setup/db/test", authHandler.SetupDBTest)
	r.Post("/api/v1/setup/db/save", authHandler.SetupDBSave)
	r.With(middleware.RequireRuntimeReady(ready)).Post("/api/v1/setup/init", authHandler.SetupInit)

	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireRuntimeReady(ready))
		r.Post("/api/v1/auth/login", authHandler.Login)
		r.Post("/api/v1/auth/logout", authHandler.Logout)
		r.Post("/api/v1/auth/refresh", authHandler.Refresh)
		r.Post("/api/v1/auth/register", authHandler.Register)

		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireJWT(cfg.JWTSecret))
			r.With(middleware.RequireAdmin).Post("/api/v1/auth/invites", authHandler.CreateInvite)
			r.Get("/api/v1/users/me", authHandler.Me)
			r.Patch("/api/v1/users/me/preferences", authHandler.UpdatePreferences)
			r.Get("/api/v1/spaces", spaceHandler.List)
			r.Post("/api/v1/spaces", spaceHandler.Create)
			r.Patch("/api/v1/spaces/{id}", spaceHandler.Update)
			r.Post("/api/v1/spaces/{id}/members", spaceHandler.AddMember)
			r.Delete("/api/v1/spaces/{id}/members/{userId}", spaceHandler.RemoveMember)
			r.Get("/api/v1/spaces/{id}/tree", docHandler.Tree)
			r.Post("/api/v1/spaces/{id}/documents", docHandler.Create)
			r.Get("/api/v1/documents/{id}", docHandler.Get)
			r.Patch("/api/v1/documents/{id}", docHandler.Update)
			r.Delete("/api/v1/documents/{id}", docHandler.Delete)
			r.Post("/api/v1/documents/{id}/publish", docHandler.Publish)
			r.Post("/api/v1/documents/{id}/reindex", docHandler.Reindex)
			r.Post("/api/v1/assets", assetHandler.Upload)
			r.Get("/api/v1/assets/{id}", assetHandler.Get)
			r.Get("/api/v1/models", modelHandler.List)
			r.Get("/api/v1/models/presets", modelHandler.Presets)
			r.Post("/api/v1/search", searchHandler.Search)
			r.Get("/api/v1/qa/conversations", qaHandler.ListConversations)
			r.Post("/api/v1/qa/conversations", qaHandler.CreateConversation)
			r.Delete("/api/v1/qa/conversations/{id}", qaHandler.DeleteConversation)
			r.Get("/api/v1/qa/conversations/{id}/messages", qaHandler.ListMessages)
			r.Post("/api/v1/qa/conversations/{id}/messages", qaHandler.Ask)
			r.Post("/api/v1/qa/messages/{id}/feedback", qaHandler.Feedback)
			r.Post("/api/v1/ai/assist", qaHandler.Assist)
			r.Group(func(r chi.Router) {
				r.Use(middleware.RequireAdmin)
				r.Post("/api/v1/models", modelHandler.Create)
				r.Patch("/api/v1/models/{id}", modelHandler.Update)
				r.Delete("/api/v1/models/{id}", modelHandler.Delete)
				r.Post("/api/v1/models/{id}/test", modelHandler.Test)
			})
		})
	})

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
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" || r.URL.Path == "/healthz" {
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
