-- +goose Up
-- 迁移说明：初始化核心扩展与基础业务表（用户、空间、成员、分享链接、API 令牌、文档树、备份记录）

-- 启用 pgcrypto 扩展，提供 gen_random_uuid() 等加密与 UUID 生成函数
CREATE EXTENSION IF NOT EXISTS pgcrypto;
-- 启用 vector（pgvector）扩展，支持向量列与相似度索引
CREATE EXTENSION IF NOT EXISTS vector;
-- 启用 pg_trgm 扩展，支持基于三元组的模糊检索与 GIN 索引
CREATE EXTENSION IF NOT EXISTS pg_trgm;
-- 启用 ltree 扩展，支持层级树路径存储与 GIST 索引
CREATE EXTENSION IF NOT EXISTS ltree;

-- 用户表：保存账户身份、认证信息、全局角色及个人偏好设置
CREATE TABLE users (
    -- 用户主键 UUID，默认随机生成
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 用户邮箱，全局唯一
    email           TEXT NOT NULL UNIQUE,
    -- 用户登录名/句柄，全局唯一
    username        TEXT NOT NULL UNIQUE,
    -- 用户显示名称
    display_name    TEXT NOT NULL,
    -- 密码哈希值；使用外部认证方式时可为空
    password_hash   TEXT,
    -- 用户头像 URL，可为空
    avatar_url      TEXT,
    -- 全局角色：admin（管理员）、member（普通成员）、viewer（只读访客），默认 member
    global_role     TEXT NOT NULL DEFAULT 'member'
                    -- 约束全局角色仅允许 admin、member、viewer
                    CHECK (global_role IN ('admin', 'member', 'viewer')),
    -- 用户个人偏好设置 JSONB 对象，默认空对象
    preferences     JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 用户记录创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 用户记录最后更新时间
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 知识空间表：支持个人空间与团队空间及默认视图、可见性配置
CREATE TABLE spaces (
    -- 空间主键 UUID，默认随机生成
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 空间 URL 标识，全局唯一
    slug            TEXT NOT NULL UNIQUE,
    -- 空间名称
    name            TEXT NOT NULL,
    -- 空间简介描述，可为空
    description     TEXT,
    -- 空间类型：personal（个人空间）、team（团队空间）
    space_type      TEXT NOT NULL CHECK (space_type IN ('personal', 'team')),
    -- 空间默认视图类型：rfc、tech_doc、faq、blog、roadmap，默认 tech_doc
    default_view    TEXT NOT NULL DEFAULT 'tech_doc'
                    -- 约束默认视图枚举值
                    CHECK (default_view IN ('rfc', 'tech_doc', 'faq', 'blog', 'roadmap')),
    -- 空间可见性：private、internal、link、public，默认 private
    visibility      TEXT NOT NULL DEFAULT 'private'
                    -- 约束空间可见性枚举值
                    CHECK (visibility IN ('private', 'internal', 'link', 'public')),
    -- 空间所有者用户 ID，外键关联 users.id
    owner_id        UUID NOT NULL REFERENCES users(id),
    -- 空间扩展配置 JSONB 对象，默认空对象
    settings        JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 空间创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 空间最后更新时间
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 按所有者查询空间的索引
CREATE INDEX idx_spaces_owner ON spaces(owner_id);

-- 空间成员表：维护用户与空间的多对多归属及空间级角色
CREATE TABLE space_members (
    -- 所属空间 ID，空间删除时级联删除成员记录
    space_id        UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    -- 成员用户 ID，用户删除时级联删除成员记录
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- 空间内角色：admin（管理员）、editor（编辑者）、viewer（只读查看），默认 editor
    role            TEXT NOT NULL DEFAULT 'editor'
                    -- 约束空间角色枚举值
                    CHECK (role IN ('admin', 'editor', 'viewer')),
    -- 加入空间时间
    joined_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 联合主键：保证同一用户在同一空间内仅一条成员记录
    PRIMARY KEY (space_id, user_id)
);
-- 按用户反查所加入空间的索引
CREATE INDEX idx_space_members_user ON space_members(user_id);

-- 分享链接表：管理空间、文档或路线图的外部分享令牌及访问控制
CREATE TABLE share_links (
    -- 分享记录主键 UUID
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 分享访问令牌，全局唯一
    token           TEXT NOT NULL UNIQUE,
    -- 分享目标类型：space（空间）、document（文档）、roadmap（路线图）
    target_type     TEXT NOT NULL CHECK (target_type IN ('space', 'document', 'roadmap')),
    -- 分享目标记录 ID
    target_id       UUID NOT NULL,
    -- 创建该分享链接的用户 ID，外键关联 users.id
    created_by      UUID NOT NULL REFERENCES users(id),
    -- 访问口令哈希；无需口令保护时为空
    password_hash   TEXT,
    -- 是否允许通过该分享链接使用 AI 问答，默认 false
    allow_ai_qa     BOOLEAN NOT NULL DEFAULT false,
    -- 分享链接过期时间；为空表示永不过期
    expires_at      TIMESTAMPTZ,
    -- 分享链接吊销时间；为空表示未吊销
    revoked_at      TIMESTAMPTZ,
    -- 分享链接创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 按目标类型与目标 ID 查询关联分享链接的复合索引
CREATE INDEX idx_share_links_target ON share_links(target_type, target_id);

-- API 访问令牌表：保存个人程序化访问凭证的哈希、权限范围与空间白名单
CREATE TABLE api_tokens (
    -- 令牌记录主键 UUID
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 令牌所属用户 ID，用户删除时级联删除令牌
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- 令牌备注名称
    name            TEXT NOT NULL,
    -- 令牌明文前缀（用于界面展示与识别，不含完整密钥）
    token_prefix    TEXT NOT NULL,
    -- 令牌哈希值，全局唯一
    token_hash      TEXT NOT NULL UNIQUE,
    -- 授权范围数组，默认仅授予 read
    scopes          TEXT[] NOT NULL DEFAULT ARRAY['read'],
    -- 允许访问的空间 ID 白名单；为空表示不按此字段额外限制
    allowed_spaces  UUID[],
    -- 最近一次使用时间，可为空
    last_used_at    TIMESTAMPTZ,
    -- 令牌过期时间；为空表示永不过期
    expires_at      TIMESTAMPTZ,
    -- 令牌创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 按所属用户查询 API 令牌列表的索引
CREATE INDEX idx_api_tokens_user ON api_tokens(user_id);

-- 文档主表：承载目录与正文节点、树形路径、治理/鲜活度状态、AI 索引及来源元数据
CREATE TABLE documents (
    -- 文档主键 UUID
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属空间 ID，空间删除时级联删除文档
    space_id          UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    -- 父级文档/文件夹 ID；顶级节点为空，父节点删除时置空
    parent_id         UUID REFERENCES documents(id) ON DELETE SET NULL,
    -- ltree 层级树路径，用于高效祖先/子树查询
    tree_path         LTREE NOT NULL,
    -- 同级节点排序权重，默认 0
    sort_order        INTEGER NOT NULL DEFAULT 0,
    -- 是否为文件夹节点，默认 false
    is_folder         BOOLEAN NOT NULL DEFAULT false,

    -- 空间内 URL 标识 slug
    slug              TEXT NOT NULL,
    -- 文档标题
    title             TEXT NOT NULL,
    -- 文档类型：rfc、tech_doc、faq、blog，默认 tech_doc
    doc_type          TEXT NOT NULL DEFAULT 'tech_doc'
                      -- 约束文档类型枚举值
                      CHECK (doc_type IN ('rfc', 'tech_doc', 'faq', 'blog')),
    -- 文档 Markdown 正文内容，默认空串
    content_md        TEXT NOT NULL DEFAULT '',
    -- 文档摘要，可为空
    summary           TEXT,
    -- 文档前置元数据 Frontmatter（JSONB），默认空对象
    frontmatter       JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 文档标签数组，默认空数组
    tags              TEXT[] NOT NULL DEFAULT '{}',

    -- 文档生命周期状态：draft、in_review、approved、published、deprecated，默认 draft
    status            TEXT NOT NULL DEFAULT 'draft'
                      -- 约束文档状态枚举值
                      CHECK (status IN ('draft', 'in_review', 'approved', 'published', 'deprecated')),
    -- 文档级可见性覆盖：private、internal、link、public；为空表示继承空间默认可见性
    visibility        TEXT CHECK (visibility IN ('private', 'internal', 'link', 'public')),

    -- 文档负责人用户 ID，外键关联 users.id
    owner_id          UUID NOT NULL REFERENCES users(id),
    -- 周期性复审间隔天数，可为空
    review_cycle_days INTEGER,
    -- 最近一次确认内容准确的时间，默认当前时间
    last_verified_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 下一次计划复审时间，可为空
    next_review_at    TIMESTAMPTZ,

    -- 是否从 AI 检索与索引中排除，默认 false
    exclude_from_ai   BOOLEAN NOT NULL DEFAULT false,
    -- AI 索引构建状态：pending、indexing、ready、failed、excluded，默认 pending
    index_status      TEXT NOT NULL DEFAULT 'pending'
                      -- 约束索引状态枚举值
                      CHECK (index_status IN ('pending', 'indexing', 'ready', 'failed', 'excluded')),
    -- 索引失败时的错误信息，可为空
    index_error       TEXT,
    -- 文档内容哈希（用于变更检测与增量索引），可为空
    content_hash      TEXT,
    -- 敏感信息扫描状态：unchecked、clean、warning、bypassed，默认 unchecked
    secret_scan_state TEXT NOT NULL DEFAULT 'unchecked'
                      -- 约束敏感信息扫描状态枚举值
                      CHECK (secret_scan_state IN ('unchecked', 'clean', 'warning', 'bypassed')),

    -- 文档来源类型：manual、git、url、import、checkin，默认 manual
    source_type       TEXT NOT NULL DEFAULT 'manual'
                      -- 约束文档来源类型枚举值
                      CHECK (source_type IN ('manual', 'git', 'url', 'import', 'checkin')),
    -- 文档来源附加元数据 JSONB 对象，默认空对象
    source_meta       JSONB NOT NULL DEFAULT '{}'::jsonb,

    -- 文档发布时间；未发布时为空
    published_at      TIMESTAMPTZ,
    -- 创建者用户 ID，外键关联 users.id
    created_by        UUID NOT NULL REFERENCES users(id),
    -- 最后修改者用户 ID，外键关联 users.id
    updated_by        UUID NOT NULL REFERENCES users(id),
    -- 文档创建时间
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 文档最后更新时间
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 软删除时间；为空表示存活文档
    deleted_at        TIMESTAMPTZ,
    -- 联合唯一约束：同一空间下 slug 唯一（后续迁移 00005 调整为部分唯一索引）
    UNIQUE (space_id, slug)
);

-- tree_path 字段的 GIST 索引，加速树形层级查询
CREATE INDEX idx_docs_space_tree     ON documents USING GIST (tree_path);
-- frontmatter 字段的 jsonb_path_ops GIN 索引，加速 JSON 包含查询
CREATE INDEX idx_docs_frontmatter    ON documents USING GIN (frontmatter jsonb_path_ops);
-- tags 数组字段的 GIN 索引，加速按标签过滤
CREATE INDEX idx_docs_tags           ON documents USING GIN (tags);
-- 针对存活且设置了复审时间的文档创建的鲜活度扫描部分索引
CREATE INDEX idx_docs_freshness      ON documents(next_review_at) WHERE deleted_at IS NULL AND next_review_at IS NOT NULL;
-- 针对已发布博客文章创建的按空间与发布时间倒序的部分索引
CREATE INDEX idx_docs_blog_feed      ON documents(space_id, published_at DESC) WHERE doc_type = 'blog' AND status = 'published';
-- 按空间、父节点及排序权重列出目录树的复合索引
CREATE INDEX idx_docs_space_parent   ON documents(space_id, parent_id, sort_order);

-- 备份记录表：追踪全量、单空间或恢复前快照备份的任务状态、校验和与统计信息
CREATE TABLE backup_records (
    -- 备份记录主键 UUID
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 备份类型：full（全量）、space（单空间）、pre_restore_snapshot（恢复前快照）
    backup_type         TEXT NOT NULL CHECK (backup_type IN ('full', 'space', 'pre_restore_snapshot')),
    -- 单空间备份时的目标空间 ID；全量备份为空，空间删除时置空
    scope_space_id      UUID REFERENCES spaces(id) ON DELETE SET NULL,
    -- 触发方式：manual（手动）、scheduled（定时）、restore_import（恢复导入）
    trigger_mode        TEXT NOT NULL CHECK (trigger_mode IN ('manual', 'scheduled', 'restore_import')),
    -- 备份任务状态：pending、running、ready、failed，默认 pending
    status              TEXT NOT NULL DEFAULT 'pending'
                        -- 约束备份状态枚举值
                        CHECK (status IN ('pending', 'running', 'ready', 'failed')),
    -- 备份是否包含向量数据，默认 false
    include_vectors     BOOLEAN NOT NULL DEFAULT false,
    -- 备份文件是否加密，默认 false
    is_encrypted        BOOLEAN NOT NULL DEFAULT false,
    -- 生成备份时的数据库迁移版本号
    schema_version      INTEGER NOT NULL,
    -- 存储目标类型，默认 local
    storage_target      TEXT NOT NULL DEFAULT 'local',
    -- 备份文件存储键/路径，生成前可为空
    storage_key         TEXT,
    -- 备份文件大小（字节），默认 0
    size_bytes          BIGINT NOT NULL DEFAULT 0,
    -- 备份文件 SHA-256 校验和，可为空
    sha256_checksum     TEXT,
    -- 备份内容统计信息 JSONB 对象，默认空对象
    stats               JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 备份失败错误信息，可为空
    error_message       TEXT,
    -- 发起备份的用户 ID；系统任务可为空，用户删除时置空
    created_by          UUID REFERENCES users(id) ON DELETE SET NULL,
    -- 备份任务创建时间
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 备份任务完成时间，未完成时为空
    completed_at        TIMESTAMPTZ
);
-- 按创建时间倒序分页查看备份记录的索引
CREATE INDEX idx_backups_created ON backup_records(created_at DESC);

-- +goose Down
-- 回滚：按外键依赖逆序删除所有基础表
DROP TABLE IF EXISTS backup_records;
DROP TABLE IF EXISTS documents;
DROP TABLE IF EXISTS api_tokens;
DROP TABLE IF EXISTS share_links;
DROP TABLE IF EXISTS space_members;
DROP TABLE IF EXISTS spaces;
DROP TABLE IF EXISTS users;
-- 回滚：卸载本迁移启用的 PostgreSQL 扩展
DROP EXTENSION IF EXISTS ltree;
DROP EXTENSION IF EXISTS pg_trgm;
DROP EXTENSION IF EXISTS vector;
DROP EXTENSION IF EXISTS pgcrypto;
