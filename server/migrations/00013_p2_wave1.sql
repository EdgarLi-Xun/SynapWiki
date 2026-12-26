-- +goose Up
-- 迁移说明：P2 第一波特性，新增节点间隔重复复习排期、RAG 效果评测集与 RSS/Atom 订阅抓取去重表

-- 1. 间隔重复复习排期字段（复用既有 user_node_progress.next_review_at）
ALTER TABLE user_node_progress
    -- 复习阶段序号（用于间隔重复调度计算），默认 0
    ADD COLUMN IF NOT EXISTS review_stage INTEGER NOT NULL DEFAULT 0;

-- 按用户与下次复习时间查询待复习节点的部分索引
CREATE INDEX IF NOT EXISTS idx_progress_due_review
    ON user_node_progress(user_id, next_review_at)
    WHERE next_review_at IS NOT NULL;

-- 2. RAG 效果评测集
-- RAG 评测用例表：保存问题、期望命中文档/关键词、拒答预期及最近一次运行结果
CREATE TABLE IF NOT EXISTS rag_eval_cases (
    -- 评测用例主键 UUID
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 关联空间 ID；为空表示全局评测集，空间删除时级联删除
    space_id          UUID REFERENCES spaces(id) ON DELETE CASCADE,
    -- 评测问题文本
    question          TEXT NOT NULL,
    -- 预期应召回的文档 ID 列表，默认空数组
    expected_doc_ids  UUID[] NOT NULL DEFAULT '{}',
    -- 预期回答应包含的关键词列表，默认空数组
    expected_keywords TEXT[] NOT NULL DEFAULT '{}',
    -- 是否预期系统应给出“无答案/拒答”，默认 false
    expect_no_answer  BOOLEAN NOT NULL DEFAULT false,
    -- 最近一次执行评测的时间，可为空
    last_run_at       TIMESTAMPTZ,
    -- 最近一次执行评测的结果详情 JSONB，可为空
    last_result       JSONB,
    -- 创建者用户 ID；用户删除时置空以保留用例
    created_by        UUID REFERENCES users(id) ON DELETE SET NULL,
    -- 评测用例创建时间
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 评测用例最后更新时间
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 按空间与更新时间倒序检索评测用例的复合索引
CREATE INDEX IF NOT EXISTS idx_rag_eval_cases_space ON rag_eval_cases(space_id, updated_at DESC);

-- 3. RSS / Atom 外部订阅同步与去重记录
-- RSS/Atom 订阅源配置表：定义抓取地址、落库目标、轮询周期及运行状态
CREATE TABLE IF NOT EXISTS rss_subscriptions (
    -- 订阅源主键 UUID
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 所属空间 ID，空间删除时级联删除订阅
    space_id              UUID NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    -- 订阅源显示名称
    name                  TEXT NOT NULL,
    -- RSS 或 Atom Feed 地址 URL
    feed_url              TEXT NOT NULL,
    -- 抓取内容落库目标类型：doc_draft（文档草稿）或 inbox（收件箱），默认 doc_draft
    target_kind           TEXT NOT NULL DEFAULT 'doc_draft'
                          -- 约束落库目标类型仅允许 doc_draft 或 inbox
                          CHECK (target_kind IN ('doc_draft', 'inbox')),
    -- 自动轮询间隔分钟数，默认 180 分钟
    poll_interval_minutes INTEGER NOT NULL DEFAULT 180
                          -- 约束轮询间隔不得小于 15 分钟
                          CHECK (poll_interval_minutes >= 15),
    -- 是否启用该订阅源，默认 true
    enabled               BOOLEAN NOT NULL DEFAULT true,
    -- 最近一次轮询时间，可为空
    last_polled_at        TIMESTAMPTZ,
    -- 最近一次轮询错误信息，正常时为空
    last_error            TEXT,
    -- 订阅创建者用户 ID，用户删除时级联删除
    created_by            UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- 订阅创建时间
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 订阅最后更新时间
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- 按空间查询 RSS 订阅源的索引
CREATE INDEX IF NOT EXISTS idx_rss_subscriptions_space ON rss_subscriptions(space_id);

-- RSS 已抓取条目去重表：记录每个订阅源已入库条目的哈希，避免重复导入
CREATE TABLE IF NOT EXISTS rss_ingested_items (
    -- 所属订阅源 ID，订阅源删除时级联清理去重记录
    subscription_id UUID NOT NULL REFERENCES rss_subscriptions(id) ON DELETE CASCADE,
    -- 条目唯一哈希标识，用于去重比对
    item_hash       TEXT NOT NULL,
    -- 条目标题快照，默认空串
    title           TEXT NOT NULL DEFAULT '',
    -- 条目原文链接快照，默认空串
    link            TEXT NOT NULL DEFAULT '',
    -- 条目入库时间
    ingested_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 联合主键：保证同一订阅源下相同 item_hash 仅记录一次
    PRIMARY KEY (subscription_id, item_hash)
);

-- +goose Down
-- 回滚：按依赖倒序删除 RSS 去重表、RSS 订阅表与 RAG 评测集表
DROP TABLE IF EXISTS rss_ingested_items;
DROP TABLE IF EXISTS rss_subscriptions;
DROP TABLE IF EXISTS rag_eval_cases;
-- 回滚：删除待复习节点部分索引并移除 review_stage 列
DROP INDEX IF EXISTS idx_progress_due_review;
ALTER TABLE user_node_progress DROP COLUMN IF EXISTS review_stage;
