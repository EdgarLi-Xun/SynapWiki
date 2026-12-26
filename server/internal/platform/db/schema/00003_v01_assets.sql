-- sqlc schema 快照：附件等资源表。

-- 附件表：空间文档附件元数据与存储键。
CREATE TABLE attachments (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    space_id      UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    document_id   UUID REFERENCES documents(id) ON DELETE SET NULL,
    filename      TEXT NOT NULL,
    content_type  TEXT NOT NULL,
    size_bytes    BIGINT NOT NULL,
    storage_key   TEXT NOT NULL UNIQUE,
    created_by    UUID NOT NULL REFERENCES users(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 索引 idx_attachments_space。
CREATE INDEX idx_attachments_space ON attachments(space_id, created_at DESC);
-- 索引 idx_attachments_document。
CREATE INDEX idx_attachments_document ON attachments(document_id);
