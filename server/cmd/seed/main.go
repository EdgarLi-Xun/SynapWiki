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

// Optional demo seed CLI. Never runs automatically in production.
// Usage: DATABASE_URL=... SEED_ADMIN_PASSWORD=... go run ./cmd/seed
func main() {
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		cfg, err := config.Load()
		if err != nil || !cfg.HasDatabaseConfig() {
			slog.Error("DATABASE_URL is required to run seed")
			os.Exit(1)
		}
		dsn = cfg.DatabaseURL
	}
	adminPass := strings.TrimSpace(os.Getenv("SEED_ADMIN_PASSWORD"))
	generated := false
	if adminPass == "" {
		var err error
		adminPass, err = crypto.RandomToken(12)
		if err != nil {
			slog.Error("generate seed password", "err", err)
			os.Exit(1)
		}
		generated = true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := db.Migrate(dsn); err != nil {
		slog.Error("migrate", "err", err)
		os.Exit(1)
	}
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		slog.Error("open db", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	var count int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		slog.Error("count users", "err", err)
		os.Exit(1)
	}
	if count > 0 {
		slog.Info("seed skipped: users table is not empty", "users", count)
		return
	}

	hash, err := crypto.HashPassword(adminPass)
	if err != nil {
		slog.Error("hash password", "err", err)
		os.Exit(1)
	}
	adminID := uuid.New()
	personalSpaceID := uuid.New()
	teamSpaceID := uuid.New()

	tx, err := pool.Begin(ctx)
	if err != nil {
		slog.Error("begin tx", "err", err)
		os.Exit(1)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
		INSERT INTO users (id, email, username, display_name, password_hash, global_role)
		VALUES ($1, 'admin@example.com', 'admin', 'Demo Admin', $2, 'admin')
	`, adminID, hash); err != nil {
		slog.Error("insert admin", "err", err)
		os.Exit(1)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO spaces (id, slug, name, description, space_type, default_view, visibility, owner_id)
		VALUES
		  ($1, 'personal-admin', '个人工作台', '仅自己可见的私有笔记空间', 'personal', 'tech_doc', 'private', $3),
		  ($2, 'engineering-handbook', '工程手册示例', '团队共享且公开的示例知识库', 'team', 'tech_doc', 'public', $3)
	`, personalSpaceID, teamSpaceID, adminID); err != nil {
		slog.Error("insert spaces", "err", err)
		os.Exit(1)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO space_members (space_id, user_id, role) VALUES ($1, $2, 'admin')
	`, teamSpaceID, adminID); err != nil {
		slog.Error("insert space member", "err", err)
		os.Exit(1)
	}

	doc1ID := uuid.New()
	doc2ID := uuid.New()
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

	roadmapID := uuid.New()
	stageID := uuid.New()
	if _, err := tx.Exec(ctx, `
		INSERT INTO roadmaps (id, space_id, owner_id, title, description, is_team_shared)
		VALUES ($1, $2, $3, 'Go + pgvector 4周入门路线图', '示例技术栈学习路径', true)
	`, roadmapID, teamSpaceID, adminID); err != nil {
		slog.Error("insert roadmap", "err", err)
		os.Exit(1)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO roadmap_stages (id, roadmap_id, title, sort_order, estimated_hours)
		VALUES ($1, $2, 'Week 1：环境与检索底座', 10, 8)
	`, stageID, roadmapID); err != nil {
		slog.Error("insert stage", "err", err)
		os.Exit(1)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO roadmap_nodes (roadmap_id, stage_id, title, difficulty, estimated_hours, sort_order, linked_doc_ids)
		VALUES ($1, $2, '理解 halfvec HNSW + FTS RRF 混合检索', 'required', 3, 10, ARRAY[$3]::uuid[])
	`, roadmapID, stageID, doc2ID); err != nil {
		slog.Error("insert node", "err", err)
		os.Exit(1)
	}

	if err := tx.Commit(ctx); err != nil {
		slog.Error("commit seed", "err", err)
		os.Exit(1)
	}
	if generated {
		fmt.Printf("Seed complete. Login: admin / %s\n", adminPass)
	} else {
		fmt.Println("Seed complete. Login: admin (password from SEED_ADMIN_PASSWORD)")
	}
}
