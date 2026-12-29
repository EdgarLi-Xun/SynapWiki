-- +goose Up
-- 迁移说明：扩展 documents.doc_type 支持独立脑图（mindmap）与独立流程图（flowchart）文档类型

-- +goose StatementBegin
-- 动态查找并删除 documents 表上涉及 doc_type 的既有 CHECK 约束（兼容自动命名）
DO $$
DECLARE
    cname TEXT;
BEGIN
    SELECT con.conname INTO cname
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    WHERE rel.relname = 'documents'
      AND con.contype = 'c'
      AND pg_get_constraintdef(con.oid) LIKE '%doc_type%';
    IF cname IS NOT NULL THEN
        EXECUTE format('ALTER TABLE documents DROP CONSTRAINT %I', cname);
    END IF;
END $$;
-- +goose StatementEnd

-- 重建 documents.doc_type 检查约束，新增 mindmap 与 flowchart 类型
ALTER TABLE documents
    ADD CONSTRAINT documents_doc_type_check
    CHECK (doc_type IN ('rfc', 'tech_doc', 'faq', 'blog', 'mindmap', 'flowchart'));

COMMENT ON COLUMN documents.doc_type IS '文档类型：rfc、tech_doc、faq、blog、mindmap、flowchart';

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE
    cname TEXT;
BEGIN
    SELECT con.conname INTO cname
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    WHERE rel.relname = 'documents'
      AND con.contype = 'c'
      AND pg_get_constraintdef(con.oid) LIKE '%doc_type%';
    IF cname IS NOT NULL THEN
        EXECUTE format('ALTER TABLE documents DROP CONSTRAINT %I', cname);
    END IF;
END $$;
-- +goose StatementEnd

UPDATE documents SET doc_type = 'tech_doc' WHERE doc_type IN ('mindmap', 'flowchart');

ALTER TABLE documents
    ADD CONSTRAINT documents_doc_type_check
    CHECK (doc_type IN ('rfc', 'tech_doc', 'faq', 'blog'));
