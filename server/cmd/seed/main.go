// Package main 提供 SynapWiki 可选的演示数据初始化命令行工具入口。
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/db"
)

// main 执行演示数据初始化流程，仅在手动运行且 users 表为空时写入示例管理员、空间、文档与路线图。
// 生产环境不会自动执行此命令。
// 用法：DATABASE_URL=... SEED_ADMIN_PASSWORD=... go run ./cmd/seed
func main() {
	// 优先读取环境变量中的数据库连接串并去除首尾空白
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	// 环境变量未提供连接串时，回退到应用配置加载
	if dsn == "" {
		// 加载配置文件与环境变量组成的全局配置
		cfg, err := config.Load()
		// 若配置加载失败或未包含数据库配置，则记录错误并退出
		if err != nil || !cfg.HasDatabaseConfig() {
			slog.Error("DATABASE_URL is required to run seed")
			os.Exit(1)
		}
		// 复用配置中的数据库连接串
		dsn = cfg.DatabaseURL
	}
	// 读取可选的演示管理员初始密码并去除首尾空白
	adminPass := strings.TrimSpace(os.Getenv("SEED_ADMIN_PASSWORD"))
	// 标记管理员密码是否由程序随机生成
	generated := false
	// 未显式传入密码时，自动生成一个随机密码
	if adminPass == "" {
		// 声明密码生成阶段使用的错误变量
		var err error
		// 生成长度为 12 的随机令牌作为初始密码
		adminPass, err = crypto.RandomToken(12)
		// 生成失败时记录错误并以非零状态码退出
		if err != nil {
			slog.Error("generate seed password", "err", err)
			os.Exit(1)
		}
		// 记录本次密码为随机生成，以便结束后打印给操作者
		generated = true
	}

	// 创建带 30 秒超时的上下文，限制迁移与写入总耗时
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	// 函数退出前释放上下文资源
	defer cancel()

	// 先执行数据库迁移，确保表结构与扩展就绪
	if err := db.Migrate(dsn); err != nil {
		slog.Error("migrate", "err", err)
		os.Exit(1)
	}
	// 打开数据库连接池
	pool, err := db.Open(ctx, dsn)
	// 连接失败时记录错误并退出
	if err != nil {
		slog.Error("open db", "err", err)
		os.Exit(1)
	}
	// 函数退出前关闭连接池
	defer pool.Close()

	// 保存当前 users 表中的记录总数
	var count int
	// 查询用户总数，用于实现幂等跳过
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		slog.Error("count users", "err", err)
		os.Exit(1)
	}
	// 已有用户时跳过演示数据写入，避免污染现有环境
	if count > 0 {
		slog.Info("seed skipped: users table is not empty", "users", count)
		return
	}

	// 对管理员明文密码进行哈希处理，避免明文落库
	hash, err := crypto.HashPassword(adminPass)
	// 哈希失败时记录错误并退出
	if err != nil {
		slog.Error("hash password", "err", err)
		os.Exit(1)
	}
	// 预生成管理员用户 UUID
	adminID := uuid.New()
	// 预生成管理员个人空间 UUID
	personalSpaceID := uuid.New()
	// 预生成公开团队示例空间 UUID
	teamSpaceID := uuid.New()

	// 开启数据库事务，保证所有演示数据原子提交
	tx, err := pool.Begin(ctx)
	// 开启事务失败时记录错误并退出
	if err != nil {
		slog.Error("begin tx", "err", err)
		os.Exit(1)
	}
	// 若后续未成功提交，则在退出时自动回滚事务
	defer tx.Rollback(ctx)

	// 插入演示管理员账号记录
	if _, err := tx.Exec(ctx, `
		INSERT INTO users (id, email, username, display_name, password_hash, global_role)
		VALUES ($1, 'admin@example.com', 'admin', 'Demo Admin', $2, 'admin')
	`, adminID, hash); err != nil {
		slog.Error("insert admin", "err", err)
		os.Exit(1)
	}
	// 插入个人私有工作台与公开工程手册两个示例空间
	if _, err := tx.Exec(ctx, `
		INSERT INTO spaces (id, slug, name, description, space_type, default_view, visibility, owner_id)
		VALUES
		  ($1, 'personal-admin', '个人工作台', '仅自己可见的私有笔记空间', 'personal', 'tech_doc', 'private', $3),
		  ($2, 'engineering-handbook', '工程手册示例', '团队共享且公开的示例知识库', 'team', 'tech_doc', 'public', $3)
	`, personalSpaceID, teamSpaceID, adminID); err != nil {
		slog.Error("insert spaces", "err", err)
		os.Exit(1)
	}
	// 将演示管理员加入公开团队空间并授予 admin 角色
	if _, err := tx.Exec(ctx, `
		INSERT INTO space_members (space_id, user_id, role) VALUES ($1, $2, 'admin')
	`, teamSpaceID, adminID); err != nil {
		slog.Error("insert space member", "err", err)
		os.Exit(1)
	}

	// 预生成第一篇示例文档 UUID
	doc1ID := uuid.New()
	// 预生成第二篇示例文档 UUID
	doc2ID := uuid.New()
	// 插入两篇已发布的示例文档，并使用去掉连字符并加 n 前缀的 UUID 作为 ltree 路径
	if _, err := tx.Exec(ctx, `
		INSERT INTO documents (id, space_id, tree_path, sort_order, is_folder, slug, title, doc_type, content_md, status, owner_id, created_by, updated_by, published_at)
		VALUES
		  ($1, $3, $5::ltree, 10, false, 'welcome-synapwiki', '欢迎使用 SynapWiki', 'tech_doc', $7, 'published', $4, $4, $4, now()),
		  ($2, $3, $6::ltree, 20, false, 'faq-pgvector-setup', 'FAQ：pgvector 索引排查', 'faq', $8, 'published', $4, $4, $4, now())
	`,
		doc1ID, doc2ID, teamSpaceID, adminID,
		"n"+strings.ReplaceAll(doc1ID.String(), "-", ""),
		"n"+strings.ReplaceAll(doc2ID.String(), "-", ""),
		"---\ntags: [onboarding, synapwiki]\n---\n# 欢迎使用 SynapWiki\n\n这是一个公开示例空间，支持 `/p/engineering-handbook` 公开浏览以及 `/p/engineering-handbook/llms.txt` AI 检索索引。\n\n```go\nfmt.Println(\"Hello SynapWiki\")\n```\n",
		"---\ntags: [postgres, pgvector, faq]\n---\n# pgvector 索引排查\n\n## 找不到 vector 扩展怎么办？\n\n请确认使用 `pgvector/pgvector:pg17` 镜像，或由 DBA 提前执行 `CREATE EXTENSION vector;`。\n",
	); err != nil {
		slog.Error("insert sample docs", "err", err)
		os.Exit(1)
	}

	// 预生成示例学习路线图 UUID
	roadmapID := uuid.New()
	// 预生成示例路线图阶段 UUID
	stageID := uuid.New()
	// 插入团队共享的示例学习路线图
	if _, err := tx.Exec(ctx, `
		INSERT INTO roadmaps (id, space_id, owner_id, title, description, is_team_shared)
		VALUES ($1, $2, $3, 'Go + pgvector 4周入门路线图', '示例技术栈学习路径', true)
	`, roadmapID, teamSpaceID, adminID); err != nil {
		slog.Error("insert roadmap", "err", err)
		os.Exit(1)
	}
	// 插入示例路线图的第一个学习阶段
	if _, err := tx.Exec(ctx, `
		INSERT INTO roadmap_stages (id, roadmap_id, title, sort_order, estimated_hours)
		VALUES ($1, $2, 'Week 1：环境与检索底座', 10, 8)
	`, stageID, roadmapID); err != nil {
		slog.Error("insert stage", "err", err)
		os.Exit(1)
	}
	// 插入示例学习节点并关联 pgvector FAQ 示例文档
	if _, err := tx.Exec(ctx, `
		INSERT INTO roadmap_nodes (roadmap_id, stage_id, title, difficulty, estimated_hours, sort_order, linked_doc_ids)
		VALUES ($1, $2, '理解 halfvec HNSW + FTS RRF 混合检索', 'required', 3, 10, ARRAY[$3]::uuid[])
	`, roadmapID, stageID, doc2ID); err != nil {
		slog.Error("insert node", "err", err)
		os.Exit(1)
	}

	// 提交事务，使全部演示数据生效
	if err := tx.Commit(ctx); err != nil {
		slog.Error("commit seed", "err", err)
		os.Exit(1)
	}
	// 根据密码来源输出完成提示，随机生成的密码直接打印给操作者
	if generated {
		fmt.Printf("Seed complete. Login: admin / %s\n", adminPass)
	} else {
		fmt.Println("Seed complete. Login: admin (password from SEED_ADMIN_PASSWORD)")
	}
}
