-- +goose Up
-- 迁移说明：创建系统审计日志表及其多维度查询索引

-- 审计日志表：记录用户或系统的关键操作、目标资源、执行结果及请求上下文
CREATE TABLE IF NOT EXISTS audit_logs (
    -- 审计日志主键 UUID
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 操作者用户 ID；用户删除时置空以保留历史审计记录
    actor_id      UUID REFERENCES users(id) ON DELETE SET NULL,
    -- 操作者名称快照，默认空串
    actor_name    TEXT NOT NULL DEFAULT '',
    -- 操作者角色快照，默认空串
    actor_role    TEXT NOT NULL DEFAULT '',
    -- 具体操作动作标识
    action        TEXT NOT NULL,
    -- 操作分类标识
    category      TEXT NOT NULL,
    -- 被操作资源类型，默认空串
    resource_type TEXT NOT NULL DEFAULT '',
    -- 被操作资源 ID（文本格式，兼容多种标识类型），默认空串
    resource_id   TEXT NOT NULL DEFAULT '',
    -- 被操作资源名称快照，默认空串
    resource_name TEXT NOT NULL DEFAULT '',
    -- 执行结果：success（成功）、failure（失败）、denied（拒绝），默认 success
    outcome       TEXT NOT NULL DEFAULT 'success'
                  -- 约束执行结果仅允许 success、failure、denied
                  CHECK (outcome IN ('success', 'failure', 'denied')),
    -- 请求来源 IP 地址，默认空串
    ip_address    TEXT NOT NULL DEFAULT '',
    -- 请求 User-Agent 字符串，默认空串
    user_agent    TEXT NOT NULL DEFAULT '',
    -- 请求追踪 ID，默认空串
    request_id    TEXT NOT NULL DEFAULT '',
    -- 审计事件摘要说明，默认空串
    summary       TEXT NOT NULL DEFAULT '',
    -- 审计事件结构化扩展详情，默认空 JSON 对象
    details       JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 审计日志记录时间
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 按时间倒序分页检索审计日志的索引
CREATE INDEX IF NOT EXISTS idx_audit_logs_created_at ON audit_logs(created_at DESC);
-- 按分类、动作与时间倒序筛选审计日志的复合索引
CREATE INDEX IF NOT EXISTS idx_audit_logs_category_action ON audit_logs(category, action, created_at DESC);
-- 按操作者与时间倒序检索审计日志的复合索引
CREATE INDEX IF NOT EXISTS idx_audit_logs_actor ON audit_logs(actor_id, created_at DESC);
-- 按执行结果与时间倒序筛选审计日志的复合索引
CREATE INDEX IF NOT EXISTS idx_audit_logs_outcome ON audit_logs(outcome, created_at DESC);

-- +goose Down
-- 回滚：删除审计日志表（及其附属索引）
DROP TABLE IF EXISTS audit_logs;
