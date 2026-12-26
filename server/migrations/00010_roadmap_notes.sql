-- +goose Up
-- 迁移说明：扩展文档来源枚举以支持 roadmap，并创建路线图笔记表及跨载体同步映射表

-- 扩展 documents.source_type 支持 roadmap 来源（仅当旧约束存在时替换）。
-- 删除旧的 documents.source_type 检查约束
ALTER TABLE documents DROP CONSTRAINT IF EXISTS documents_source_type_check;
-- 重建 documents.source_type 检查约束，新增 roadmap 来源类型
ALTER TABLE documents ADD CONSTRAINT documents_source_type_check
    -- 约束文档来源仅允许 manual、git、url、import、checkin、roadmap
    CHECK (source_type IN ('manual', 'git', 'url', 'import', 'checkin', 'roadmap'));

-- 学习路线图笔记表：存储路线图整体或特定节点下的学习笔记
CREATE TABLE IF NOT EXISTS roadmap_notes (
    -- 笔记主键 UUID
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属学习路线图 ID，路线图删除时级联删除
    roadmap_id   UUID NOT NULL REFERENCES roadmaps(id) ON DELETE CASCADE,
    -- 关联的路线图节点 ID，可为空；节点删除时置空以保留路线图级笔记
    node_id      UUID REFERENCES roadmap_nodes(id) ON DELETE SET NULL,
    -- 笔记作者用户 ID，用户删除时级联删除
    author_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- 笔记标题
    title        TEXT NOT NULL,
    -- 笔记 Markdown 正文，默认空串
    content_md   TEXT NOT NULL DEFAULT '',
    -- 笔记标签数组，默认空数组
    tags         TEXT[] NOT NULL DEFAULT '{}',
    -- 笔记可见性：private（仅作者可见）、roadmap（路线图内可见），默认 private
    visibility   TEXT NOT NULL DEFAULT 'private'
                 -- 约束可见性仅允许 private 或 roadmap
                 CHECK (visibility IN ('private', 'roadmap')),
    -- 笔记内容哈希，用于同步变更检测，默认空串
    content_hash TEXT NOT NULL DEFAULT '',
    -- 笔记创建时间
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 笔记最后更新时间
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 按路线图与更新时间倒序检索笔记列表的复合索引
CREATE INDEX IF NOT EXISTS idx_roadmap_notes_lookup
    ON roadmap_notes(roadmap_id, updated_at DESC);
-- 按路线图、节点与更新时间倒序检索节点笔记的部分索引（仅覆盖绑定节点的记录）
CREATE INDEX IF NOT EXISTS idx_roadmap_notes_node
    ON roadmap_notes(roadmap_id, node_id, updated_at DESC)
    WHERE node_id IS NOT NULL;

-- 路线图笔记同步关系表：记录笔记同步至文档库或收件箱的目标映射及自动同步状态
CREATE TABLE IF NOT EXISTS roadmap_note_syncs (
    -- 同步映射主键 UUID
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 源路线图笔记 ID，笔记删除时级联删除映射
    note_id          UUID NOT NULL REFERENCES roadmap_notes(id) ON DELETE CASCADE,
    -- 同步目标类型：document（文档）或 inbox（收件箱条目），默认 document
    target_kind      TEXT NOT NULL DEFAULT 'document'
                     -- 约束目标类型仅允许 document 或 inbox
                     CHECK (target_kind IN ('document', 'inbox')),
    -- 目标文档 ID（target_kind='document' 时必填），文档删除时级联删除映射
    document_id      UUID REFERENCES documents(id) ON DELETE CASCADE,
    -- 目标收件箱条目 ID（target_kind='inbox' 时必填），条目删除时级联删除映射
    inbox_item_id    UUID REFERENCES inbox_items(id) ON DELETE CASCADE,
    -- 同步目标所属空间 ID，空间删除时级联删除映射
    target_space_id  UUID REFERENCES spaces(id) ON DELETE CASCADE,
    -- 同步为文档时的文档类型：rfc、tech_doc、faq、blog，可为空
    target_doc_type  TEXT CHECK (target_doc_type IN ('rfc', 'tech_doc', 'faq', 'blog')),
    -- 同步为文档时的父级目录/文档 ID，父节点删除时置空
    target_parent_id UUID REFERENCES documents(id) ON DELETE SET NULL,
    -- 是否开启变更自动同步，默认 false
    auto_sync        BOOLEAN NOT NULL DEFAULT false,
    -- 最近一次同步完成时的内容哈希，默认空串
    last_synced_hash TEXT NOT NULL DEFAULT '',
    -- 最近一次同步时间
    last_synced_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 同步映射创建时间
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 排他约束：确保 target_kind 与 document_id / inbox_item_id 的非空组合严格一致
    CHECK (
        (target_kind = 'document' AND document_id IS NOT NULL AND inbox_item_id IS NULL) OR
        (target_kind = 'inbox' AND inbox_item_id IS NOT NULL AND document_id IS NULL)
    )
);

-- 防止同一笔记与同一文档建立重复同步映射的部分唯一索引
CREATE UNIQUE INDEX IF NOT EXISTS idx_roadmap_note_syncs_doc
    ON roadmap_note_syncs(note_id, document_id) WHERE document_id IS NOT NULL;
-- 防止同一笔记与同一收件箱条目建立重复同步映射的部分唯一索引
CREATE UNIQUE INDEX IF NOT EXISTS idx_roadmap_note_syncs_inbox
    ON roadmap_note_syncs(note_id, inbox_item_id) WHERE inbox_item_id IS NOT NULL;
-- 按源笔记查询所有同步映射的索引
CREATE INDEX IF NOT EXISTS idx_roadmap_note_syncs_note
    ON roadmap_note_syncs(note_id);

-- +goose Down
-- 回滚：先删除同步映射表，再删除路线图笔记表
DROP TABLE IF EXISTS roadmap_note_syncs;
DROP TABLE IF EXISTS roadmap_notes;
-- 移除含 roadmap 的 documents.source_type 检查约束
ALTER TABLE documents DROP CONSTRAINT IF EXISTS documents_source_type_check;
-- 恢复原有的 documents.source_type 检查约束（不含 roadmap）
ALTER TABLE documents ADD CONSTRAINT documents_source_type_check
    CHECK (source_type IN ('manual', 'git', 'url', 'import', 'checkin'));
