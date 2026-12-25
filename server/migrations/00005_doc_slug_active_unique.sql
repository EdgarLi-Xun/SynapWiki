-- +goose Up
ALTER TABLE documents DROP CONSTRAINT IF EXISTS documents_space_id_slug_key;
CREATE UNIQUE INDEX IF NOT EXISTS idx_docs_space_slug_active
    ON documents(space_id, slug)
    WHERE deleted_at IS NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_docs_space_slug_active;
-- 回滚前提：软删除记录与存活记录之间不存在重复的 (space_id, slug)。
ALTER TABLE documents ADD CONSTRAINT documents_space_id_slug_key UNIQUE (space_id, slug);
