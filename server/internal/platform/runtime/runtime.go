package runtime

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/db"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
)

const (
	StateUnconfigured = "unconfigured"
	StateInitializing = "initializing"
	StateReady        = "ready"
)

var (
	ErrAlreadyConfigured = errors.New("database already configured")
	ErrSaveInProgress    = errors.New("database save already in progress")
	ErrInvalidSetupToken = errors.New("invalid setup token")
	ErrNotReady          = errors.New("runtime not ready")
)

// ProbeFunc 探测数据库，便于单测注入。
type ProbeFunc func(ctx context.Context, databaseURL string) (db.ProbeResult, error)

// Runtime 管理 unconfigured → initializing → ready 生命周期。
type Runtime struct {
	mu             sync.Mutex
	cfg            config.Config
	state          string
	setupToken     string
	pool           *pgxpool.Pool
	queries        *dbgen.Queries
	river          *river.Client[pgx.Tx]
	workerRegFns   []func(*river.Workers) error
	probe          ProbeFunc
	activateFn     func(ctx context.Context, databaseURL string) error
}

// New 创建运行时；未配置数据库时生成一次性 Setup Token。
func New(cfg config.Config) *Runtime {
	token := cfg.SetupToken
	if token == "" {
		generated, err := crypto.RandomToken(16)
		if err != nil {
			generated = "setup-token-unavailable"
		}
		token = generated
	}
	rt := &Runtime{
		cfg:        cfg,
		state:      StateUnconfigured,
		setupToken: token,
		probe:      db.Probe,
	}
	rt.activateFn = rt.activateLocked
	if cfg.HasDatabaseConfig() {
		rt.setupToken = ""
	}
	return rt
}

// SetProbe 替换探测器，仅用于测试。
func (r *Runtime) SetProbe(probe ProbeFunc) {
	r.mu.Lock()
	r.probe = probe
	r.mu.Unlock()
}

// State 返回当前状态。
func (r *Runtime) State() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

// IsReady 表示业务模块可用。
func (r *Runtime) IsReady() bool {
	return r.State() == StateReady
}

// SetupToken 返回 Bootstrap 阶段的一次性令牌。
func (r *Runtime) SetupToken() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.setupToken
}

// SetupTokenRequired 表示配库接口需要校验 Setup Token。
func (r *Runtime) SetupTokenRequired() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.cfg.HasDatabaseConfig() && r.state != StateReady
}

// DatabaseSource 返回当前数据库配置来源。
func (r *Runtime) DatabaseSource() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == StateReady && r.cfg.DatabaseSource == config.SourceNone {
		return config.SourceFile
	}
	return r.cfg.DatabaseSource
}

// Pool 返回连接池。
func (r *Runtime) Pool() *pgxpool.Pool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pool
}

// River 返回异步任务队列客户端。
func (r *Runtime) River() *river.Client[pgx.Tx] {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.river
}

// RegisterWorkers 在 Activate 前注册业务 Worker（如文档向量化 IndexDocWorker）。
func (r *Runtime) RegisterWorkers(fn func(*river.Workers) error) {
	r.mu.Lock()
	r.workerRegFns = append(r.workerRegFns, fn)
	r.mu.Unlock()
}

// Queries 返回 sqlc 查询对象。
func (r *Runtime) Queries() *dbgen.Queries {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.queries
}

// CheckSetupToken 校验配库令牌（常量时间比较）。
func (r *Runtime) CheckSetupToken(token string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == StateReady || (r.cfg.HasDatabaseConfig() && r.state != StateUnconfigured) {
		return ErrAlreadyConfigured
	}
	if r.setupToken == "" || subtle.ConstantTimeCompare([]byte(r.setupToken), []byte(token)) != 1 {
		return ErrInvalidSetupToken
	}
	return nil
}

// TestDatabase 在 unconfigured 状态下探测数据库，不落盘。
func (r *Runtime) TestDatabase(ctx context.Context, token, databaseURL string) (db.ProbeResult, error) {
	if err := r.CheckSetupToken(token); err != nil {
		return db.ProbeResult{}, err
	}
	r.mu.Lock()
	probe := r.probe
	r.mu.Unlock()
	return probe(ctx, databaseURL)
}

// Activate 连接数据库、迁移并切换到 ready。
func (r *Runtime) Activate(ctx context.Context, databaseURL string) error {
	r.mu.Lock()
	if r.state == StateReady {
		r.mu.Unlock()
		return nil
	}
	if r.state == StateInitializing {
		r.mu.Unlock()
		return ErrSaveInProgress
	}
	r.state = StateInitializing
	activate := r.activateFn
	r.mu.Unlock()

	if err := activate(ctx, databaseURL); err != nil {
		slog.Error("runtime activation failed", "err", err)
		r.resetUnconfigured()
		return err
	}
	slog.Info("runtime activated", "state", StateReady, "db_source", r.DatabaseSource())
	return nil
}

// SaveAndActivate 校验令牌、探测、先激活再落盘，避免失败后残留坏配置。
func (r *Runtime) SaveAndActivate(ctx context.Context, token, databaseURL string) error {
	r.mu.Lock()
	if r.state == StateReady {
		r.mu.Unlock()
		return ErrAlreadyConfigured
	}
	if r.state == StateInitializing {
		r.mu.Unlock()
		return ErrSaveInProgress
	}
	if r.setupToken == "" || subtle.ConstantTimeCompare([]byte(r.setupToken), []byte(token)) != 1 {
		r.mu.Unlock()
		return ErrInvalidSetupToken
	}
	r.state = StateInitializing
	probe := r.probe
	activate := r.activateFn
	configPath := r.cfg.ConfigPath()
	masterKey := r.cfg.MasterKey
	r.mu.Unlock()

	result, err := probe(ctx, databaseURL)
	if err != nil {
		r.resetUnconfigured()
		return err
	}
	if !result.OK && !result.CanCreateExtension {
		r.resetUnconfigured()
		return fmt.Errorf("missing extensions: %s", result.RepairSQL)
	}
	if err := activate(ctx, databaseURL); err != nil {
		r.resetUnconfigured()
		return err
	}
	if err := config.WriteDatabaseURL(configPath, databaseURL, masterKey); err != nil {
		slog.Error("write database config failed; rolling back runtime", "config_path", configPath, "err", err)
		r.rollbackActivated()
		return err
	}
	r.mu.Lock()
	r.cfg.DatabaseURL = databaseURL
	r.cfg.DatabaseSource = config.SourceFile
	r.setupToken = ""
	r.state = StateReady
	r.mu.Unlock()
	slog.Info("database configured and runtime activated", "config_path", configPath, "db_source", config.SourceFile)
	return nil
}

func (r *Runtime) rollbackActivated() {
	r.mu.Lock()
	riverClient := r.river
	pool := r.pool
	r.river = nil
	r.pool = nil
	r.queries = nil
	r.state = StateUnconfigured
	r.mu.Unlock()
	if riverClient != nil {
		_ = riverClient.Stop(context.Background())
	}
	if pool != nil {
		pool.Close()
	}
}

func (r *Runtime) activateLocked(ctx context.Context, databaseURL string) error {
	start := time.Now()
	if r.cfg.MigrateOnStart {
		slog.Info("running database migrations")
		if err := db.Migrate(databaseURL); err != nil {
			return err
		}
		slog.Info("database migrations completed")
	}
	pool, err := db.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	slog.Info("database pool connected")
	if err := migrateRiver(ctx, pool); err != nil {
		pool.Close()
		return err
	}
	r.mu.Lock()
	regFns := append([]func(*river.Workers) error(nil), r.workerRegFns...)
	r.mu.Unlock()
	workers, err := newWorkers(regFns...)
	if err != nil {
		pool.Close()
		return err
	}
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: r.cfg.WorkerConcurrency},
		},
		Workers: workers,
	})
	if err != nil {
		pool.Close()
		return err
	}
	if err := client.Start(ctx); err != nil {
		pool.Close()
		return err
	}
	slog.Info("river worker queue started", "concurrency", r.cfg.WorkerConcurrency, "duration_ms", time.Since(start).Milliseconds())

	r.mu.Lock()
	r.pool = pool
	r.queries = dbgen.New(pool)
	r.river = client
	r.state = StateReady
	r.mu.Unlock()
	return nil
}

func (r *Runtime) resetUnconfigured() {
	r.mu.Lock()
	r.state = StateUnconfigured
	r.mu.Unlock()
}

// MarkReadyForTest 将运行时标记为 ready，仅用于无数据库单测。
func (r *Runtime) MarkReadyForTest() {
	r.mu.Lock()
	r.state = StateReady
	r.setupToken = ""
	r.cfg.DatabaseSource = config.SourceFile
	r.mu.Unlock()
}

// Close 停止 River 并关闭连接池。
func (r *Runtime) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.river != nil {
		if err := r.river.Stop(context.Background()); err != nil {
			slog.Warn("river worker stop error", "err", err)
		} else {
			slog.Info("river worker queue stopped")
		}
	}
	if r.pool != nil {
		r.pool.Close()
		slog.Info("database pool closed")
	}
}

// placeholderArgs 是 Phase 1.1 的占位任务，避免 River 因空 Worker 列表拒绝启动。
type placeholderArgs struct{}

func (placeholderArgs) Kind() string { return "synapwiki_placeholder" }

type placeholderWorker struct {
	river.WorkerDefaults[placeholderArgs]
}

func (w *placeholderWorker) Work(context.Context, *river.Job[placeholderArgs]) error {
	return nil
}

func newWorkers(regFns ...func(*river.Workers) error) (*river.Workers, error) {
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, &placeholderWorker{}); err != nil {
		return nil, err
	}
	for _, fn := range regFns {
		if fn == nil {
			continue
		}
		if err := fn(workers); err != nil {
			return nil, err
		}
	}
	return workers, nil
}

func migrateRiver(ctx context.Context, pool *pgxpool.Pool) error {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return err
	}
	_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	return err
}
