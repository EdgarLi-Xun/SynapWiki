// Package db 封装 PostgreSQL 连接池创建、goose 迁移、database/sql 适配与连通性探测。
package db

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	pgxvec "github.com/pgvector/pgvector-go/pgx"
	"github.com/pressly/goose/v3"
	"github.com/synapwiki/synapwiki/server/migrations"
)

// Open 创建 pgx 连接池，并在每个新建连接上注册 pgvector 向量类型。
func Open(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	// 解析数据库连接串为连接池配置。
	cfg, err := pgxpool.ParseConfig(databaseURL)
	// 连接串格式错误时包装上下文并返回。
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	// 在每个物理连接建立后注册 pgvector 自定义类型，确保向量读写正常。
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		return pgxvec.RegisterTypes(ctx, conn)
	}
	// 使用配置初始化连接池。
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	// 创建连接池失败时包装错误返回。
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}
	// 立即发起 Ping 验证数据库可达且鉴权成功。
	if err := pool.Ping(ctx); err != nil {
		// 探测失败时及时释放已创建的连接池资源。
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	// 返回已验证可用的连接池。
	return pool, nil
}

// Migrate 使用 goose 执行嵌入文件系统中的全部 Up 迁移脚本。
func Migrate(databaseURL string) error {
	// 通过 pgx 标准库驱动打开 database/sql 连接句柄供 goose 使用。
	sqlDB, err := sql.Open("pgx", databaseURL)
	// 打开失败时直接返回错误。
	if err != nil {
		return err
	}
	// 函数退出时确保关闭临时数据库连接。
	defer sqlDB.Close()

	// 指定嵌入的迁移文件系统作为 goose 读取源。
	goose.SetBaseFS(migrations.FS)
	// 将迁移方言设置为 PostgreSQL。
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	// 从嵌入文件系统根目录按序执行全部未应用的 Up 迁移。
	if err := goose.Up(sqlDB, "."); err != nil {
		// 迁移失败时包装错误便于排查。
		return fmt.Errorf("goose up: %w", err)
	}
	// 全部迁移执行成功。
	return nil
}

// SQLDB 把 pgx 连接池包装成标准库 *sql.DB，供需要 database/sql 接口的组件使用。
func SQLDB(pool *pgxpool.Pool) *sql.DB {
	// 复用现有连接池底层连接创建 *sql.DB 适配器。
	return stdlib.OpenDBFromPool(pool)
}

// SchemaFS 暴露嵌入的 SQL 迁移文件系统，便于测试读取。
func SchemaFS() fs.FS {
	// 直接返回 migrations 包导出的嵌入 FS。
	return migrations.FS
}
