-- sqlc schema 快照：v0.1 核心 AI、RAG、路线图与邀请相关表。

-- AI 模型配置表：多能力类型、连接信息与加密密钥。
CREATE TABLE ai_models (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name              TEXT NOT NULL,
    model_types       TEXT[] NOT NULL DEFAULT '{}'::text[]
                      CHECK (cardinality(model_types) > 0 AND model_types <@ ARRAY['chat', 'embedding', 'rerank', 'vlm']::text[]),
    default_for       TEXT[] NOT NULL DEFAULT '{}'::text[],
    provider          TEXT NOT NULL,
    base_url          TEXT NOT NULL,
    model_identifier  TEXT NOT NULL,
    api_key_encrypted BYTEA,
    embedding_dim     INTEGER,
    is_local          BOOLEAN NOT NULL DEFAULT false,
    extra_config      JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (default_for <@ model_types)
);
-- 索引 idx_ai_models_model_types。
CREATE INDEX idx_ai_models_model_types ON ai_models USING GIN (model_types);

-- 文档切片表：RAG 分块文本与向量。
CREATE TABLE document_chunks (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id        UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    space_id           UUID NOT NULL,
    space_type         TEXT NOT NULL,
    doc_owner_id       UUID NOT NULL,
    effective_vis      TEXT NOT NULL,
    doc_type           TEXT NOT NULL,
    doc_status         TEXT NOT NULL,
    doc_next_review_at TIMESTAMPTZ,
    chunk_index        INTEGER NOT NULL,
    heading_path       TEXT NOT NULL DEFAULT '',
    content            TEXT NOT NULL,
    chunk_kind         TEXT NOT NULL DEFAULT 'text'
                       CHECK (chunk_kind IN ('text', 'code', 'table', 'ocr_image', 'inbox')),
    code_lang          TEXT,
    token_count        INTEGER NOT NULL DEFAULT 0,
    search_tsv         TSVECTOR GENERATED ALWAYS AS (
                           setweight(to_tsvector('simple', coalesce(heading_path, '')), 'A') ||
                           setweight(to_tsvector('simple', coalesce(content, '')), 'B')
                       ) STORED,
    embedding_model_id UUID NOT NULL REFERENCES ai_models(id),
    embedding_dim      INTEGER NOT NULL,
    embedding          VECTOR,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 索引 idx_chunks_doc。
CREATE INDEX idx_chunks_doc       ON document_chunks(document_id);
-- 索引 idx_chunks_perm。
CREATE INDEX idx_chunks_perm      ON document_chunks(space_id, effective_vis, doc_owner_id);
-- 索引 idx_chunks_fts。
CREATE INDEX idx_chunks_fts       ON document_chunks USING GIN (search_tsv);
-- 索引 idx_chunks_code_trgm。
CREATE INDEX idx_chunks_code_trgm ON document_chunks USING GIN (content gin_trgm_ops);

-- 索引 idx_chunks_vec_1024。
CREATE INDEX idx_chunks_vec_1024 ON document_chunks
    USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_dim = 1024;

-- 索引 idx_chunks_vec_1536。
CREATE INDEX idx_chunks_vec_1536 ON document_chunks
    USING hnsw ((embedding::halfvec(1536)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_dim = 1536;

-- 索引 idx_chunks_vec_768。
CREATE INDEX idx_chunks_vec_768 ON document_chunks
    USING hnsw ((embedding::halfvec(768)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_dim = 768;

-- 问答会话表。
CREATE TABLE qa_conversations (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID REFERENCES users(id) ON DELETE SET NULL,
    title           TEXT,
    scope_filter    JSONB NOT NULL DEFAULT '{}'::jsonb,
    mode            TEXT NOT NULL DEFAULT 'standard' CHECK (mode IN ('standard', 'deep_synthesis')),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 问答消息表。
CREATE TABLE qa_messages (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id     UUID NOT NULL REFERENCES qa_conversations(id) ON DELETE CASCADE,
    role                TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
    content_md          TEXT NOT NULL,
    citations           JSONB NOT NULL DEFAULT '[]'::jsonb,
    rag_debug_trace     JSONB,
    is_no_answer        BOOLEAN NOT NULL DEFAULT false,
    feedback            TEXT CHECK (feedback IN ('up', 'down')),
    feedback_note       TEXT,
    model_id            UUID REFERENCES ai_models(id),
    prompt_tokens       INTEGER DEFAULT 0,
    completion_tokens   INTEGER DEFAULT 0,
    ttft_ms             INTEGER,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 索引 idx_qa_no_answer。
CREATE INDEX idx_qa_no_answer ON qa_messages(is_no_answer, created_at DESC) WHERE is_no_answer = true OR feedback = 'down';

-- 学习路线图表。
CREATE TABLE roadmaps (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    space_id        UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    owner_id        UUID NOT NULL REFERENCES users(id),
    title           TEXT NOT NULL,
    description     TEXT,
    visibility      TEXT CHECK (visibility IN ('private', 'internal', 'link', 'public')),
    default_view    TEXT NOT NULL DEFAULT 'list' CHECK (default_view IN ('list', 'timeline', 'graph')),
    forked_from_id  UUID REFERENCES roadmaps(id) ON DELETE SET NULL,
    is_team_shared  BOOLEAN NOT NULL DEFAULT false,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 路线图阶段表。
CREATE TABLE roadmap_stages (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    roadmap_id      UUID NOT NULL REFERENCES roadmaps(id) ON DELETE CASCADE,
    title           TEXT NOT NULL,
    description     TEXT,
    sort_order      INTEGER NOT NULL DEFAULT 0,
    estimated_hours NUMERIC(5,1)
);

-- 路线图节点表。
CREATE TABLE roadmap_nodes (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    roadmap_id         UUID NOT NULL REFERENCES roadmaps(id) ON DELETE CASCADE,
    stage_id           UUID REFERENCES roadmap_stages(id) ON DELETE SET NULL,
    title              TEXT NOT NULL,
    goal_md            TEXT,
    difficulty         TEXT NOT NULL DEFAULT 'required'
                       CHECK (difficulty IN ('required', 'advanced', 'project', 'source_code')),
    estimated_hours    NUMERIC(5,1),
    sort_order         INTEGER NOT NULL DEFAULT 0,
    prerequisite_ids   UUID[] NOT NULL DEFAULT '{}',
    linked_doc_ids     UUID[] NOT NULL DEFAULT '{}',
    external_resources JSONB NOT NULL DEFAULT '[]'::jsonb,
    graph_pos          JSONB
);

-- user_node_progress 表。
CREATE TABLE user_node_progress (
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    roadmap_id      UUID NOT NULL REFERENCES roadmaps(id) ON DELETE CASCADE,
    node_id         UUID NOT NULL REFERENCES roadmap_nodes(id) ON DELETE CASCADE,
    status          TEXT NOT NULL DEFAULT 'todo'
                    CHECK (status IN ('todo', 'learning', 'mastered', 'review')),
    spent_minutes   INTEGER NOT NULL DEFAULT 0,
    next_review_at  TIMESTAMPTZ,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, node_id)
);
-- 索引 idx_progress_roadmap。
CREATE INDEX idx_progress_roadmap ON user_node_progress(roadmap_id, user_id);

-- learning_checkins 表。
CREATE TABLE learning_checkins (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    roadmap_id       UUID REFERENCES roadmaps(id) ON DELETE SET NULL,
    node_id          UUID REFERENCES roadmap_nodes(id) ON DELETE SET NULL,
    checkin_date     DATE NOT NULL DEFAULT CURRENT_DATE,
    duration_minutes INTEGER NOT NULL DEFAULT 0,
    artifact_urls    JSONB NOT NULL DEFAULT '[]'::jsonb,
    reflection_md    TEXT NOT NULL DEFAULT '',
    promoted_doc_id  UUID REFERENCES documents(id) ON DELETE SET NULL,
    is_makeup        BOOLEAN NOT NULL DEFAULT false,
    source_channel   TEXT NOT NULL DEFAULT 'web' CHECK (source_channel IN ('web', 'pwa', 'cli', 'mcp')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 索引 idx_checkins_heatmap。
CREATE INDEX idx_checkins_heatmap ON learning_checkins(user_id, checkin_date DESC);

-- 用户邀请表。
CREATE TABLE user_invites (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash   TEXT NOT NULL UNIQUE,
    token_prefix TEXT NOT NULL,
    role         TEXT NOT NULL CHECK (role IN ('member', 'viewer')),
    created_by   UUID NOT NULL REFERENCES users(id),
    expires_at   TIMESTAMPTZ NOT NULL,
    consumed_at  TIMESTAMPTZ,
    consumed_by  UUID REFERENCES users(id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 索引 idx_user_invites_expires。
CREATE INDEX idx_user_invites_expires ON user_invites(expires_at) WHERE consumed_at IS NULL;
