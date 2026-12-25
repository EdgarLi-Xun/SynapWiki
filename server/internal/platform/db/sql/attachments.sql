-- name: CreateAttachment :one
INSERT INTO attachments (space_id, document_id, filename, content_type, size_bytes, storage_key, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetAttachmentByID :one
SELECT * FROM attachments WHERE id = $1;
