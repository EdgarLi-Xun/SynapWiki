-- +goose Up
-- 迁移说明：创建 v0.1 核心 AI 模型、文档切片与向量索引、RAG 问答、学习路线图、打卡及邀请表

-- AI 模型配置表：存储对话、向量化、重排、多模态视觉模型的连接与加密密钥信息
CREATE TABLE ai_models (
    -- 模型配置主键 UUID
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 模型显示名称
    name              TEXT NOT NULL,
    -- 模型类型：chat、embedding、rerank、vlm（后续迁移 00006 升级为多类型数组）
    model_type        TEXT NOT NULL CHECK (model_type IN ('chat', 'embedding', 'rerank', 'vlm')),
    -- 模型服务提供方标识
    provider          TEXT NOT NULL,
    -- 模型 API 基础地址 URL
    base_url          TEXT NOT NULL,
    -- 上游模型标识名
    model_identifier  TEXT NOT NULL,
    -- 加密后的 API 密钥字节数据；本地免密模型可为空
    api_key_encrypted BYTEA,
    -- 向量输出维度（仅 embedding 模型使用），可为空
    embedding_dim     INTEGER,
    -- 是否为本地部署模型，默认 false
    is_local          BOOLEAN NOT NULL DEFAULT false,
    -- 是否为该类型的默认模型，默认 false（后续迁移 00006 移除）
    is_default        BOOLEAN NOT NULL DEFAULT false,
    -- 模型额外配置参数 JSONB 对象，默认空对象
    extra_config      JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 配置创建时间
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 文档切片表：冗余权限与文档状态以加速混合检索（全文 + 三元组 + 向量）时的权限过滤
CREATE TABLE document_chunks (
    -- 切片主键 UUID
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属文档 ID，文档删除时级联清理切片
    document_id        UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    -- 冗余所属空间 ID
    space_id           UUID NOT NULL,
    -- 冗余所属空间类型
    space_type         TEXT NOT NULL,
    -- 冗余文档所有者用户 ID
    doc_owner_id       UUID NOT NULL,
    -- 冗余文档最终有效可见性
    effective_vis      TEXT NOT NULL,
    -- 冗余文档类型
    doc_type           TEXT NOT NULL,
    -- 冗余文档状态
    doc_status         TEXT NOT NULL,
    -- 冗余文档下次复审时间，可为空
    doc_next_review_at TIMESTAMPTZ,
    -- 切片在原文档中的顺序序号（从 0 开始）
    chunk_index        INTEGER NOT NULL,
    -- 切片所属标题层级路径，默认空串
    heading_path       TEXT NOT NULL DEFAULT '',
    -- 切片文本内容
    content            TEXT NOT NULL,
    -- 切片内容类别：text、code、table、ocr_image、inbox，默认 text
    chunk_kind         TEXT NOT NULL DEFAULT 'text'
                       -- 约束切片类别枚举值
                       CHECK (chunk_kind IN ('text', 'code', 'table', 'ocr_image', 'inbox')),
    -- 代码块语言标识（chunk_kind='code' 时使用），可为空
    code_lang          TEXT,
    -- 切片估算 Token 数量，默认 0
    token_count        INTEGER NOT NULL DEFAULT 0,
    -- 存储型生成列：将 heading_path（权重 A）与 content（权重 B）合成 simple 配置的全文检索向量
    search_tsv         TSVECTOR GENERATED ALWAYS AS (
                           setweight(to_tsvector('simple', coalesce(heading_path, '')), 'A') ||
                           setweight(to_tsvector('simple', coalesce(content, '')), 'B')
                       ) STORED,
    -- 生成该切片向量的 embedding 模型 ID，外键关联 ai_models.id
    embedding_model_id UUID NOT NULL REFERENCES ai_models(id),
    -- 实际向量维度（用于匹配对应的部分 HNSW 索引）
    embedding_dim      INTEGER NOT NULL,
    -- 文档切片向量数据（未限定维度以兼容多模型）
    embedding          VECTOR,
    -- 切片记录创建时间
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 按文档查询与清理切片的索引
CREATE INDEX idx_chunks_doc       ON document_chunks(document_id);
-- 按空间、有效可见性及所有者执行检索前权限过滤的复合索引
CREATE INDEX idx_chunks_perm      ON document_chunks(space_id, effective_vis, doc_owner_id);
-- 基于 search_tsv 的全文检索 GIN 索引
CREATE INDEX idx_chunks_fts       ON document_chunks USING GIN (search_tsv);
-- 基于 content 的三元组 GIN 索引，加速代码片段或模糊子串匹配
CREATE INDEX idx_chunks_code_trgm ON document_chunks USING GIN (content gin_trgm_ops);

-- 1024 维向量的 halfvec 余弦相似度 HNSW 部分索引（m=16, ef_construction=64）
CREATE INDEX idx_chunks_vec_1024 ON document_chunks
    USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_dim = 1024;

-- 1536 维向量的 halfvec 余弦相似度 HNSW 部分索引（m=16, ef_construction=64）
CREATE INDEX idx_chunks_vec_1536 ON document_chunks
    USING hnsw ((embedding::halfvec(1536)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_dim = 1536;

-- 768 维向量的 halfvec 余弦相似度 HNSW 部分索引（m=16, ef_construction=64）
CREATE INDEX idx_chunks_vec_768 ON document_chunks
    USING hnsw ((embedding::halfvec(768)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_dim = 768;

-- AI 问答会话表：记录会话归属、检索范围过滤条件及回答模式
CREATE TABLE qa_conversations (
    -- 会话主键 UUID
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 发起会话的用户 ID；用户删除时置空以保留匿名历史
    user_id         UUID REFERENCES users(id) ON DELETE SET NULL,
    -- 会话标题，可为空
    title           TEXT,
    -- 问答检索范围过滤条件 JSONB 对象，默认空对象
    scope_filter    JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 问答模式：standard（标准）、deep_synthesis（深度综合），默认 standard
    mode            TEXT NOT NULL DEFAULT 'standard' CHECK (mode IN ('standard', 'deep_synthesis')),
    -- 会话创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- AI 问答消息表：存储用户提问与助手回答、引用溯源、RAG 调试轨迹、反馈与 Token 指标
CREATE TABLE qa_messages (
    -- 消息主键 UUID
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属会话 ID，会话删除时级联删除消息
    conversation_id     UUID NOT NULL REFERENCES qa_conversations(id) ON DELETE CASCADE,
    -- 消息角色：user（用户）、assistant（助手）
    role                TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
    -- 消息 Markdown 正文
    content_md          TEXT NOT NULL,
    -- 引用来源切片列表 JSONB 数组，默认空数组
    citations           JSONB NOT NULL DEFAULT '[]'::jsonb,
    -- RAG 检索与重排调试追踪信息 JSONB，可为空
    rag_debug_trace     JSONB,
    -- 是否判定为知识库无答案/拒答，默认 false
    is_no_answer        BOOLEAN NOT NULL DEFAULT false,
    -- 用户反馈：up（赞）、down（踩），未反馈时为空
    feedback            TEXT CHECK (feedback IN ('up', 'down')),
    -- 用户反馈补充说明，可为空
    feedback_note       TEXT,
    -- 生成回答所用的模型 ID，外键关联 ai_models.id，可为空
    model_id            UUID REFERENCES ai_models(id),
    -- 输入提示词 Token 数，默认 0
    prompt_tokens       INTEGER DEFAULT 0,
    -- 补全输出 Token 数，默认 0
    completion_tokens   INTEGER DEFAULT 0,
    -- 首字响应耗时（毫秒），可为空
    ttft_ms             INTEGER,
    -- 消息创建时间
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 针对无答案或被点踩消息创建的部分索引，便于排查知识库盲区
CREATE INDEX idx_qa_no_answer ON qa_messages(is_no_answer, created_at DESC) WHERE is_no_answer = true OR feedback = 'down';

-- 学习路线图表：管理路线图归属、可见性、默认视图及 Fork 血缘
CREATE TABLE roadmaps (
    -- 路线图主键 UUID
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属空间 ID，空间删除时级联删除路线图
    space_id        UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    -- 路线图所有者用户 ID，外键关联 users.id
    owner_id        UUID NOT NULL REFERENCES users(id),
    -- 路线图标题
    title           TEXT NOT NULL,
    -- 路线图描述，可为空
    description     TEXT,
    -- 路线图可见性覆盖：private、internal、link、public；为空表示继承空间
    visibility      TEXT CHECK (visibility IN ('private', 'internal', 'link', 'public')),
    -- 默认展示视图：list（列表）、timeline（时间线）、graph（图谱），默认 list
    default_view    TEXT NOT NULL DEFAULT 'list' CHECK (default_view IN ('list', 'timeline', 'graph')),
    -- 若从其他路线图复制而来，记录源路线图 ID；源删除时置空
    forked_from_id  UUID REFERENCES roadmaps(id) ON DELETE SET NULL,
    -- 是否对团队共享，默认 false
    is_team_shared  BOOLEAN NOT NULL DEFAULT false,
    -- 路线图创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 路线图最后更新时间
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 学习路线图阶段表：按顺序组织路线图下的学习阶段
CREATE TABLE roadmap_stages (
    -- 阶段主键 UUID
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属路线图 ID，路线图删除时级联删除阶段
    roadmap_id      UUID NOT NULL REFERENCES roadmaps(id) ON DELETE CASCADE,
    -- 阶段标题
    title           TEXT NOT NULL,
    -- 阶段描述，可为空
    description     TEXT,
    -- 阶段排序权重，默认 0
    sort_order      INTEGER NOT NULL DEFAULT 0,
    -- 阶段预计学习耗时（小时，最多 4 位整数 + 1 位小数），可为空
    estimated_hours NUMERIC(5,1)
);

-- 学习路线图节点表：定义学习知识点、前置依赖、关联文档、外部资源及拓扑坐标
CREATE TABLE roadmap_nodes (
    -- 节点主键 UUID
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属路线图 ID，路线图删除时级联删除节点
    roadmap_id         UUID NOT NULL REFERENCES roadmaps(id) ON DELETE CASCADE,
    -- 所属阶段 ID；阶段删除时置空以保留节点
    stage_id           UUID REFERENCES roadmap_stages(id) ON DELETE SET NULL,
    -- 节点标题
    title              TEXT NOT NULL,
    -- 节点学习目标 Markdown 描述，可为空
    goal_md            TEXT,
    -- 节点难度/类型：required（必修）、advanced（进阶）、project（实战）、source_code（源码），默认 required
    difficulty         TEXT NOT NULL DEFAULT 'required'
                       -- 约束节点难度枚举值
                       CHECK (difficulty IN ('required', 'advanced', 'project', 'source_code')),
    -- 节点预计耗时（小时），可为空
    estimated_hours    NUMERIC(5,1),
    -- 节点排序权重，默认 0
    sort_order         INTEGER NOT NULL DEFAULT 0,
    -- 前置依赖节点 ID 数组，默认空数组
    prerequisite_ids   UUID[] NOT NULL DEFAULT '{}',
    -- 关联的知识库文档 ID 数组，默认空数组
    linked_doc_ids     UUID[] NOT NULL DEFAULT '{}',
    -- 外部学习资源列表 JSONB 数组，默认空数组
    external_resources JSONB NOT NULL DEFAULT '[]'::jsonb,
    -- 图谱视图下的节点坐标信息 JSONB，可为空
    graph_pos          JSONB
);

-- 用户节点学习进度表：记录每个用户在路线图各节点上的掌握状态、耗时及下次复习时间
CREATE TABLE user_node_progress (
    -- 用户 ID，用户删除时级联删除进度
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- 所属路线图 ID，路线图删除时级联删除进度
    roadmap_id      UUID NOT NULL REFERENCES roadmaps(id) ON DELETE CASCADE,
    -- 目标节点 ID，节点删除时级联删除进度
    node_id         UUID NOT NULL REFERENCES roadmap_nodes(id) ON DELETE CASCADE,
    -- 学习状态：todo（未开始）、learning（学习中）、mastered（已掌握）、review（待复习），默认 todo
    status          TEXT NOT NULL DEFAULT 'todo'
                    -- 约束学习状态枚举值
                    CHECK (status IN ('todo', 'learning', 'mastered', 'review')),
    -- 累计学习时长（分钟），默认 0
    spent_minutes   INTEGER NOT NULL DEFAULT 0,
    -- 下次计划复习时间，可为空
    next_review_at  TIMESTAMPTZ,
    -- 进度最后更新时间
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 联合主键：保证每个用户在每个节点上仅有一条进度记录
    PRIMARY KEY (user_id, node_id)
);
-- 按路线图与用户汇总节点学习进度的复合索引
CREATE INDEX idx_progress_roadmap ON user_node_progress(roadmap_id, user_id);

-- 学习打卡记录表：保存每日学习时长、产出链接、心得反思、晋升文档及来源渠道
CREATE TABLE learning_checkins (
    -- 打卡记录主键 UUID
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 打卡用户 ID，用户删除时级联删除打卡记录
    user_id          UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- 关联路线图 ID，路线图删除时置空
    roadmap_id       UUID REFERENCES roadmaps(id) ON DELETE SET NULL,
    -- 关联节点 ID，节点删除时置空
    node_id          UUID REFERENCES roadmap_nodes(id) ON DELETE SET NULL,
    -- 打卡日期，默认当前日期
    checkin_date     DATE NOT NULL DEFAULT CURRENT_DATE,
    -- 本次学习时长（分钟），默认 0
    duration_minutes INTEGER NOT NULL DEFAULT 0,
    -- 学习产出物链接列表 JSONB 数组，默认空数组
    artifact_urls    JSONB NOT NULL DEFAULT '[]'::jsonb,
    -- 学习心得与反思 Markdown 内容，默认空串
    reflection_md    TEXT NOT NULL DEFAULT '',
    -- 沉淀/晋升为知识库文档后的目标文档 ID；文档删除时置空
    promoted_doc_id  UUID REFERENCES documents(id) ON DELETE SET NULL,
    -- 是否为补卡记录，默认 false
    is_makeup        BOOLEAN NOT NULL DEFAULT false,
    -- 打卡来源渠道：web、pwa、cli、mcp，默认 web（后续迁移 00012 新增 bot）
    source_channel   TEXT NOT NULL DEFAULT 'web' CHECK (source_channel IN ('web', 'pwa', 'cli', 'mcp')),
    -- 打卡记录创建时间
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 按用户与打卡日期倒序绘制学习热力图的复合索引
CREATE INDEX idx_checkins_heatmap ON learning_checkins(user_id, checkin_date DESC);

-- 用户注册邀请表：保存一次性邀请令牌哈希、预设角色及使用状态
CREATE TABLE user_invites (
    -- 邀请记录主键 UUID
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 邀请令牌哈希，全局唯一
    token_hash   TEXT NOT NULL UNIQUE,
    -- 邀请令牌明文前缀（用于管理列表展示识别）
    token_prefix TEXT NOT NULL,
    -- 被邀请人注册后的角色：member 或 viewer
    role         TEXT NOT NULL CHECK (role IN ('member', 'viewer')),
    -- 创建该邀请的管理员/用户 ID，外键关联 users.id
    created_by   UUID NOT NULL REFERENCES users(id),
    -- 邀请过期时间
    expires_at   TIMESTAMPTZ NOT NULL,
    -- 邀请核销时间；为空表示未使用
    consumed_at  TIMESTAMPTZ,
    -- 核销该邀请的新注册用户 ID，可为空
    consumed_by  UUID REFERENCES users(id),
    -- 邀请创建时间
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 针对尚未核销的邀请按过期时间创建的部分索引
CREATE INDEX idx_user_invites_expires ON user_invites(expires_at) WHERE consumed_at IS NULL;

-- +goose Down
-- 回滚：按外键依赖逆序删除本迁移创建的全部表
DROP TABLE IF EXISTS user_invites;
DROP TABLE IF EXISTS learning_checkins;
DROP TABLE IF EXISTS user_node_progress;
DROP TABLE IF EXISTS roadmap_nodes;
DROP TABLE IF EXISTS roadmap_stages;
DROP TABLE IF EXISTS roadmaps;
DROP TABLE IF EXISTS qa_messages;
DROP TABLE IF EXISTS qa_conversations;
DROP TABLE IF EXISTS document_chunks;
DROP TABLE IF EXISTS ai_models;
