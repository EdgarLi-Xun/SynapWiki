-- +goose Up
-- 迁移说明：创建学习路线图节点自测题表及查询索引

-- 路线图节点自测题表：保存用户针对某个路线图节点生成的自测题内容及模型用量
CREATE TABLE IF NOT EXISTS roadmap_node_quizzes (
    -- 自测题记录主键 UUID
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属学习路线图 ID，路线图删除时级联删除
    roadmap_id        UUID NOT NULL REFERENCES roadmaps(id) ON DELETE CASCADE,
    -- 所属路线图节点 ID，节点删除时级联删除
    node_id           UUID NOT NULL REFERENCES roadmap_nodes(id) ON DELETE CASCADE,
    -- 生成/归属用户 ID，用户删除时级联删除
    user_id           UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- 自测题 Markdown 正文
    content_md        TEXT NOT NULL,
    -- 生成该自测题所用的模型名称，默认空串
    model_name        TEXT NOT NULL DEFAULT '',
    -- 本次生成的输入提示词 Token 数，默认 0
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    -- 本次生成的补全输出 Token 数，默认 0
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    -- 自测题记录创建时间
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 按路线图、节点、用户与创建时间倒序检索历史自测题的复合索引
CREATE INDEX IF NOT EXISTS idx_node_quizzes_lookup
    ON roadmap_node_quizzes(roadmap_id, node_id, user_id, created_at DESC);

-- +goose Down
-- 回滚：删除路线图节点自测题表（及其附属索引）
DROP TABLE IF EXISTS roadmap_node_quizzes;
