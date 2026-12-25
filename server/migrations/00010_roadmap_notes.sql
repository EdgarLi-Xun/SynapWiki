-- +goose Up
-- 扩展 documents.source_type 支持 roadmap 来源（仅当旧约束存在时替换）。
ALTER TABLE documents DROP CONSTRAINT IF EXISTS documents_source_type_check;
ALTER TABLE documents ADD CONSTRAINT documents_source_type_check
    CHECK (source_type IN ('manual', 'git', 'url', 'import', 'checkin', 'roadmap'));

CREATE TABLE IF NOT EXISTS roadmap_notes (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    roadmap_id   UUID NOT NULL REFERENCES roadmaps(id) ON DELETE CASCADE,
    node_id      UUID REFERENCES roadmap_nodes(id) ON DELETE SET NULL,
    author_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title        TEXT NOT NULL,
    content_md   TEXT NOT NULL DEFAULT '',
    tags         TEXT[] NOT NULL DEFAULT '{}',
    visibility   TEXT NOT NULL DEFAULT 'private'
                 CHECK (visibility IN ('private', 'roadmap')),
    content_hash TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_roadmap_notes_lookup
    ON roadmap_notes(roadmap_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_roadmap_notes_node
    ON roadmap_notes(roadmap_id, node_id, updated_at DESC)
    WHERE node_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS roadmap_note_syncs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    note_id          UUID NOT NULL REFERENCES roadmap_notes(id) ON DELETE CASCADE,
    target_kind      TEXT NOT NULL DEFAULT 'document'
                     CHECK (target_kind IN ('document', 'inbox')),
    document_id      UUID REFERENCES documents(id) ON DELETE CASCADE,
    inbox_item_id    UUID REFERENCES inbox_items(id) ON DELETE CASCADE,
    target_space_id  UUID REFERENCES spaces(id) ON DELETE CASCADE,
    target_doc_type  TEXT CHECK (target_doc_type IN ('rfc', 'tech_doc', 'faq', 'blog')),
    target_parent_id UUID REFERENCES documents(id) ON DELETE SET NULL,
    auto_sync        BOOLEAN NOT NULL DEFAULT false,
    last_synced_hash TEXT NOT NULL DEFAULT '',
    last_synced_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (
        (target_kind = 'document' AND document_id IS NOT NULL AND inbox_item_id IS NULL) OR
        (target_kind = 'inbox' AND inbox_item_id IS NOT NULL AND document_id IS NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_roadmap_note_syncs_doc
    ON roadmap_note_syncs(note_id, document_id) WHERE document_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_roadmap_note_syncs_inbox
    ON roadmap_note_syncs(note_id, inbox_item_id) WHERE inbox_item_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_roadmap_note_syncs_note
    ON roadmap_note_syncs(note_id);

-- +goose Down
DROP TABLE IF EXISTS roadmap_note_syncs;
DROP TABLE IF EXISTS roadmap_notes;
ALTER TABLE documents DROP CONSTRAINT IF EXISTS documents_source_type_check;
ALTER TABLE documents ADD CONSTRAINT documents_source_type_check
    CHECK (source_type IN ('manual', 'git', 'url', 'import', 'checkin'));
