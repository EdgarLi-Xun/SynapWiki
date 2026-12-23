package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/synapwiki/synapwiki/server/internal/app"
	"github.com/synapwiki/synapwiki/server/internal/auth"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/platform/db"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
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

	if cfg.MigrateOnStart {
		if err := db.Migrate(cfg.DatabaseURL); err != nil {
			slog.Error("migrate", "err", err)
			os.Exit(1)
		}
	}

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("open db", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	queries := dbgen.New(pool)
	authSvc := auth.NewService(pool, queries, cfg)
	authHandler := auth.NewHandler(authSvc, cfg.CookieSecure, cfg.AccessTokenTTL, cfg.RefreshTokenTTL)
	spaceHandler := space.NewHandler(space.NewService(queries))

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           app.NewRouter(cfg, authHandler, spaceHandler),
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
