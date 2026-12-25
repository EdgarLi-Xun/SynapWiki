package app

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/synapwiki/synapwiki/server/internal/asset"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/auth"
	"github.com/synapwiki/synapwiki/server/internal/backup"
	"github.com/synapwiki/synapwiki/server/internal/bot"
	"github.com/synapwiki/synapwiki/server/internal/collab"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/docrequest"
	"github.com/synapwiki/synapwiki/server/internal/exporter"
	"github.com/synapwiki/synapwiki/server/internal/gitsync"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/importer"
	"github.com/synapwiki/synapwiki/server/internal/inbox"
	"github.com/synapwiki/synapwiki/server/internal/logging"
	"github.com/synapwiki/synapwiki/server/internal/mcp"
	"github.com/synapwiki/synapwiki/server/internal/media"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/pat"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/publicsite"
	"github.com/synapwiki/synapwiki/server/internal/rag/qa"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/roadmap"
	"github.com/synapwiki/synapwiki/server/internal/share"
	"github.com/synapwiki/synapwiki/server/internal/snippet"
	"github.com/synapwiki/synapwiki/server/internal/space"
	"github.com/synapwiki/synapwiki/server/internal/teamsync"
	"github.com/synapwiki/synapwiki/server/internal/template"
	"github.com/synapwiki/synapwiki/server/internal/version"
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
	PAT        *pat.Handler
	MCP        *mcp.Handler
	Backup     *backup.Handler
	Inbox      *inbox.Handler
	Snippet    *snippet.Handler
	Media      *media.Handler
	Template   *template.Handler
	Collab     *collab.Handler
	GitSync    *gitsync.Handler
	DocRequest *docrequest.Handler
	Bot        *bot.Handler
	Audit      *audit.Handler
	TeamSync   *teamsync.Handler
}

// NewRouter 组装 API、公开站 SSR、MCP Server 与内嵌 SPA。
func NewRouter(cfg config.Config, rt *runtime.Runtime, h Handlers) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(chimw.RealIP)
	r.Use(requestLogger)
	r.Use(recoverer)
	if h.PublicSite != nil {
		r.Use(h.PublicSite.CustomDomainMiddleware)
	}

	ready := func() bool { return rt != nil && rt.IsReady() }
	apiLimiter := middleware.NewRateLimiter(300, time.Minute)
	authLimiter := middleware.NewRateLimiter(30, time.Minute)
	restoreLimiter := middleware.NewRateLimiter(10, time.Minute)

	r.Get("/healthz", handleHealthz)
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(apiLimiter.Limit)
		r.Get("/setup/status", h.Auth.SetupStatus)
		r.With(authLimiter.Limit).Post("/setup/db/test", h.Auth.SetupDBTest)
		r.With(authLimiter.Limit).Post("/setup/db/save", h.Auth.SetupDBSave)
		r.With(middleware.RequireRuntimeReady(ready), authLimiter.Limit).Post("/setup/init", h.Auth.SetupInit)
		r.With(middleware.RequireRuntimeReady(ready), restoreLimiter.Limit).Post("/setup/restore/preview", h.Backup.SetupRestorePreview)
		r.With(middleware.RequireRuntimeReady(ready), restoreLimiter.Limit).Post("/setup/restore", h.Backup.SetupRestore)

		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireRuntimeReady(ready))
			r.With(authLimiter.Limit).Post("/auth/login", h.Auth.Login)
			r.Post("/auth/logout", h.Auth.Logout)
			r.Post("/auth/refresh", h.Auth.Refresh)
			r.With(authLimiter.Limit).Post("/auth/register", h.Auth.Register)
			r.With(authLimiter.Limit).Post("/public/shares/{token}/verify", h.Share.VerifyPublic)
			r.With(authLimiter.Limit).Post("/public/shares/{token}/ask", h.PublicSite.AskPublicShare)
			r.With(authLimiter.Limit).Post("/webhooks/git/{repoId}", h.GitSync.Webhook)
			r.With(authLimiter.Limit).Post("/bots/{provider}", h.Bot.Webhook)

			r.Group(func(r chi.Router) {
				r.Use(middleware.RequireJWT(cfg.JWTSecret))
				r.With(middleware.RequireAdmin).Post("/auth/invites", h.Auth.CreateInvite)
				r.Get("/users/me", h.Auth.Me)
				r.Patch("/users/me", h.Auth.UpdateProfile)
				r.With(authLimiter.Limit).Post("/users/me/password", h.Auth.ChangePassword)
				r.Post("/users/me/avatar", h.Auth.UploadAvatar)
				r.Delete("/users/me/avatar", h.Auth.DeleteAvatar)
				r.Patch("/users/me/preferences", h.Auth.UpdatePreferences)
				r.Get("/users/{id}/avatar", h.Auth.GetAvatar)
				r.Get("/tokens", h.PAT.List)
				r.Post("/tokens", h.PAT.Create)
				r.Delete("/tokens/{id}", h.PAT.Delete)
				r.Get("/spaces", h.Space.List)
				r.Post("/spaces", h.Space.Create)
				r.Patch("/spaces/{id}", h.Space.Update)
				r.Post("/spaces/{id}/members", h.Space.AddMember)
				r.Get("/spaces/{id}/members", h.Space.ListMembers)
				r.Get("/spaces/{id}/candidate-users", h.Space.CandidateUsers)
				r.Patch("/spaces/{id}/members/{userId}", h.Space.UpdateMember)
				r.Delete("/spaces/{id}/members/{userId}", h.Space.RemoveMember)
				r.Get("/spaces/{id}/tree", h.Doc.Tree)
				r.Get("/spaces/{id}/database", h.Collab.DatabaseQuery)
				r.Get("/spaces/{id}/doc-requests", h.DocRequest.List)
				r.Post("/spaces/{id}/doc-requests", h.DocRequest.Create)
				r.Get("/spaces/{id}/insights", h.DocRequest.Insights)
				r.Post("/doc-requests/{id}/upvote", h.DocRequest.Upvote)
				r.Post("/doc-requests/{id}/claim", h.DocRequest.Claim)
				r.Post("/doc-requests/{id}/resolve", h.DocRequest.Resolve)
				r.Get("/spaces/{id}/git-sync", h.GitSync.List)
				r.Post("/spaces/{id}/git-sync", h.GitSync.Create)
				r.Delete("/git-sync/{repoId}", h.GitSync.Delete)
				r.Post("/spaces/{id}/documents", h.Doc.Create)
				r.Post("/spaces/{id}/import/files", h.Import.ImportFiles)
				r.Post("/spaces/{id}/import/obsidian", h.Import.ImportObsidian)
				r.Post("/spaces/{id}/import/url", h.Import.ImportURL)
				r.Post("/spaces/{id}/import/git", h.Import.ImportGit)
				r.Post("/spaces/{id}/export", h.Export.ExportSpace)
				r.Post("/spaces/{id}/export/batch", h.Export.ExportBatch)
				r.Get("/spaces/{id}/storage-usage", h.Asset.StorageUsage)
				r.Get("/spaces/{id}/roadmaps", h.Roadmap.ListBySpace)
				r.Post("/spaces/{id}/roadmaps", h.Roadmap.Create)
				r.Post("/spaces/{id}/roadmaps/import/preview", h.Roadmap.PreviewImportMarkdown)
				r.Post("/spaces/{id}/roadmaps/import", h.Roadmap.ImportMarkdown)
				r.Get("/roadmaps/{id}", h.Roadmap.Get)
				r.Patch("/roadmaps/{id}", h.Roadmap.Update)
				r.Delete("/roadmaps/{id}", h.Roadmap.Delete)
				r.Post("/roadmaps/{id}/stages", h.Roadmap.CreateStage)
				r.Delete("/roadmaps/{id}/stages/{stageId}", h.Roadmap.DeleteStage)
				r.Post("/roadmaps/{id}/nodes", h.Roadmap.CreateNode)
				r.Post("/roadmaps/{id}/fork", h.Roadmap.Fork)
				r.Get("/roadmaps/{id}/team-progress", h.Roadmap.TeamProgress)
				r.Put("/roadmaps/{id}/nodes/{nodeId}/pos", h.Roadmap.SaveNodePos)
				r.Delete("/roadmaps/{id}/nodes/{nodeId}", h.Roadmap.DeleteNode)
				r.Put("/roadmaps/{id}/nodes/{nodeId}/progress", h.Roadmap.SetProgress)
				r.Get("/roadmaps/{id}/nodes/{nodeId}/quizzes", h.Roadmap.ListNodeQuizzes)
				r.Post("/roadmaps/{id}/nodes/{nodeId}/quizzes", h.Roadmap.GenerateNodeQuiz)
				r.Patch("/roadmaps/{id}/nodes/{nodeId}/quizzes/{quizId}/visibility", h.Roadmap.UpdateNodeQuizVisibility)
				r.Delete("/roadmaps/{id}/nodes/{nodeId}/quizzes/{quizId}", h.Roadmap.DeleteNodeQuiz)
				r.Get("/roadmaps/{id}/notes", h.Roadmap.ListNotes)
				r.Post("/roadmaps/{id}/notes", h.Roadmap.CreateNote)
				r.Post("/roadmaps/{id}/notes/from-checkin/{checkinId}", h.Roadmap.CreateNoteFromCheckin)
				r.Patch("/roadmaps/{id}/notes/{noteId}", h.Roadmap.UpdateNote)
				r.Delete("/roadmaps/{id}/notes/{noteId}", h.Roadmap.DeleteNote)
				r.Post("/roadmaps/{id}/notes/{noteId}/sync", h.Roadmap.SyncNote)
				r.Patch("/roadmaps/{id}/notes/{noteId}/syncs/{syncId}", h.Roadmap.UpdateNoteSync)
				r.Delete("/roadmaps/{id}/notes/{noteId}/syncs/{syncId}", h.Roadmap.DeleteNoteSync)
				r.Get("/checkins", h.Roadmap.ListCheckins)
				r.Get("/checkins/heatmap", h.Roadmap.Heatmap)
				r.Post("/checkins", h.Roadmap.CreateCheckin)
				r.Patch("/checkins/{id}/visibility", h.Roadmap.UpdateCheckinVisibility)
				if h.TeamSync != nil {
					r.Get("/team-sync/links", h.TeamSync.ListLinks)
					r.Post("/team-sync/sync", h.TeamSync.Sync)
					r.Post("/team-sync/inbox-batch", h.TeamSync.SyncInboxBatch)
					r.Patch("/team-sync/links/{id}", h.TeamSync.UpdateLink)
					r.Delete("/team-sync/links/{id}", h.TeamSync.DeleteLink)
				}
				r.Get("/documents/stale", h.Doc.ListStale)
				r.Get("/documents/{id}", h.Doc.Get)
				r.Patch("/documents/{id}", h.Doc.Update)
				r.Delete("/documents/{id}", h.Doc.Delete)
				r.Post("/documents/{id}/publish", h.Doc.Publish)
				r.Post("/documents/{id}/reindex", h.Doc.Reindex)
				r.Post("/documents/{id}/scan", h.Doc.Scan)
				r.Post("/documents/{id}/verify", h.Doc.Verify)
				r.Post("/documents/{id}/deprecate", h.Doc.Deprecate)
				r.Post("/documents/{id}/links/sync", h.Collab.SyncLinks)
				r.Get("/documents/{id}/backlinks", h.Collab.Backlinks)
				r.Get("/documents/{id}/revisions", h.Collab.ListRevisions)
				r.Post("/documents/{id}/revisions", h.Collab.CreateRevision)
				r.Get("/documents/{id}/revisions/{revId}/diff", h.Collab.DiffRevision)
				r.Post("/documents/{id}/revisions/{revId}/rollback", h.Collab.RollbackRevision)
				r.Get("/documents/{id}/comments", h.Collab.ListComments)
				r.Post("/documents/{id}/comments", h.Collab.CreateComment)
				r.Post("/comments/{id}/resolve", h.Collab.ResolveComment)
				r.Get("/templates", h.Template.List)
				r.Post("/templates", h.Template.Create)
				r.Delete("/templates/{id}", h.Template.Delete)
				r.Post("/templates/preview", h.Template.RenderPreview)
				r.Get("/documents/{id}/export", h.Export.ExportDocument)
				r.Get("/share-links", h.Share.List)
				r.Post("/share-links", h.Share.Create)
				r.Delete("/share-links/{id}", h.Share.Delete)
				r.Post("/assets", h.Asset.Upload)
				r.Get("/assets/{id}", h.Asset.Get)
				r.Post("/assets/{id}/ocr", h.Media.ExtractOCR)
				r.Get("/inbox", h.Inbox.List)
				r.Post("/inbox", h.Inbox.Create)
				r.Patch("/inbox/{id}", h.Inbox.Update)
				r.Delete("/inbox/{id}", h.Inbox.Delete)
				r.Post("/inbox/cluster", h.Inbox.Cluster)
				r.Get("/snippets", h.Snippet.List)
				r.Post("/snippets", h.Snippet.Create)
				r.Delete("/snippets/{id}", h.Snippet.Delete)
				r.Post("/snippets/{id}/use", h.Snippet.Use)
				r.Get("/models", h.Model.List)
				r.Get("/models/presets", h.Model.Presets)
				r.Post("/search", h.Search.Search)
				r.Get("/qa/conversations", h.QA.ListConversations)
				r.Post("/qa/conversations", h.QA.CreateConversation)
				r.Delete("/qa/conversations/{id}", h.QA.DeleteConversation)
				r.Get("/qa/conversations/{id}/messages", h.QA.ListMessages)
				r.Post("/qa/conversations/{id}/messages", h.QA.Ask)
				r.Post("/qa/messages/{id}/feedback", h.QA.Feedback)
				r.Post("/ai/assist", h.QA.Assist)
				r.Get("/ai/usage", h.QA.UsageStats)
				r.Group(func(r chi.Router) {
					r.Use(middleware.RequireAdmin)
					r.Get("/auth/settings", h.Auth.GetAuthSettings)
					r.Patch("/auth/settings", h.Auth.UpdateAuthSettings)
					r.Get("/auth/invites", h.Auth.ListInvites)
					r.Delete("/auth/invites/{id}", h.Auth.DeleteInvite)
					r.Get("/users", h.Auth.ListUsers)
					r.Post("/users", h.Auth.CreateUser)
					r.Patch("/users/{id}", h.Auth.UpdateUser)
					r.Post("/models", h.Model.Create)
					r.Patch("/models/{id}", h.Model.Update)
					r.Delete("/models/{id}", h.Model.Delete)
					r.Post("/models/{id}/test", h.Model.Test)
					r.Get("/backups", h.Backup.List)
					r.Post("/backups", h.Backup.Create)
					r.Get("/backups/policy", h.Backup.GetPolicy)
					r.Put("/backups/policy", h.Backup.UpdatePolicy)
					r.Post("/backups/import-space", h.Backup.ImportSpaceBackup)
					r.Get("/backups/{id}/download", h.Backup.Download)
					if h.Audit != nil {
						r.Get("/audit-logs", h.Audit.List)
						r.Get("/audit-logs/meta", h.Audit.Meta)
						r.Get("/audit-logs/export", h.Audit.Export)
					}
				})
			})
		})
	})

	r.With(middleware.RequireRuntimeReady(ready)).Mount("/p", h.PublicSite.SpaceRoutes())
	r.With(middleware.RequireRuntimeReady(ready)).Mount("/s", h.PublicSite.ShareRoutes())
	r.With(middleware.RequireRuntimeReady(ready), apiLimiter.Limit).Handle("/mcp", h.MCP)
	r.Handle("/*", spaHandler())
	return r
}

func handleHealthz(w http.ResponseWriter, r *http.Request) {
	httpx.Data(w, http.StatusOK, map[string]any{"status": "ok", "version": version.Current})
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

func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				slog.Error("panic recovered",
					"method", r.Method,
					"path", r.URL.Path,
					"remote_ip", middleware.ClientIP(r),
					"request_id", httpx.RequestIDFrom(r),
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				if r.Header.Get("Connection") != "Upgrade" {
					httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "服务内部异常，请稍后重试")
				}
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		meta := &httpx.RequestMeta{
			ClientIP: middleware.ClientIP(r),
			Agent:    logging.Truncate(r.UserAgent(), 160),
		}
		r = httpx.WithRequestMeta(r, meta)
		ww := chimw.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)

		status := ww.Status()
		if status == 0 {
			status = http.StatusOK
		}
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"bytes", ww.BytesWritten(),
			"duration_ms", time.Since(start).Milliseconds(),
			"remote_ip", meta.ClientIP,
			"request_id", httpx.RequestIDFrom(r),
		}
		if meta.UserID != "" {
			attrs = append(attrs, "user_id", meta.UserID, "role", meta.UserRole)
		}
		if meta.Agent != "" {
			attrs = append(attrs, "user_agent", meta.Agent)
		}
		switch {
		case status >= http.StatusInternalServerError:
			slog.Error("request", attrs...)
		case status >= http.StatusBadRequest:
			slog.Warn("request", attrs...)
		case isNoisyRequest(r.URL.Path):
			slog.Debug("request", attrs...)
		default:
			slog.Info("request", attrs...)
		}
	})
}

func isNoisyRequest(urlPath string) bool {
	if urlPath == "/healthz" || urlPath == "/favicon.ico" {
		return true
	}
	return strings.HasPrefix(urlPath, "/assets/")
}

// DecodeJSON 便于测试读取响应。
func DecodeJSON(raw []byte, dest any) error {
	return json.Unmarshal(raw, dest)
}
