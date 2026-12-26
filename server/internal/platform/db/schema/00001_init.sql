-- sqlc schema 快照：初始化扩展与基础业务表。列级细节以 migrations 为准。

-- 启用所需 PostgreSQL 扩展。
CREATE EXTENSION IF NOT EXISTS pgcrypto;
-- 启用所需 PostgreSQL 扩展。
CREATE EXTENSION IF NOT EXISTS vector;
-- 启用所需 PostgreSQL 扩展。
CREATE EXTENSION IF NOT EXISTS pg_trgm;
-- 启用所需 PostgreSQL 扩展。
CREATE EXTENSION IF NOT EXISTS ltree;

-- 用户表：账户身份、认证信息、全局角色及个人偏好。
CREATE TABLE users (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email           TEXT NOT NULL UNIQUE,
    username        TEXT NOT NULL UNIQUE,
    display_name    TEXT NOT NULL,
    password_hash   TEXT,
    avatar_url      TEXT,
    global_role     TEXT NOT NULL DEFAULT 'member'
                    CHECK (global_role IN ('admin', 'member', 'viewer')),
    preferences     JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 知识空间表：个人/团队空间及其可见性与设置。
CREATE TABLE spaces (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug            TEXT NOT NULL UNIQUE,
    name            TEXT NOT NULL,
    description     TEXT,
    space_type      TEXT NOT NULL CHECK (space_type IN ('personal', 'team')),
    default_view    TEXT NOT NULL DEFAULT 'tech_doc'
                    CHECK (default_view IN ('rfc', 'tech_doc', 'faq', 'blog', 'roadmap')),
    visibility      TEXT NOT NULL DEFAULT 'private'
                    CHECK (visibility IN ('private', 'internal', 'link', 'public')),
    owner_id        UUID NOT NULL REFERENCES users(id),
    settings        JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 索引 idx_spaces_owner。
CREATE INDEX idx_spaces_owner ON spaces(owner_id);

-- 空间成员表：用户在团队空间中的角色。
CREATE TABLE space_members (
    space_id        UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role            TEXT NOT NULL DEFAULT 'editor'
                    CHECK (role IN ('admin', 'editor', 'viewer')),
    joined_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (space_id, user_id)
);
-- 索引 idx_space_members_user。
CREATE INDEX idx_space_members_user ON space_members(user_id);

-- 分享链接表：空间或文档外链、密码与有效期。
CREATE TABLE share_links (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    token           TEXT NOT NULL UNIQUE,
    target_type     TEXT NOT NULL CHECK (target_type IN ('space', 'document', 'roadmap')),
    target_id       UUID NOT NULL,
    created_by      UUID NOT NULL REFERENCES users(id),
    password_hash   TEXT,
    allow_ai_qa     BOOLEAN NOT NULL DEFAULT false,
    expires_at      TIMESTAMPTZ,
    revoked_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 索引 idx_share_links_target。
CREATE INDEX idx_share_links_target ON share_links(target_type, target_id);

-- API 令牌表：个人访问令牌哈希、权限范围与过期时间。
CREATE TABLE api_tokens (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    token_prefix    TEXT NOT NULL,
    token_hash      TEXT NOT NULL UNIQUE,
    scopes          TEXT[] NOT NULL DEFAULT ARRAY['read'],
    allowed_spaces  UUID[],
    last_used_at    TIMESTAMPTZ,
    expires_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 索引 idx_api_tokens_user。
CREATE INDEX idx_api_tokens_user ON api_tokens(user_id);

-- 文档树表：文件夹与文档节点、正文、状态与可见性。
CREATE TABLE documents (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    space_id          UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    parent_id         UUID REFERENCES documents(id) ON DELETE SET NULL,
    tree_path         LTREE NOT NULL,
    sort_order        INTEGER NOT NULL DEFAULT 0,
    is_folder         BOOLEAN NOT NULL DEFAULT false,
    slug              TEXT NOT NULL,
    title             TEXT NOT NULL,
    doc_type          TEXT NOT NULL DEFAULT 'tech_doc'
                      CHECK (doc_type IN ('rfc', 'tech_doc', 'faq', 'blog')),
    content_md        TEXT NOT NULL DEFAULT '',
    summary           TEXT,
    frontmatter       JSONB NOT NULL DEFAULT '{}'::jsonb,
    tags              TEXT[] NOT NULL DEFAULT '{}',
    status            TEXT NOT NULL DEFAULT 'draft'
                      CHECK (status IN ('draft', 'in_review', 'approved', 'published', 'deprecated')),
    visibility        TEXT CHECK (visibility IN ('private', 'internal', 'link', 'public')),
    owner_id          UUID NOT NULL REFERENCES users(id),
    review_cycle_days INTEGER,
    last_verified_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    next_review_at    TIMESTAMPTZ,
    exclude_from_ai   BOOLEAN NOT NULL DEFAULT false,
    index_status      TEXT NOT NULL DEFAULT 'pending'
                      CHECK (index_status IN ('pending', 'indexing', 'ready', 'failed', 'excluded')),
    index_error       TEXT,
    content_hash      TEXT,
    secret_scan_state TEXT NOT NULL DEFAULT 'unchecked'
                      CHECK (secret_scan_state IN ('unchecked', 'clean', 'warning', 'bypassed')),
    source_type       TEXT NOT NULL DEFAULT 'manual'
                      CHECK (source_type IN ('manual', 'git', 'url', 'import', 'checkin')),
    source_meta       JSONB NOT NULL DEFAULT '{}'::jsonb,
    published_at      TIMESTAMPTZ,
    created_by        UUID NOT NULL REFERENCES users(id),
    updated_by        UUID NOT NULL REFERENCES users(id),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);

-- 索引 idx_docs_space_slug_active。
CREATE UNIQUE INDEX idx_docs_space_slug_active ON documents(space_id, slug) WHERE deleted_at IS NULL;
-- 索引 idx_docs_space_tree。
CREATE INDEX idx_docs_space_tree     ON documents USING GIST (tree_path);
-- 索引 idx_docs_frontmatter。
CREATE INDEX idx_docs_frontmatter    ON documents USING GIN (frontmatter jsonb_path_ops);
-- 索引 idx_docs_tags。
CREATE INDEX idx_docs_tags           ON documents USING GIN (tags);
-- 索引 idx_docs_freshness。
CREATE INDEX idx_docs_freshness      ON documents(next_review_at) WHERE deleted_at IS NULL AND next_review_at IS NOT NULL;
-- 索引 idx_docs_blog_feed。
CREATE INDEX idx_docs_blog_feed      ON documents(space_id, published_at DESC) WHERE doc_type = 'blog' AND status = 'published';
-- 索引 idx_docs_space_parent。
CREATE INDEX idx_docs_space_parent   ON documents(space_id, parent_id, sort_order);

-- backup_records 表。
CREATE TABLE backup_records (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    backup_type         TEXT NOT NULL CHECK (backup_type IN ('full', 'space', 'pre_restore_snapshot')),
    scope_space_id      UUID REFERENCES spaces(id) ON DELETE SET NULL,
    trigger_mode        TEXT NOT NULL CHECK (trigger_mode IN ('manual', 'scheduled', 'restore_import')),
    status              TEXT NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'running', 'ready', 'failed')),
    include_vectors     BOOLEAN NOT NULL DEFAULT false,
    is_encrypted        BOOLEAN NOT NULL DEFAULT false,
    schema_version      INTEGER NOT NULL,
    storage_target      TEXT NOT NULL DEFAULT 'local',
    storage_key         TEXT,
    size_bytes          BIGINT NOT NULL DEFAULT 0,
    sha256_checksum     TEXT,
    stats               JSONB NOT NULL DEFAULT '{}'::jsonb,
    error_message       TEXT,
    created_by          UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at        TIMESTAMPTZ
);
-- 索引 idx_backups_created。
CREATE INDEX idx_backups_created ON backup_records(created_at DESC);
