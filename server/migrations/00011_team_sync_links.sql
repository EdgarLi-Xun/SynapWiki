-- +goose Up
-- 统一「个人 -> 团队空间」同步映射表（严守个人空间绝对隔离，不放宽 personal 访问规则）
CREATE TABLE IF NOT EXISTS team_sync_links (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_kind      TEXT NOT NULL CHECK (source_kind IN (
                         'document', 'roadmap', 'checkin', 'quiz',
                         'inbox', 'snippet', 'template', 'qa_conversation', 'qa_message'
                     )),
    source_id        UUID NOT NULL,
    owner_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    target_kind      TEXT NOT NULL CHECK (target_kind IN (
                         'document', 'roadmap', 'snippet', 'template'
                     )),
    target_id        UUID NOT NULL,
    target_space_id  UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    auto_sync        BOOLEAN NOT NULL DEFAULT false,
    last_synced_hash TEXT NOT NULL DEFAULT '',
    last_synced_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_kind, source_id, target_kind, target_id)
);

CREATE INDEX IF NOT EXISTS idx_team_sync_links_source
    ON team_sync_links(owner_id, source_kind, source_id);
CREATE INDEX IF NOT EXISTS idx_team_sync_links_target_space
    ON team_sync_links(target_space_id);

-- 跨空间同步附件去重映射，避免重复同步生成冗余磁盘文件并防止跨空间 404 裂图
CREATE TABLE IF NOT EXISTS team_sync_assets (
    source_asset_id UUID NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    target_space_id UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    target_asset_id UUID NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (source_asset_id, target_space_id)
);

-- 学习打卡与节点自测题支持在所属路线图内按需对团队成员可见（默认 private）
ALTER TABLE learning_checkins
    ADD COLUMN IF NOT EXISTS visibility TEXT NOT NULL DEFAULT 'private'
    CHECK (visibility IN ('private', 'roadmap'));

ALTER TABLE roadmap_node_quizzes
    ADD COLUMN IF NOT EXISTS visibility TEXT NOT NULL DEFAULT 'private'
    CHECK (visibility IN ('private', 'roadmap'));

CREATE INDEX IF NOT EXISTS idx_learning_checkins_roadmap_vis
    ON learning_checkins(roadmap_id, visibility, checkin_date DESC, created_at DESC)
    WHERE roadmap_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_node_quizzes_roadmap_vis
    ON roadmap_node_quizzes(roadmap_id, node_id, visibility, created_at DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_node_quizzes_roadmap_vis;
DROP INDEX IF EXISTS idx_learning_checkins_roadmap_vis;
ALTER TABLE roadmap_node_quizzes DROP COLUMN IF EXISTS visibility;
ALTER TABLE learning_checkins DROP COLUMN IF EXISTS visibility;
DROP TABLE IF EXISTS team_sync_assets;
DROP TABLE IF EXISTS team_sync_links;
