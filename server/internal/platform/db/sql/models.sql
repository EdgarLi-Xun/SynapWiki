-- name: CreateAIModel :one
INSERT INTO ai_models (
    name, model_types, default_for, provider, base_url, model_identifier,
    api_key_encrypted, embedding_dim, is_local, extra_config
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;
