-- +goose Up
ALTER TABLE ai_models
    ADD COLUMN IF NOT EXISTS model_types TEXT[] NOT NULL DEFAULT '{}'::text[],
    ADD COLUMN IF NOT EXISTS default_for TEXT[] NOT NULL DEFAULT '{}'::text[];

UPDATE ai_models
SET model_types = ARRAY[model_type],
    default_for = CASE WHEN is_default THEN ARRAY[model_type] ELSE '{}'::text[] END
WHERE cardinality(model_types) = 0;

ALTER TABLE ai_models
    DROP CONSTRAINT IF EXISTS ai_models_model_type_check;

ALTER TABLE ai_models
    ADD CONSTRAINT ai_models_model_types_check
        CHECK (cardinality(model_types) > 0 AND model_types <@ ARRAY['chat', 'embedding', 'rerank', 'vlm']::text[]),
    ADD CONSTRAINT ai_models_default_for_check
        CHECK (default_for <@ model_types);

CREATE INDEX IF NOT EXISTS idx_ai_models_model_types ON ai_models USING GIN (model_types);

ALTER TABLE ai_models
    DROP COLUMN IF EXISTS model_type,
    DROP COLUMN IF EXISTS is_default;

-- +goose Down
ALTER TABLE ai_models
    ADD COLUMN IF NOT EXISTS model_type TEXT,
    ADD COLUMN IF NOT EXISTS is_default BOOLEAN NOT NULL DEFAULT false;

-- 回滚前提：多类型模型仅保留 model_types 首项及其对应默认状态，其余类型会丢失。
UPDATE ai_models
SET model_type = COALESCE(model_types[1], 'chat'),
    is_default = COALESCE(model_types[1] = ANY(default_for), false);

ALTER TABLE ai_models
    ALTER COLUMN model_type SET NOT NULL,
    ADD CONSTRAINT ai_models_model_type_check
        CHECK (model_type IN ('chat', 'embedding', 'rerank', 'vlm'));

DROP INDEX IF EXISTS idx_ai_models_model_types;

ALTER TABLE ai_models
    DROP CONSTRAINT IF EXISTS ai_models_default_for_check,
    DROP CONSTRAINT IF EXISTS ai_models_model_types_check,
    DROP COLUMN IF EXISTS default_for,
    DROP COLUMN IF EXISTS model_types;
