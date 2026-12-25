-- +goose Up
CREATE TABLE IF NOT EXISTS roadmap_node_quizzes (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    roadmap_id        UUID NOT NULL REFERENCES roadmaps(id) ON DELETE CASCADE,
    node_id           UUID NOT NULL REFERENCES roadmap_nodes(id) ON DELETE CASCADE,
    user_id           UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    content_md        TEXT NOT NULL,
    model_name        TEXT NOT NULL DEFAULT '',
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_node_quizzes_lookup
    ON roadmap_node_quizzes(roadmap_id, node_id, user_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS roadmap_node_quizzes;
