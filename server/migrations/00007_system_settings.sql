-- +goose Up
-- 迁移说明：创建系统级键值配置表 system_settings

-- 系统配置表：以键名索引存储 JSONB 格式的全局配置项
CREATE TABLE IF NOT EXISTS system_settings (
    -- 配置项唯一键名，作为主键
    key        TEXT PRIMARY KEY,
    -- 配置项内容，JSONB 对象，默认空对象
    value      JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 配置项最后更新时间
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
-- 回滚：删除系统配置表
DROP TABLE IF EXISTS system_settings;
