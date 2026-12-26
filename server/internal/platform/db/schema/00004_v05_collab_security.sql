-- sqlc schema 快照：协作、安全治理及相关表。

-- +goose Up
-- 域二/三/五剩余 9 张表（v0.5 协作与安全治理）

-- 文档历史版本表。
CREATE TABLE document_revisions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id     UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    version_no      INTEGER NOT NULL,
    title           TEXT NOT NULL,
    content_md      TEXT NOT NULL,
    frontmatter     JSONB NOT NULL DEFAULT '{}'::jsonb,
    change_note     TEXT,
    created_by      UUID NOT NULL REFERENCES users(id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (document_id, version_no)
);

-- 文档双链表。
CREATE TABLE document_links (
    source_doc_id   UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    target_doc_id   UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    anchor_text     TEXT,
    PRIMARY KEY (source_doc_id, target_doc_id)
);
-- 索引 idx_doc_links_target。
CREATE INDEX idx_doc_links_target ON document_links(target_doc_id);

-- document_comments 表。
CREATE TABLE document_comments (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id       UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    parent_comment_id UUID REFERENCES document_comments(id) ON DELETE CASCADE,
    author_id         UUID NOT NULL REFERENCES users(id),
    quote_text        TEXT,
    anchor_meta       JSONB,
    body_md           TEXT NOT NULL,
    mentioned_users   UUID[] NOT NULL DEFAULT '{}',
    resolved_by       UUID REFERENCES users(id),
    resolved_at       TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- document_templates 表。
CREATE TABLE document_templates (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    space_id        UUID REFERENCES spaces(id) ON DELETE CASCADE,
    owner_id        UUID NOT NULL REFERENCES users(id),
    name            TEXT NOT NULL,
    doc_type        TEXT NOT NULL,
    content_md      TEXT NOT NULL,
    frontmatter     JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- inbox_items 表。
CREATE TABLE inbox_items (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    content_md      TEXT NOT NULL,
    tags            TEXT[] NOT NULL DEFAULT '{}',
    attachments     JSONB NOT NULL DEFAULT '[]'::jsonb,
    ocr_text        TEXT,
    archived_doc_id UUID REFERENCES documents(id) ON DELETE SET NULL,
    archived_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 索引 idx_inbox_user_time。
CREATE INDEX idx_inbox_user_time ON inbox_items(user_id, created_at DESC);

-- code_snippets 表。
CREATE TABLE code_snippets (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    space_id         UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    owner_id         UUID NOT NULL REFERENCES users(id),
    title            TEXT NOT NULL,
    description      TEXT,
    language         TEXT NOT NULL DEFAULT 'bash',
    category         TEXT,
    command_template TEXT NOT NULL,
    variables_schema JSONB NOT NULL DEFAULT '[]'::jsonb,
    tags             TEXT[] NOT NULL DEFAULT '{}',
    use_count        INTEGER NOT NULL DEFAULT 0,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 索引 idx_snippets_trgm。
CREATE INDEX idx_snippets_trgm ON code_snippets USING GIN (command_template gin_trgm_ops);

-- media_assets 表。
CREATE TABLE media_assets (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    space_id        UUID REFERENCES spaces(id) ON DELETE SET NULL,
    uploader_id     UUID NOT NULL REFERENCES users(id),
    storage_key     TEXT NOT NULL UNIQUE,
    mime_type       TEXT NOT NULL,
    size_bytes      BIGINT NOT NULL,
    extracted_text  TEXT,
    extract_status  TEXT NOT NULL DEFAULT 'skipped'
                    CHECK (extract_status IN ('skipped', 'pending', 'ready', 'failed')),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- git_sync_repos 表。
CREATE TABLE git_sync_repos (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    space_id               UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    provider               TEXT NOT NULL CHECK (provider IN ('github', 'gitlab', 'gitea')),
    repo_url               TEXT NOT NULL,
    branch                 TEXT NOT NULL DEFAULT 'main',
    docs_subpath           TEXT NOT NULL DEFAULT '/',
    auth_token_encrypted   BYTEA,
    webhook_secret_hash    TEXT,
    sync_mode              TEXT NOT NULL DEFAULT 'pull_only' CHECK (sync_mode IN ('pull_only', 'bidirectional')),
    last_commit_sha        TEXT,
    last_synced_at         TIMESTAMPTZ,
    sync_status            TEXT NOT NULL DEFAULT 'idle',
    created_by             UUID NOT NULL REFERENCES users(id)
);

-- doc_requests 表。
CREATE TABLE doc_requests (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    space_id             UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    title                TEXT NOT NULL,
    description          TEXT,
    source_qa_message_id UUID REFERENCES qa_messages(id) ON DELETE SET NULL,
    requester_id         UUID NOT NULL REFERENCES users(id),
    assignee_id          UUID REFERENCES users(id),
    status               TEXT NOT NULL DEFAULT 'open'
                         CHECK (status IN ('open', 'claimed', 'resolved', 'closed')),
    upvote_user_ids      UUID[] NOT NULL DEFAULT '{}',
    resolved_doc_id      UUID REFERENCES documents(id) ON DELETE SET NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE IF EXISTS doc_requests;
DROP TABLE IF EXISTS git_sync_repos;
DROP TABLE IF EXISTS media_assets;
DROP TABLE IF EXISTS code_snippets;
DROP TABLE IF EXISTS inbox_items;
DROP TABLE IF EXISTS document_templates;
DROP TABLE IF EXISTS document_comments;
DROP TABLE IF EXISTS document_links;
DROP TABLE IF EXISTS document_revisions;
