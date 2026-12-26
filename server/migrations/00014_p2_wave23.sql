-- +goose Up
-- 迁移说明：P2 第二/三波特性，新增文档多语言与乐观锁、用户 SSO 绑定、增量备份类型及自定义模型路由表

-- 1. 多语言文档与编辑乐观锁
ALTER TABLE documents
    -- 文档语言区域标识（如 zh-CN），默认 zh-CN
    ADD COLUMN IF NOT EXISTS locale TEXT NOT NULL DEFAULT 'zh-CN',
    -- 多语言翻译组 ID，关联同一文档的不同语言版本，可为空
    ADD COLUMN IF NOT EXISTS translation_group_id UUID,
    -- 文档编辑乐观锁版本号，每次保存递增，默认 1
    ADD COLUMN IF NOT EXISTS edit_version INTEGER NOT NULL DEFAULT 1;

-- 按翻译组 ID 检索未软删除多语言文档版本的部分索引
CREATE INDEX IF NOT EXISTS idx_docs_translation_group
    ON documents(translation_group_id)
    WHERE translation_group_id IS NOT NULL AND deleted_at IS NULL;

-- 2. SSO / OIDC / GitHub / GitLab 单点登录绑定字段
ALTER TABLE users
    -- 外部单点登录提供方标识（如 oidc、github、gitlab），可为空
    ADD COLUMN IF NOT EXISTS sso_provider TEXT,
    -- 外部单点登录平台中的用户唯一主体标识（subject），可为空
    ADD COLUMN IF NOT EXISTS sso_subject TEXT;

-- 保证已绑定的外部 SSO (sso_provider, sso_subject) 身份全局唯一的部分唯一索引
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_sso_identity
    ON users(sso_provider, sso_subject)
    WHERE sso_provider IS NOT NULL AND sso_subject IS NOT NULL;

-- 3. 扩展备份类型支持增量备份（incremental）
-- +goose StatementBegin
-- 动态查找并删除 backup_records 表上涉及 backup_type 的既有 CHECK 约束（兼容自动命名）
DO $$
DECLARE
    -- 存放命中的检查约束名称
    cname TEXT;
BEGIN
    -- 从系统目录检索 backup_records 表中定义含 backup_type 的 CHECK 约束名
    SELECT con.conname INTO cname
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    WHERE rel.relname = 'backup_records'
      AND con.contype = 'c'
      AND pg_get_constraintdef(con.oid) LIKE '%backup_type%';
    -- 若约束存在则通过动态 SQL 删除
    IF cname IS NOT NULL THEN
        EXECUTE format('ALTER TABLE backup_records DROP CONSTRAINT %I', cname);
    END IF;
END $$;
-- +goose StatementEnd

-- 重建 backup_records.backup_type 检查约束，新增 incremental 增量备份类型
ALTER TABLE backup_records
    -- 约束备份类型仅允许 full、space、pre_restore_snapshot、incremental
    ADD CONSTRAINT backup_records_backup_type_check
    CHECK (backup_type IN ('full', 'space', 'pre_restore_snapshot', 'incremental'));

-- 4. 自定义模型路由表（按任务场景与可选空间配置主/备降级模型）
CREATE TABLE IF NOT EXISTS model_routes (
    -- 模型路由规则主键 UUID
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- 任务场景类型：chat、deep_synthesis、assist、ocr、embedding、rerank
    task_type         TEXT NOT NULL CHECK (task_type IN ('chat', 'deep_synthesis', 'assist', 'ocr', 'embedding', 'rerank')),
    -- 生效空间 ID；为空表示全局默认路由，空间删除时级联删除路由
    space_id          UUID REFERENCES spaces(id) ON DELETE CASCADE,
    -- 主选 AI 模型 ID，模型删除时级联删除该路由
    primary_model_id  UUID NOT NULL REFERENCES ai_models(id) ON DELETE CASCADE,
    -- 备用降级 AI 模型 ID，可为空；模型删除时置空
    fallback_model_id UUID REFERENCES ai_models(id) ON DELETE SET NULL,
    -- 路由规则创建时间
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 路由规则最后更新时间
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 唯一索引：将空 space_id 映射为全零 UUID 哨兵值，保证全局及各空间同一任务场景仅有一条路由
CREATE UNIQUE INDEX IF NOT EXISTS idx_model_routes_unique
    ON model_routes(task_type, COALESCE(space_id, '00000000-0000-0000-0000-000000000000'::uuid));

-- +goose Down
-- 回滚：删除模型路由唯一索引与模型路由表
DROP INDEX IF EXISTS idx_model_routes_unique;
DROP TABLE IF EXISTS model_routes;

-- +goose StatementBegin
-- 回滚：动态查找并删除当前 backup_records.backup_type 检查约束
DO $$
DECLARE
    -- 存放命中的检查约束名称
    cname TEXT;
BEGIN
    -- 从系统目录检索 backup_records 表中定义含 backup_type 的 CHECK 约束名
    SELECT con.conname INTO cname
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    WHERE rel.relname = 'backup_records'
      AND con.contype = 'c'
      AND pg_get_constraintdef(con.oid) LIKE '%backup_type%';
    -- 若约束存在则通过动态 SQL 删除
    IF cname IS NOT NULL THEN
        EXECUTE format('ALTER TABLE backup_records DROP CONSTRAINT %I', cname);
    END IF;
END $$;
-- +goose StatementEnd

-- 清理增量备份记录以满足回滚后的 backup_type 检查约束
DELETE FROM backup_records WHERE backup_type = 'incremental';
-- 恢复旧的 backup_type 检查约束（不含 incremental）
ALTER TABLE backup_records
    ADD CONSTRAINT backup_records_backup_type_check
    CHECK (backup_type IN ('full', 'space', 'pre_restore_snapshot'));

-- 回滚：删除 SSO 唯一索引并移除 users 表 SSO 绑定列
DROP INDEX IF EXISTS idx_users_sso_identity;
ALTER TABLE users DROP COLUMN IF EXISTS sso_subject;
ALTER TABLE users DROP COLUMN IF EXISTS sso_provider;

-- 回滚：删除翻译组索引并移除 documents 表乐观锁与多语言列
DROP INDEX IF EXISTS idx_docs_translation_group;
ALTER TABLE documents DROP COLUMN IF EXISTS edit_version;
ALTER TABLE documents DROP COLUMN IF EXISTS translation_group_id;
ALTER TABLE documents DROP COLUMN IF EXISTS locale;
