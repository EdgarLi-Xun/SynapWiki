-- +goose Up
-- 迁移说明：将 ai_models 表从单模型类型/单默认标识升级为支持多类型数组与按类型默认配置
-- 新增多类型数组列 model_types 与默认类型数组列 default_for
ALTER TABLE ai_models
    -- 模型支持的用途类型列表（可同时包含 chat、embedding、rerank、vlm）
    ADD COLUMN IF NOT EXISTS model_types TEXT[] NOT NULL DEFAULT '{}'::text[],
    -- 该模型被设为默认项的用途类型列表（必须为 model_types 的子集）
    ADD COLUMN IF NOT EXISTS default_for TEXT[] NOT NULL DEFAULT '{}'::text[];

-- 将既有单值字段 model_type 与 is_default 回填至新的数组字段（仅处理尚未迁移的行）
UPDATE ai_models
SET model_types = ARRAY[model_type],
    default_for = CASE WHEN is_default THEN ARRAY[model_type] ELSE '{}'::text[] END
WHERE cardinality(model_types) = 0;

-- 删除旧的单值 model_type 检查约束
ALTER TABLE ai_models
    DROP CONSTRAINT IF EXISTS ai_models_model_type_check;

-- 新增多类型与默认类型数组的合法性检查约束
ALTER TABLE ai_models
    -- 约束 model_types 非空且所有元素均在允许的模型类型集合内
    ADD CONSTRAINT ai_models_model_types_check
        CHECK (cardinality(model_types) > 0 AND model_types <@ ARRAY['chat', 'embedding', 'rerank', 'vlm']::text[]),
    -- 约束 default_for 必须是 model_types 的子集
    ADD CONSTRAINT ai_models_default_for_check
        CHECK (default_for <@ model_types);

-- 为 model_types 数组创建 GIN 索引，加速按模型类型筛选
CREATE INDEX IF NOT EXISTS idx_ai_models_model_types ON ai_models USING GIN (model_types);

-- 移除已迁移完毕的旧单值列 model_type 与 is_default
ALTER TABLE ai_models
    DROP COLUMN IF EXISTS model_type,
    DROP COLUMN IF EXISTS is_default;

-- +goose Down
-- 回滚：先恢复旧的单值列 model_type（暂允许为空以便回填）与 is_default
ALTER TABLE ai_models
    -- 恢复单模型类型列
    ADD COLUMN IF NOT EXISTS model_type TEXT,
    -- 恢复单默认标志列，默认 false
    ADD COLUMN IF NOT EXISTS is_default BOOLEAN NOT NULL DEFAULT false;

-- 回滚前提：多类型模型仅保留 model_types 首项及其对应默认状态，其余类型会丢失。
-- 从 model_types 首项与 default_for 回填旧字段，空数组兜底为 chat 与 false
UPDATE ai_models
SET model_type = COALESCE(model_types[1], 'chat'),
    is_default = COALESCE(model_types[1] = ANY(default_for), false);

-- 恢复 model_type 非空约束及单值枚举检查约束
ALTER TABLE ai_models
    -- 将 model_type 设为非空
    ALTER COLUMN model_type SET NOT NULL,
    -- 约束 model_type 仅允许 chat、embedding、rerank、vlm
    ADD CONSTRAINT ai_models_model_type_check
        CHECK (model_type IN ('chat', 'embedding', 'rerank', 'vlm'));

-- 删除 model_types 的 GIN 索引
DROP INDEX IF EXISTS idx_ai_models_model_types;

-- 删除新约束并移除多类型相关列
ALTER TABLE ai_models
    DROP CONSTRAINT IF EXISTS ai_models_default_for_check,
    DROP CONSTRAINT IF EXISTS ai_models_model_types_check,
    DROP COLUMN IF EXISTS default_for,
    DROP COLUMN IF EXISTS model_types;
