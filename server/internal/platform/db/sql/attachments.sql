-- sqlc 查询文件：attachments 相关读写语句。

-- 创建附件记录并返回完整行。
-- name: CreateAttachment :one
INSERT INTO attachments (space_id, document_id, filename, content_type, size_bytes, storage_key, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- 按附件 ID 查询附件。
-- name: GetAttachmentByID :one
SELECT * FROM attachments WHERE id = $1;

-- 按文档列出附件，最新上传在前。
-- name: ListAttachmentsByDocument :many
SELECT * FROM attachments
WHERE document_id = $1
ORDER BY created_at DESC;

-- 按附件 ID 删除记录并返回被删行，便于随后清理磁盘文件。
-- name: DeleteAttachment :one
DELETE FROM attachments WHERE id = $1
RETURNING *;
