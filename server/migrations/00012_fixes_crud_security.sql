-- +goose Up
-- 迁移说明：加固 Webhook 验签密钥存储、增加服务端 JWT 失效版本号，并扩展打卡渠道支持 IM 机器人
-- Git 同步 Webhook 密钥密文列（用于 GitHub X-Hub-Signature-256 HMAC-SHA256 验签，兼容既有 webhook_secret_hash）
ALTER TABLE git_sync_repos
    -- 加密后的 Webhook 签名密钥字节数据，可为空
    ADD COLUMN IF NOT EXISTS webhook_secret_encrypted BYTEA;

-- 服务端 JWT 失效版本号（登出 / 改密 / 管理员重置密码时递增，令旧令牌立即失效）
ALTER TABLE users
    -- 用户令牌版本号，默认 0；签发 JWT 时写入，校验时比对
    ADD COLUMN IF NOT EXISTS token_version INTEGER NOT NULL DEFAULT 0;

-- 扩展学习打卡来源渠道以支持 IM 机器人打卡（bot）
-- +goose StatementBegin
-- 动态查找并删除 learning_checkins 表上涉及 source_channel 的既有 CHECK 约束（兼容自动命名）
DO $$
DECLARE
    -- 存放命中的检查约束名称
    cname TEXT;
BEGIN
    -- 从系统目录检索 learning_checkins 表中定义含 source_channel 的 CHECK 约束名
    SELECT con.conname INTO cname
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    WHERE rel.relname = 'learning_checkins'
      AND con.contype = 'c'
      AND pg_get_constraintdef(con.oid) LIKE '%source_channel%';
    -- 若约束存在则通过动态 SQL 安全删除（%I 自动引用标识符）
    IF cname IS NOT NULL THEN
        EXECUTE format('ALTER TABLE learning_checkins DROP CONSTRAINT %I', cname);
    END IF;
END $$;
-- +goose StatementEnd

-- 重建学习打卡来源渠道检查约束，新增 bot 渠道
ALTER TABLE learning_checkins
    -- 约束 source_channel 仅允许 web、pwa、cli、mcp、bot
    ADD CONSTRAINT learning_checkins_source_channel_check
    CHECK (source_channel IN ('web', 'pwa', 'cli', 'mcp', 'bot'));

-- +goose Down
-- +goose StatementBegin
-- 回滚：动态查找并删除当前 learning_checkins.source_channel 检查约束
DO $$
DECLARE
    -- 存放命中的检查约束名称
    cname TEXT;
BEGIN
    -- 从系统目录检索 learning_checkins 表中定义含 source_channel 的 CHECK 约束名
    SELECT con.conname INTO cname
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    WHERE rel.relname = 'learning_checkins'
      AND con.contype = 'c'
      AND pg_get_constraintdef(con.oid) LIKE '%source_channel%';
    -- 若约束存在则通过动态 SQL 删除
    IF cname IS NOT NULL THEN
        EXECUTE format('ALTER TABLE learning_checkins DROP CONSTRAINT %I', cname);
    END IF;
END $$;
-- +goose StatementEnd

-- 将 bot 来源的历史打卡记录降级归并为 web，以满足回滚后的约束
UPDATE learning_checkins SET source_channel = 'web' WHERE source_channel = 'bot';

-- 恢复旧的来源渠道检查约束（仅允许 web、pwa、cli、mcp）
ALTER TABLE learning_checkins
    ADD CONSTRAINT learning_checkins_source_channel_check
    CHECK (source_channel IN ('web', 'pwa', 'cli', 'mcp'));

-- 回滚：移除 JWT 版本号列与 Webhook 密钥密文列
ALTER TABLE users DROP COLUMN IF EXISTS token_version;
ALTER TABLE git_sync_repos DROP COLUMN IF EXISTS webhook_secret_encrypted;
