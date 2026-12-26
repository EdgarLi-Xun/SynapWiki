-- +goose Up
-- 迁移说明：将 documents 表的 (space_id, slug) 唯一约束调整为仅对未软删除记录生效的部分唯一索引
-- 移除原有对所有行（含软删除记录）生效的联合唯一约束
ALTER TABLE documents DROP CONSTRAINT IF EXISTS documents_space_id_slug_key;
-- 创建仅针对未软删除文档（deleted_at IS NULL）的 (space_id, slug) 部分唯一索引
CREATE UNIQUE INDEX IF NOT EXISTS idx_docs_space_slug_active
    ON documents(space_id, slug)
    WHERE deleted_at IS NULL;

-- +goose Down
-- 回滚：删除存活文档部分唯一索引
DROP INDEX IF EXISTS idx_docs_space_slug_active;
-- 回滚前提：软删除记录与存活记录之间不存在重复的 (space_id, slug)。
-- 恢复全表范围的 (space_id, slug) 联合唯一约束
ALTER TABLE documents ADD CONSTRAINT documents_space_id_slug_key UNIQUE (space_id, slug);
