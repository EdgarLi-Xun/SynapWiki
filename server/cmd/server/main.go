package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"path/filepath"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/app"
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
	"github.com/synapwiki/synapwiki/server/internal/importer"
	"github.com/synapwiki/synapwiki/server/internal/inbox"
	"github.com/synapwiki/synapwiki/server/internal/logging"
	"github.com/synapwiki/synapwiki/server/internal/mcp"
	"github.com/synapwiki/synapwiki/server/internal/media"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/pat"
	rt "github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/publicsite"
	ragqa "github.com/synapwiki/synapwiki/server/internal/rag/qa"
	ragretriever "github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	ragworker "github.com/synapwiki/synapwiki/server/internal/rag/worker"
	"github.com/synapwiki/synapwiki/server/internal/roadmap"
	"github.com/synapwiki/synapwiki/server/internal/share"
	"github.com/synapwiki/synapwiki/server/internal/snippet"
	"github.com/synapwiki/synapwiki/server/internal/space"
	"github.com/synapwiki/synapwiki/server/internal/teamsync"
	"github.com/synapwiki/synapwiki/server/internal/template"
	"github.com/synapwiki/synapwiki/server/internal/version"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "err", err)
		os.Exit(1)
	}
	closeLogger, err := logging.Setup(logging.Options{
		Level:      cfg.LogLevel,
		Format:     cfg.LogFormat,
		FilePath:   cfg.LogFile,
		MaxSizeMB:  cfg.LogMaxSizeMB,
		MaxBackups: cfg.LogMaxBackups,
	})
	if err != nil {
		slog.Error("init logger", "err", err)
		os.Exit(1)
	}
	defer closeLogger()
	slog.Info("starting synapwiki server",
		"version", version.Current,
		"addr", cfg.HTTPAddr,
		"log_level", cfg.LogLevel,
		"log_format", cfg.LogFormat,
		"log_file_enabled", cfg.LogFile != "",
		"db_source", cfg.DatabaseSource,
		"migrate_on_start", cfg.MigrateOnStart,
		"worker_concurrency", cfg.WorkerConcurrency,
		"disable_registration", cfg.DisableRegistration,
		"audit_retention_days", cfg.AuditRetentionDays,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runtime := rt.New(cfg)
	defer runtime.Close()

	modelSvc := modelcfg.NewService(runtime, cfg)
	backupSvc, err := backup.NewService(runtime, cfg)
	if err != nil {
		slog.Error("init backup service", "err", err)
		os.Exit(1)
	}
	indexWorker := ragworker.NewIndexDocWorker(runtime, modelSvc)
	runtime.RegisterWorkers(indexWorker.Register)
	runtime.RegisterWorkers(backupSvc.RegisterWorker)

	if cfg.HasDatabaseConfig() {
		if err := runtime.Activate(ctx, cfg.DatabaseURL); err != nil {
			slog.Error("activate runtime", "err", err)
			os.Exit(1)
		}
	} else {
		slog.Info("bootstrap mode: open /setup to configure PostgreSQL", "setup_token", runtime.SetupToken())
	}

	backupSvc.StartScheduler(ctx)
	auditSvc := audit.NewService(runtime, cfg.AuditRetentionDays)
	auditSvc.StartRetentionCleaner(ctx)

	authHandler := auth.NewHandler(auth.NewService(runtime, cfg), runtime, cfg.CookieSecure, cfg.AccessTokenTTL, cfg.RefreshTokenTTL)
	authHandler.SetAudit(auditSvc)
	spaceSvc := space.NewService(runtime)
	spaceHandler := space.NewHandler(spaceSvc)
	spaceHandler.SetAudit(auditSvc)
	docSvc := doc.NewService(runtime, spaceSvc)
	docSvc.SetIndexer(ragworker.NewIndexer(runtime))
	docSvc.SetAudit(auditSvc)
	docSvc.StartFreshnessMonitor(ctx)
	docHandler := doc.NewHandler(docSvc)
	docHandler.SetAudit(auditSvc)
	store, err := storage.NewLocalDisk(filepath.Join(cfg.DataDir, "assets"))
	if err != nil {
		slog.Error("init storage", "err", err)
		os.Exit(1)
	}
	authHandler.SetStore(store)
	assetHandler := asset.NewHandler(runtime, spaceSvc, store)
	retrieverSvc := ragretriever.NewService(runtime, modelSvc)
	patSvc := pat.NewService(runtime, spaceSvc)
	patHandler := pat.NewHandler(patSvc)
	patHandler.SetAudit(auditSvc)
	modelHandler := modelcfg.NewHandler(modelSvc)
	modelHandler.SetAudit(auditSvc)
	exportSvc := exporter.NewService(runtime, spaceSvc, docSvc, store)
	exportSvc.SetAudit(auditSvc)
	exportHandler := exporter.NewHandler(exportSvc)
	exportHandler.SetAudit(auditSvc)
	shareSvc := share.NewService(runtime, spaceSvc, cfg)
	shareSvc.SetAudit(auditSvc)
	shareHandler := share.NewHandler(shareSvc, cfg.CookieSecure)
	shareHandler.SetAudit(auditSvc)
	backupHandler := backup.NewHandler(backupSvc)
	backupHandler.SetAudit(auditSvc)
	impSvc := importer.NewService(runtime, spaceSvc, docSvc)
	collabSvc := collab.NewService(runtime, spaceSvc, docSvc)
	impSvc.SetVaultDeps(store, collabSvc.SyncDocLinks)
	inboxSvc := inbox.NewService(runtime, docSvc, modelSvc)
	inboxHandler := inbox.NewHandler(inboxSvc)
	assetCopier := teamsync.NewAssetCopier(runtime, spaceSvc, store)
	teamSyncSvc := teamsync.NewService(runtime, spaceSvc, docSvc, assetCopier, modelSvc)
	teamSyncSvc.SetAudit(auditSvc)
	autoSyncFn := func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID) {
		_ = teamSyncSvc.TriggerAutoSync(ctx, actor, sourceKind, sourceID)
	}
	docHandler.SetAutoSync(autoSyncFn)
	inboxHandler.SetAutoSync(autoSyncFn)
	roadmapSvc := roadmap.NewService(runtime, spaceSvc)
	roadmapSvc.SetNoteDeps(docSvc, inboxSvc)
	roadmapSvc.SetAssetCopier(assetCopier)
	roadmapHandler := roadmap.NewHandler(roadmapSvc)
	roadmapHandler.SetQuizDeps(modelSvc)
	roadmapHandler.SetAutoSync(autoSyncFn)
	gitSyncHandler := gitsync.NewHandler(gitsync.NewService(runtime, spaceSvc, impSvc, cfg))
	gitSyncHandler.SetAudit(auditSvc)
	mcpHandler := mcp.NewHandler(patSvc, docSvc, retrieverSvc, modelSvc)
	mcpHandler.SetWriteServices(inboxSvc, roadmapSvc)
	publicSiteHandler := publicsite.NewHandler(runtime, cfg, store)
	publicSiteHandler.SetAskDeps(modelSvc)
	server := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: app.NewRouter(cfg, runtime, app.Handlers{
			Auth:       authHandler,
			Space:      spaceHandler,
			Doc:        docHandler,
			Asset:      assetHandler,
			Model:      modelHandler,
			Search:     ragretriever.NewHandler(retrieverSvc),
			QA:         ragqa.NewHandler(ragqa.NewService(runtime, modelSvc, retrieverSvc)),
			Roadmap:    roadmapHandler,
			Import:     importer.NewHandler(impSvc),
			Export:     exportHandler,
			Share:      shareHandler,
			PublicSite: publicSiteHandler,
			PAT:        patHandler,
			MCP:        mcpHandler,
			Backup:     backupHandler,
			Inbox:      inboxHandler,
			Snippet:    snippet.NewHandler(snippet.NewService(runtime, spaceSvc)),
			Media:      media.NewHandler(media.NewService(runtime, spaceSvc, store, modelSvc)),
			Template:   template.NewHandler(template.NewService(runtime, spaceSvc)),
			Collab:     collab.NewHandler(collabSvc),
			GitSync:    gitSyncHandler,
			DocRequest: docrequest.NewHandler(docrequest.NewService(runtime, spaceSvc)),
			Bot:        bot.NewHandler(retrieverSvc, roadmapSvc, modelSvc),
			Audit:      audit.NewHandler(auditSvc),
			TeamSync:   teamsync.NewHandler(teamSyncSvc),
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		slog.Info("synapwiki server listening", "addr", cfg.HTTPAddr, "version", version.Current)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("listen", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutdown signal received; stopping server")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Error("server shutdown error", "err", err)
	} else {
		slog.Info("server shutdown completed")
	}
}
