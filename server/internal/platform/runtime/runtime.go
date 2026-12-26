// Package runtime 管理数据库运行时的初始化、状态机切换、连接池及 River 异步队列生命周期。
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

// 运行时生命周期状态常量。
const (
	// StateUnconfigured 表示尚未完成数据库配置与激活。
	StateUnconfigured = "unconfigured"
	// StateInitializing 表示正在执行数据库探测、迁移或连接激活。
	StateInitializing = "initializing"
	// StateReady 表示数据库、迁移与异步任务队列均已就绪。
	StateReady = "ready"
)

// 运行时状态校验与并发保护相关哨兵错误。
var (
	// ErrAlreadyConfigured 表示数据库已完成配置，拒绝重复配库。
	ErrAlreadyConfigured = errors.New("database already configured")
	// ErrSaveInProgress 表示已有配库或激活流程正在执行中。
	ErrSaveInProgress = errors.New("database save already in progress")
	// ErrInvalidSetupToken 表示提供的 Setup Token 缺失或不匹配。
	ErrInvalidSetupToken = errors.New("invalid setup token")
	// ErrNotReady 表示运行时尚未进入 ready 状态。
	ErrNotReady = errors.New("runtime not ready")
)

// ProbeFunc 定义数据库探测函数签名，便于单元测试注入替身实现。
type ProbeFunc func(ctx context.Context, databaseURL string) (db.ProbeResult, error)

// Runtime 管理 unconfigured → initializing → ready 生命周期及关联数据库资源。
type Runtime struct {
	// mu 保护下方全部状态字段与资源句柄的并发读写。
	mu sync.Mutex
	// cfg 保存应用配置副本，激活成功后会同步更新 DatabaseURL 与 DatabaseSource。
	cfg config.Config
	// state 表示当前运行时状态，取值为 StateUnconfigured / StateInitializing / StateReady。
	state string
	// setupToken 为首次配库阶段使用的一次性令牌；已有数据库配置或激活成功后清空。
	setupToken string
	// pool 为已激活的 pgx 数据库连接池，未就绪或回滚后为 nil。
	pool *pgxpool.Pool
	// queries 为基于 pool 构建的 sqlc 查询入口，未就绪或回滚后为 nil。
	queries *dbgen.Queries
	// river 为已启动的 River 异步任务队列客户端，未就绪或回滚后为 nil。
	river *river.Client[pgx.Tx]
	// workerRegFns 保存 Activate 前注册的业务 Worker 构造函数列表。
	workerRegFns []func(*river.Workers) error
	// probe 为数据库探测函数，默认使用 db.Probe。
	probe ProbeFunc
	// activateFn 为实际激活回调，默认指向 activateLocked。
	activateFn func(ctx context.Context, databaseURL string) error
}

// New 创建运行时实例；尚未配置数据库时自动生成一次性 Setup Token。
func New(cfg config.Config) *Runtime {
	// 优先沿用配置中显式指定的 Setup Token。
	token := cfg.SetupToken
	// 未指定时随机生成 16 字节十六进制令牌。
	if token == "" {
		generated, err := crypto.RandomToken(16)
		// 随机源异常时填入固定占位串以保持非空行为（仅极端异常场景）。
		if err != nil {
			generated = "setup-token-unavailable"
		}
		token = generated
	}
	// 初始化为未配置状态，绑定默认探测函数。
	rt := &Runtime{
		cfg:        cfg,
		state:      StateUnconfigured,
		setupToken: token,
		probe:      db.Probe,
	}
	// 绑定默认激活实现（在状态已置为 initializing 且未持锁时调用）。
	rt.activateFn = rt.activateLocked
	// 已有数据库配置时无需首次配库流程，清空 Setup Token。
	if cfg.HasDatabaseConfig() {
		rt.setupToken = ""
	}
	// 返回新建的运行时实例。
	return rt
}

// SetProbe 替换数据库探测器，仅用于测试。
func (r *Runtime) SetProbe(probe ProbeFunc) {
	// 加锁更新探测函数指针。
	r.mu.Lock()
	r.probe = probe
	r.mu.Unlock()
}

// State 返回当前运行时状态。
func (r *Runtime) State() string {
	// 加锁读取 state 字段避免数据竞争。
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

// IsReady 表示运行时是否已进入 ready 状态且业务模块可用。
func (r *Runtime) IsReady() bool {
	// 通过加锁方法读取状态并与 StateReady 比较。
	return r.State() == StateReady
}

// SetupToken 返回 Bootstrap 阶段的一次性令牌。
func (r *Runtime) SetupToken() string {
	// 加锁读取当前令牌。
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.setupToken
}

// SetupTokenRequired 表示配库接口当前是否需要校验 Setup Token。
func (r *Runtime) SetupTokenRequired() bool {
	// 加锁判断：仅在未配置数据库且尚未就绪时需要令牌。
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.cfg.HasDatabaseConfig() && r.state != StateReady
}

// DatabaseSource 返回当前数据库配置来源标识。
func (r *Runtime) DatabaseSource() string {
	// 加锁读取配置来源。
	r.mu.Lock()
	defer r.mu.Unlock()
	// 若已就绪但来源仍为 none，说明来自运行时落盘的配置，映射为 SourceFile。
	if r.state == StateReady && r.cfg.DatabaseSource == config.SourceNone {
		return config.SourceFile
	}
	return r.cfg.DatabaseSource
}

// Pool 返回当前 pgx 连接池（未就绪时可能为 nil）。
func (r *Runtime) Pool() *pgxpool.Pool {
	// 加锁读取连接池句柄。
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pool
}

// River 返回异步任务队列客户端（未就绪时可能为 nil）。
func (r *Runtime) River() *river.Client[pgx.Tx] {
	// 加锁读取 River 客户端句柄。
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.river
}

// RegisterWorkers 在 Activate 前注册业务 Worker（如文档向量化 IndexDocWorker）。
func (r *Runtime) RegisterWorkers(fn func(*river.Workers) error) {
	// 加锁追加 Worker 注册回调。
	r.mu.Lock()
	r.workerRegFns = append(r.workerRegFns, fn)
	r.mu.Unlock()
}

// Queries 返回 sqlc 查询对象（未就绪时可能为 nil）。
func (r *Runtime) Queries() *dbgen.Queries {
	// 加锁读取 sqlc 查询句柄。
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.queries
}

// CheckSetupToken 以常量时间比较校验配库令牌。
func (r *Runtime) CheckSetupToken(token string) error {
	// 加锁检查状态与令牌。
	r.mu.Lock()
	defer r.mu.Unlock()
	// 已就绪，或已有数据库配置且不在 unconfigured 状态时，拒绝再次配库。
	if r.state == StateReady || (r.cfg.HasDatabaseConfig() && r.state != StateUnconfigured) {
		return ErrAlreadyConfigured
	}
	// 令牌为空或常量时间比较不相等时返回无效令牌错误。
	if r.setupToken == "" || subtle.ConstantTimeCompare([]byte(r.setupToken), []byte(token)) != 1 {
		return ErrInvalidSetupToken
	}
	// 校验通过。
	return nil
}

// TestDatabase 在 unconfigured 状态下探测目标数据库，不会落盘配置。
func (r *Runtime) TestDatabase(ctx context.Context, token, databaseURL string) (db.ProbeResult, error) {
	// 首先校验配库令牌及当前状态。
	if err := r.CheckSetupToken(token); err != nil {
		return db.ProbeResult{}, err
	}
	// 在锁内拷贝探测函数引用，避免探测 I/O 期间持锁阻塞其他请求。
	r.mu.Lock()
	probe := r.probe
	r.mu.Unlock()
	// 调用探测函数并返回结果。
	return probe(ctx, databaseURL)
}

// Activate 连接数据库、执行迁移、启动队列并切换到 ready 状态。
func (r *Runtime) Activate(ctx context.Context, databaseURL string) error {
	// 加锁检查并发与当前状态。
	r.mu.Lock()
	// 已经就绪时视为幂等成功。
	if r.state == StateReady {
		r.mu.Unlock()
		return nil
	}
	// 已有初始化流程进行中时拒绝并发激活。
	if r.state == StateInitializing {
		r.mu.Unlock()
		return ErrSaveInProgress
	}
	// 进入 initializing 状态并拷贝激活回调后释放锁。
	r.state = StateInitializing
	activate := r.activateFn
	r.mu.Unlock()

	// 执行实际激活逻辑（迁移、建池、启动 River）。
	if err := activate(ctx, databaseURL); err != nil {
		// 记录错误并将状态回退至 unconfigured 后返回错误。
		slog.Error("runtime activation failed", "err", err)
		r.resetUnconfigured()
		return err
	}
	// 激活成功日志，记录状态与数据库来源。
	slog.Info("runtime activated", "state", StateReady, "db_source", r.DatabaseSource())
	return nil
}

// SaveAndActivate 校验令牌、探测数据库、先激活再落盘，避免失败后残留坏配置。
func (r *Runtime) SaveAndActivate(ctx context.Context, token, databaseURL string) error {
	// 加锁执行前置状态与令牌校验。
	r.mu.Lock()
	// 已就绪时拒绝覆盖配置。
	if r.state == StateReady {
		r.mu.Unlock()
		return ErrAlreadyConfigured
	}
	// 已有保存/激活任务进行中时直接返回冲突错误。
	if r.state == StateInitializing {
		r.mu.Unlock()
		return ErrSaveInProgress
	}
	// 常量时间校验配库令牌。
	if r.setupToken == "" || subtle.ConstantTimeCompare([]byte(r.setupToken), []byte(token)) != 1 {
		r.mu.Unlock()
		return ErrInvalidSetupToken
	}
	// 切换到 initializing 并快照外部 I/O 所需的函数与配置字段后解锁。
	r.state = StateInitializing
	probe := r.probe
	activate := r.activateFn
	configPath := r.cfg.ConfigPath()
	masterKey := r.cfg.MasterKey
	r.mu.Unlock()

	// 探测目标数据库连通性与扩展完整性。
	result, err := probe(ctx, databaseURL)
	// 探测失败时重置状态并返回错误。
	if err != nil {
		r.resetUnconfigured()
		return err
	}
	// 缺失必需扩展且当前账号无权自动创建时，重置状态并返回含修复 SQL 的错误。
	if !result.OK && !result.CanCreateExtension {
		r.resetUnconfigured()
		return fmt.Errorf("missing extensions: %s", result.RepairSQL)
	}
	// 先执行激活流程（迁移、连接池、River），确保配置可用后再落盘。
	if err := activate(ctx, databaseURL); err != nil {
		r.resetUnconfigured()
		return err
	}
	// 将加密后的数据库连接串写入配置文件。
	if err := config.WriteDatabaseURL(configPath, databaseURL, masterKey); err != nil {
		// 落盘失败时回滚已激活的运行时资源并恢复未配置状态。
		slog.Error("write database config failed; rolling back runtime", "config_path", configPath, "err", err)
		r.rollbackActivated()
		return err
	}
	// 激活与落盘均成功，加锁固化配置来源、清空令牌并确认 ready 状态。
	r.mu.Lock()
	r.cfg.DatabaseURL = databaseURL
	r.cfg.DatabaseSource = config.SourceFile
	r.setupToken = ""
	r.state = StateReady
	r.mu.Unlock()
	// 记录配库完成日志。
	slog.Info("database configured and runtime activated", "config_path", configPath, "db_source", config.SourceFile)
	return nil
}

// rollbackActivated 在配置文件落盘失败时释放已启动的 River 与数据库连接池并回退状态。
func (r *Runtime) rollbackActivated() {
	// 在锁内摘取并清空资源引用，避免锁内执行阻塞性停止/关闭操作。
	r.mu.Lock()
	riverClient := r.river
	pool := r.pool
	r.river = nil
	r.pool = nil
	r.queries = nil
	r.state = StateUnconfigured
	r.mu.Unlock()
	// 先停止异步任务队列，再关闭底层连接池。
	if riverClient != nil {
		_ = riverClient.Stop(context.Background())
	}
	if pool != nil {
		pool.Close()
	}
}

// activateLocked 执行业务迁移、打开连接池、执行 River 迁移并启动 Worker 队列（调用前需已置为 initializing）。
func (r *Runtime) activateLocked(ctx context.Context, databaseURL string) error {
	// 记录激活开始时刻以统计队列启动耗时。
	start := time.Now()
	// 若配置允许启动时自动迁移，则先执行 goose Up 迁移。
	if r.cfg.MigrateOnStart {
		slog.Info("running database migrations")
		// 迁移失败立即中止激活。
		if err := db.Migrate(databaseURL); err != nil {
			return err
		}
		slog.Info("database migrations completed")
	}
	// 创建并 Ping 数据库连接池（含 pgvector 类型注册）。
	pool, err := db.Open(ctx, databaseURL)
	// 连接池打开失败时中止激活。
	if err != nil {
		return err
	}
	slog.Info("database pool connected")
	// 执行 River 队列所需的表结构迁移。
	if err := migrateRiver(ctx, pool); err != nil {
		// 迁移失败时关闭已打开的连接池。
		pool.Close()
		return err
	}
	// 锁内拷贝已注册的 Worker 构造函数切片。
	r.mu.Lock()
	regFns := append([]func(*river.Workers) error(nil), r.workerRegFns...)
	r.mu.Unlock()
	// 构建并注册所有业务 Worker。
	workers, err := newWorkers(regFns...)
	// Worker 注册失败时关闭连接池并返回。
	if err != nil {
		pool.Close()
		return err
	}
	// 基于 pgx 连接池创建 River 客户端并配置默认队列并发度。
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: r.cfg.WorkerConcurrency},
		},
		Workers: workers,
	})
	// 客户端创建失败时关闭连接池并返回。
	if err != nil {
		pool.Close()
		return err
	}
	// 启动 River Worker 消费循环。
	if err := client.Start(ctx); err != nil {
		// 启动失败时关闭连接池并返回。
		pool.Close()
		return err
	}
	// 记录 Worker 队列启动完成及总耗时。
	slog.Info("river worker queue started", "concurrency", r.cfg.WorkerConcurrency, "duration_ms", time.Since(start).Milliseconds())

	// 加锁一次性发布连接池、sqlc 查询对象、River 客户端及 ready 状态。
	r.mu.Lock()
	r.pool = pool
	r.queries = dbgen.New(pool)
	r.river = client
	r.state = StateReady
	r.mu.Unlock()
	return nil
}

// resetUnconfigured 将运行时状态重置为 unconfigured。
func (r *Runtime) resetUnconfigured() {
	// 加锁回退状态字段。
	r.mu.Lock()
	r.state = StateUnconfigured
	r.mu.Unlock()
}

// MarkReadyForTest 将运行时直接标记为 ready，仅用于无数据库单元测试。
func (r *Runtime) MarkReadyForTest() {
	// 加锁模拟已激活且配置来源为文件的状态。
	r.mu.Lock()
	r.state = StateReady
	r.setupToken = ""
	r.cfg.DatabaseSource = config.SourceFile
	r.mu.Unlock()
}

// Close 停止 River 任务队列并关闭数据库连接池。
func (r *Runtime) Close() {
	// 加锁确保关闭过程与状态读取互斥。
	r.mu.Lock()
	defer r.mu.Unlock()
	// 先停止 River 客户端，确保不再发起新数据库操作。
	if r.river != nil {
		// 停止失败仅记录告警，继续关闭连接池。
		if err := r.river.Stop(context.Background()); err != nil {
			slog.Warn("river worker stop error", "err", err)
		} else {
			slog.Info("river worker queue stopped")
		}
	}
	// 若存在连接池则执行关闭并记录日志。
	if r.pool != nil {
		r.pool.Close()
		slog.Info("database pool closed")
	}
}

// newWorkers 创建 River Worker 注册表并依次执行所有注册回调函数。
func newWorkers(regFns ...func(*river.Workers) error) (*river.Workers, error) {
	// 初始化空的 River Workers 容器。
	workers := river.NewWorkers()
	// 逐个调用注册函数。
	for _, fn := range regFns {
		// 忽略空回调项。
		if fn == nil {
			continue
		}
		// 注册失败时立即返回错误。
		if err := fn(workers); err != nil {
			return nil, err
		}
	}
	// 返回完成注册的 Workers 容器。
	return workers, nil
}

// migrateRiver 使用 rivermigrate 将 River 队列依赖的表结构迁移至最新版本。
func migrateRiver(ctx context.Context, pool *pgxpool.Pool) error {
	// 基于 pgx 连接池驱动构建 River 迁移器。
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	// 创建迁移器失败时直接返回。
	if err != nil {
		return err
	}
	// 执行 Up 方向迁移并返回可能发生的错误。
	_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	return err
}
