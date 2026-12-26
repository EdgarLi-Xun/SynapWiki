-- +goose Up
-- 迁移说明：创建 v0.1 附件资源表及其空间、文档维度索引

-- 附件元数据表：记录上传至空间或文档的文件存储信息
CREATE TABLE attachments (
    -- 附件主键 UUID，默认通过 pgcrypto 随机生成
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属空间 ID，空间删除时级联删除附件记录
    space_id      UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    -- 关联文档 ID，允许为空；文档删除时置空以保留空间级附件记录
    document_id   UUID REFERENCES documents(id) ON DELETE SET NULL,
    -- 原始文件名
    filename      TEXT NOT NULL,
    -- 文件 MIME 类型
    content_type  TEXT NOT NULL,
    -- 文件大小，单位为字节
    size_bytes    BIGINT NOT NULL,
    -- 对象存储或本地存储中的唯一键，全局唯一
    storage_key   TEXT NOT NULL UNIQUE,
    -- 上传者用户 ID，外键关联 users.id
    created_by    UUID NOT NULL REFERENCES users(id),
    -- 附件记录创建时间
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 按空间与创建时间倒序查询附件列表的复合索引
CREATE INDEX idx_attachments_space ON attachments(space_id, created_at DESC);
-- 按关联文档查询附件的索引
CREATE INDEX idx_attachments_document ON attachments(document_id);

-- +goose Down
-- 回滚：删除附件表（及其附属索引）
DROP TABLE IF EXISTS attachments;
