-- sqlc 查询文件：attachments 相关读写语句。

-- 创建附件记录并返回完整行。
-- name: CreateAttachment :one
INSERT INTO attachments (space_id, document_id, filename, content_type, size_bytes, storage_key, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- 按附件 ID 查询附件。
-- name: GetAttachmentByID :one
SELECT * FROM attachments WHERE id = $1;
