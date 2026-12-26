-- +goose Up
-- 迁移说明：创建 v0.5 协作与安全治理相关 9 张业务表及检索索引
-- 域二/三/五剩余 9 张表（v0.5 协作与安全治理）

-- 文档修订历史表：保存每次变更的版本快照与变更说明
CREATE TABLE document_revisions (
    -- 修订版本主键 UUID
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属文档 ID，文档删除时级联删除历史版本
    document_id     UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    -- 文档内递增版本号
    version_no      INTEGER NOT NULL,
    -- 该版本快照的文档标题
    title           TEXT NOT NULL,
    -- 该版本快照的 Markdown 正文
    content_md      TEXT NOT NULL,
    -- 该版本快照的 Frontmatter 元数据，默认空 JSON 对象
    frontmatter     JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 版本变更说明，可为空
    change_note     TEXT,
    -- 提交该版本的用户 ID，外键关联 users.id
    created_by      UUID NOT NULL REFERENCES users(id),
    -- 修订版本创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 联合唯一约束：保证同一文档内版本号唯一
    UNIQUE (document_id, version_no)
);

-- 文档双链关系表：记录文档间的引用指向与锚点文本
CREATE TABLE document_links (
    -- 源文档 ID，源文档删除时级联清理链接
    source_doc_id   UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    -- 目标文档 ID，目标文档删除时级联清理链接
    target_doc_id   UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    -- 引用处的锚点文本，可为空
    anchor_text     TEXT,
    -- 联合主键：避免同一对源/目标文档重复建边
    PRIMARY KEY (source_doc_id, target_doc_id)
);
-- 按目标文档反查入链/反向链接的索引
CREATE INDEX idx_doc_links_target ON document_links(target_doc_id);

-- 文档评论表：支持行内引用批注、嵌套回复、@提及与解决状态
CREATE TABLE document_comments (
    -- 评论主键 UUID
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属文档 ID，文档删除时级联删除评论
    document_id       UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    -- 父评论 ID（用于线程回复）；顶层评论为空，父评论删除时级联删除子回复
    parent_comment_id UUID REFERENCES document_comments(id) ON DELETE CASCADE,
    -- 评论作者用户 ID，外键关联 users.id
    author_id         UUID NOT NULL REFERENCES users(id),
    -- 批注所引用的原文片段，可为空
    quote_text        TEXT,
    -- 批注锚点位置元数据 JSONB，可为空
    anchor_meta       JSONB,
    -- 评论 Markdown 正文
    body_md           TEXT NOT NULL,
    -- 被 @提及的用户 ID 数组，默认空数组
    mentioned_users   UUID[] NOT NULL DEFAULT '{}',
    -- 标记已解决的操作人用户 ID，未解决时为空
    resolved_by       UUID REFERENCES users(id),
    -- 标记已解决的时间，未解决时为空
    resolved_at       TIMESTAMPTZ,
    -- 评论创建时间
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 文档模板表：存储全局或空间级的可复用文档模板
CREATE TABLE document_templates (
    -- 模板主键 UUID
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属空间 ID；为空表示跨空间模板，空间删除时级联删除
    space_id        UUID REFERENCES spaces(id) ON DELETE CASCADE,
    -- 模板所有者用户 ID，外键关联 users.id
    owner_id        UUID NOT NULL REFERENCES users(id),
    -- 模板名称
    name            TEXT NOT NULL,
    -- 模板对应的文档类型
    doc_type        TEXT NOT NULL,
    -- 模板 Markdown 内容
    content_md      TEXT NOT NULL,
    -- 模板默认 Frontmatter 元数据，默认空 JSON 对象
    frontmatter     JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 模板创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 个人收件箱/灵感速记表：记录临时笔记、附件、OCR 文本及归档去向
CREATE TABLE inbox_items (
    -- 条目主键 UUID
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属用户 ID，用户删除时级联删除收件箱条目
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- 条目 Markdown 内容
    content_md      TEXT NOT NULL,
    -- 标签数组，默认空数组
    tags            TEXT[] NOT NULL DEFAULT '{}',
    -- 附加文件元数据 JSONB 数组，默认空数组
    attachments     JSONB NOT NULL DEFAULT '[]'::jsonb,
    -- 从图片/附件提取的 OCR 文本，可为空
    ocr_text        TEXT,
    -- 归档转存后的文档 ID；文档删除时置空
    archived_doc_id UUID REFERENCES documents(id) ON DELETE SET NULL,
    -- 归档时间；未归档时为空
    archived_at     TIMESTAMPTZ,
    -- 条目创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 按用户与创建时间倒序浏览收件箱的复合索引
CREATE INDEX idx_inbox_user_time ON inbox_items(user_id, created_at DESC);

-- 代码与命令片段表：存储支持变量占位符的常用命令模板及复用次数
CREATE TABLE code_snippets (
    -- 片段主键 UUID
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属空间 ID，空间删除时级联删除片段
    space_id         UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    -- 片段所有者用户 ID，外键关联 users.id
    owner_id         UUID NOT NULL REFERENCES users(id),
    -- 片段标题
    title            TEXT NOT NULL,
    -- 片段用途说明，可为空
    description      TEXT,
    -- 语言标识，默认 bash
    language         TEXT NOT NULL DEFAULT 'bash',
    -- 分类标签，可为空
    category         TEXT,
    -- 命令或代码模板正文
    command_template TEXT NOT NULL,
    -- 模板变量定义 JSONB 数组，默认空数组
    variables_schema JSONB NOT NULL DEFAULT '[]'::jsonb,
    -- 片段标签数组，默认空数组
    tags             TEXT[] NOT NULL DEFAULT '{}',
    -- 累计使用/复制次数，默认 0
    use_count        INTEGER NOT NULL DEFAULT 0,
    -- 片段创建时间
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 片段最后更新时间
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 基于 command_template 的三元组 GIN 索引，支持命令模糊检索
CREATE INDEX idx_snippets_trgm ON code_snippets USING GIN (command_template gin_trgm_ops);

-- 媒体资源表：管理图片/文件等资产的存储键与文本提取状态
CREATE TABLE media_assets (
    -- 媒体资产主键 UUID
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属空间 ID，可为空；空间删除时置空以保留记录
    space_id        UUID REFERENCES spaces(id) ON DELETE SET NULL,
    -- 上传者用户 ID，外键关联 users.id
    uploader_id     UUID NOT NULL REFERENCES users(id),
    -- 存储唯一键，全局唯一
    storage_key     TEXT NOT NULL UNIQUE,
    -- 资源 MIME 类型
    mime_type       TEXT NOT NULL,
    -- 资源大小（字节）
    size_bytes      BIGINT NOT NULL,
    -- 提取出的文本内容（如 OCR 结果），可为空
    extracted_text  TEXT,
    -- 文本提取状态：skipped、pending、ready、failed，默认 skipped
    extract_status  TEXT NOT NULL DEFAULT 'skipped'
                    -- 约束文本提取状态枚举值
                    CHECK (extract_status IN ('skipped', 'pending', 'ready', 'failed')),
    -- 媒体资源创建时间
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Git 仓库同步配置表：维护与 GitHub/GitLab/Gitea 仓库的拉取/双向同步及认证信息
CREATE TABLE git_sync_repos (
    -- 同步仓库配置主键 UUID
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 绑定的空间 ID，空间删除时级联删除配置
    space_id               UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    -- Git 平台类型：github、gitlab、gitea
    provider               TEXT NOT NULL CHECK (provider IN ('github', 'gitlab', 'gitea')),
    -- 远程仓库地址 URL
    repo_url               TEXT NOT NULL,
    -- 同步目标分支，默认 main
    branch                 TEXT NOT NULL DEFAULT 'main',
    -- 仓库内文档子目录路径，默认根目录 '/'
    docs_subpath           TEXT NOT NULL DEFAULT '/',
    -- 加密后的仓库访问令牌字节数据；公开仓库可为空
    auth_token_encrypted   BYTEA,
    -- Webhook 密钥哈希（后续迁移 00012 补充加密密文列）
    webhook_secret_hash    TEXT,
    -- 同步模式：pull_only（仅拉取）、bidirectional（双向同步），默认 pull_only
    sync_mode              TEXT NOT NULL DEFAULT 'pull_only' CHECK (sync_mode IN ('pull_only', 'bidirectional')),
    -- 最近一次成功同步的提交 SHA，可为空
    last_commit_sha        TEXT,
    -- 最近一次同步完成时间，可为空
    last_synced_at         TIMESTAMPTZ,
    -- 当前同步状态标识，默认 idle
    sync_status            TEXT NOT NULL DEFAULT 'idle',
    -- 配置创建者用户 ID，外键关联 users.id
    created_by             UUID NOT NULL REFERENCES users(id)
);

-- 文档需求工单表：收集来自用户或无答案 QA 的待补文档请求及认领/投票状态
CREATE TABLE doc_requests (
    -- 需求记录主键 UUID
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属空间 ID，空间删除时级联删除需求
    space_id             UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    -- 需求标题
    title                TEXT NOT NULL,
    -- 需求详细描述，可为空
    description          TEXT,
    -- 来源 AI 问答消息 ID（若由无答案问答触发）；消息删除时置空
    source_qa_message_id UUID REFERENCES qa_messages(id) ON DELETE SET NULL,
    -- 需求发起人用户 ID，外键关联 users.id
    requester_id         UUID NOT NULL REFERENCES users(id),
    -- 认领/指派负责人用户 ID，可为空
    assignee_id          UUID REFERENCES users(id),
    -- 需求状态：open、claimed、resolved、closed，默认 open
    status               TEXT NOT NULL DEFAULT 'open'
                         -- 约束需求状态枚举值
                         CHECK (status IN ('open', 'claimed', 'resolved', 'closed')),
    -- 附议/投票用户 ID 数组，默认空数组
    upvote_user_ids      UUID[] NOT NULL DEFAULT '{}',
    -- 用于满足该需求的落地文档 ID；文档删除时置空
    resolved_doc_id      UUID REFERENCES documents(id) ON DELETE SET NULL,
    -- 需求创建时间
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 需求最后更新时间
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
-- 回滚：按依赖逆序删除本迁移创建的全部 9 张表
DROP TABLE IF EXISTS doc_requests;
DROP TABLE IF EXISTS git_sync_repos;
DROP TABLE IF EXISTS media_assets;
DROP TABLE IF EXISTS code_snippets;
DROP TABLE IF EXISTS inbox_items;
DROP TABLE IF EXISTS document_templates;
DROP TABLE IF EXISTS document_comments;
DROP TABLE IF EXISTS document_links;
DROP TABLE IF EXISTS document_revisions;
