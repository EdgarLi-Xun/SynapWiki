-- +goose Up
-- 迁移说明：创建个人到团队空间的统一同步映射表与跨空间附件去重表，并扩展打卡与自测题的路线图可见性
-- 统一「个人 -> 团队空间」同步映射表（严守个人空间绝对隔离，不放宽 personal 访问规则）
CREATE TABLE IF NOT EXISTS team_sync_links (
    -- 同步映射主键 UUID
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 源资源类型，覆盖个人侧各类可同步实体
    source_kind      TEXT NOT NULL CHECK (source_kind IN (
                         'document', 'roadmap', 'checkin', 'quiz',
                         'inbox', 'snippet', 'template', 'qa_conversation', 'qa_message'
                     )),
    -- 源资源记录 ID
    source_id        UUID NOT NULL,
    -- 源资源归属用户 ID，用户删除时级联删除映射
    owner_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- 目标团队空间内的资源类型：document、roadmap、snippet、template
    target_kind      TEXT NOT NULL CHECK (target_kind IN (
                         'document', 'roadmap', 'snippet', 'template'
                     )),
    -- 目标资源记录 ID
    target_id        UUID NOT NULL,
    -- 目标团队空间 ID，空间删除时级联删除映射
    target_space_id  UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    -- 是否开启源变更自动同步至团队空间，默认 false
    auto_sync        BOOLEAN NOT NULL DEFAULT false,
    -- 最近一次同步时的源内容哈希，默认空串
    last_synced_hash TEXT NOT NULL DEFAULT '',
    -- 最近一次同步完成时间
    last_synced_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 映射记录创建时间
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 唯一约束：防止同一源资源与同一目标资源建立重复映射
    UNIQUE (source_kind, source_id, target_kind, target_id)
);

-- 按归属用户与源资源反查其团队同步记录的复合索引
CREATE INDEX IF NOT EXISTS idx_team_sync_links_source
    ON team_sync_links(owner_id, source_kind, source_id);
-- 按目标团队空间查询同步链接的索引
CREATE INDEX IF NOT EXISTS idx_team_sync_links_target_space
    ON team_sync_links(target_space_id);

-- 跨空间同步附件去重映射，避免重复同步生成冗余磁盘文件并防止跨空间 404 裂图
CREATE TABLE IF NOT EXISTS team_sync_assets (
    -- 源空间附件 ID，源附件删除时级联删除映射
    source_asset_id UUID NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    -- 目标团队空间 ID，目标空间删除时级联删除映射
    target_space_id UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    -- 同步到目标空间后的附件 ID，目标附件删除时级联删除映射
    target_asset_id UUID NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    -- 附件映射记录创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 联合主键：保证同一源附件在同一目标空间内只映射一份目标附件
    PRIMARY KEY (source_asset_id, target_space_id)
);

-- 学习打卡与节点自测题支持在所属路线图内按需对团队成员可见（默认 private）
-- 为 learning_checkins 新增 visibility 列，限制取值为 private 或 roadmap
ALTER TABLE learning_checkins
    -- 打卡记录可见性：private（仅自己可见）、roadmap（路线图内可见），默认 private
    ADD COLUMN IF NOT EXISTS visibility TEXT NOT NULL DEFAULT 'private'
    -- 约束可见性枚举值
    CHECK (visibility IN ('private', 'roadmap'));

-- 为 roadmap_node_quizzes 新增 visibility 列，限制取值为 private 或 roadmap
ALTER TABLE roadmap_node_quizzes
    -- 自测题可见性：private（仅自己可见）、roadmap（路线图内可见），默认 private
    ADD COLUMN IF NOT EXISTS visibility TEXT NOT NULL DEFAULT 'private'
    -- 约束可见性枚举值
    CHECK (visibility IN ('private', 'roadmap'));

-- 按路线图、可见性、打卡日期及创建时间倒序查询打卡记录的部分索引
CREATE INDEX IF NOT EXISTS idx_learning_checkins_roadmap_vis
    ON learning_checkins(roadmap_id, visibility, checkin_date DESC, created_at DESC)
    WHERE roadmap_id IS NOT NULL;

-- 按路线图、节点、可见性及创建时间倒序查询节点自测题的复合索引
CREATE INDEX IF NOT EXISTS idx_node_quizzes_roadmap_vis
    ON roadmap_node_quizzes(roadmap_id, node_id, visibility, created_at DESC);

-- +goose Down
-- 回滚：删除路线图可见性相关索引
DROP INDEX IF EXISTS idx_node_quizzes_roadmap_vis;
DROP INDEX IF EXISTS idx_learning_checkins_roadmap_vis;
-- 回滚：移除自测题与学习打卡表的 visibility 列
ALTER TABLE roadmap_node_quizzes DROP COLUMN IF EXISTS visibility;
ALTER TABLE learning_checkins DROP COLUMN IF EXISTS visibility;
-- 回滚：删除跨空间附件去重映射表与团队同步映射表
DROP TABLE IF EXISTS team_sync_assets;
DROP TABLE IF EXISTS team_sync_links;
