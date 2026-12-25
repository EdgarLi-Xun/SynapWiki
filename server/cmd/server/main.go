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

	"github.com/synapwiki/synapwiki/server/internal/app"
	"github.com/synapwiki/synapwiki/server/internal/asset"
	"github.com/synapwiki/synapwiki/server/internal/auth"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	rt "github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	ragqa "github.com/synapwiki/synapwiki/server/internal/rag/qa"
	ragretriever "github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	ragworker "github.com/synapwiki/synapwiki/server/internal/rag/worker"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runtime := rt.New(cfg)
	defer runtime.Close()

	modelSvc := modelcfg.NewService(runtime, cfg)
	indexWorker := ragworker.NewIndexDocWorker(runtime, modelSvc)
	runtime.RegisterWorkers(indexWorker.Register)

	if cfg.HasDatabaseConfig() {
		if err := runtime.Activate(ctx, cfg.DatabaseURL); err != nil {
			slog.Error("activate runtime", "err", err)
			os.Exit(1)
		}
	} else {
		slog.Info("bootstrap mode: open /setup to configure PostgreSQL", "setup_token", runtime.SetupToken())
	}

	authHandler := auth.NewHandler(auth.NewService(runtime, cfg), runtime, cfg.CookieSecure, cfg.AccessTokenTTL, cfg.RefreshTokenTTL)
	spaceSvc := space.NewService(runtime)
	spaceHandler := space.NewHandler(spaceSvc)
	docSvc := doc.NewService(runtime, spaceSvc)
	docSvc.SetIndexer(ragworker.NewIndexer(runtime))
	docHandler := doc.NewHandler(docSvc)
	store, err := storage.NewLocalDisk(filepath.Join(cfg.DataDir, "assets"))
	if err != nil {
		slog.Error("init storage", "err", err)
		os.Exit(1)
	}
	assetHandler := asset.NewHandler(runtime, spaceSvc, store)
	modelHandler := modelcfg.NewHandler(modelSvc)
	retrieverSvc := ragretriever.NewService(runtime, modelSvc)
	searchHandler := ragretriever.NewHandler(retrieverSvc)
	qaHandler := ragqa.NewHandler(ragqa.NewService(runtime, modelSvc, retrieverSvc))

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           app.NewRouter(cfg, runtime, authHandler, spaceHandler, docHandler, assetHandler, modelHandler, searchHandler, qaHandler),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		slog.Info("synapwiki server listening", "addr", cfg.HTTPAddr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("listen", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
}
