-- sqlc 查询文件：documents 相关读写语句。

-- 列出空间内未删除文档，按树路径、排序与标题排列。
-- name: ListSpaceDocuments :many
SELECT id, space_id, parent_id, tree_path, sort_order, is_folder, slug, title, doc_type, status, visibility, owner_id, updated_at
FROM documents
WHERE space_id = $1 AND deleted_at IS NULL
ORDER BY tree_path, sort_order, title;

-- 按文档 ID 查询未删除文档。
-- name: GetDocumentByID :one
SELECT * FROM documents
WHERE id = $1 AND deleted_at IS NULL;

-- 检查空间内是否已存在相同 slug 的未删除文档。
-- name: DocumentSlugExists :one
SELECT EXISTS(
    SELECT 1 FROM documents
    WHERE space_id = $1 AND slug = $2 AND deleted_at IS NULL
);

-- 创建文档或文件夹节点并返回完整记录。
-- name: CreateDocument :one
INSERT INTO documents (
    id, space_id, parent_id, tree_path, sort_order, is_folder, slug, title, doc_type,
    content_md, frontmatter, tags, status, visibility, owner_id, created_by, updated_by
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
RETURNING *;

-- 更新文档标题、正文、标签等可编辑字段。
-- name: UpdateDocumentContent :one
UPDATE documents
SET title = $2,
    content_md = $3,
    frontmatter = $4,
    tags = $5,
    visibility = $6,
    updated_by = $7,
    updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;

-- 移动文档到新的父节点并更新排序。
-- name: MoveDocument :exec
UPDATE documents
SET parent_id = $2,
    tree_path = $3,
    sort_order = $4,
    updated_by = $5,
    updated_at = now()
WHERE id = $1 AND deleted_at IS NULL;

-- 列出指定树路径下的全部子孙节点。
-- name: ListDocumentDescendants :many
SELECT id, tree_path FROM documents
WHERE space_id = $1 AND tree_path <@ $2::ltree AND id <> $3 AND deleted_at IS NULL;

-- 更新文档树路径。
-- name: UpdateDocumentPath :exec
UPDATE documents
SET tree_path = $2, updated_at = now()
WHERE id = $1;

-- 软删除指定树路径下的文档子树。
-- name: SoftDeleteDocumentTree :exec
UPDATE documents AS d
SET deleted_at = now(), updated_by = sqlc.arg(updated_by), updated_at = now()
WHERE d.deleted_at IS NULL
  AND d.space_id = sqlc.arg(space_id)
  AND d.tree_path <@ sqlc.arg(tree_path)::ltree;

-- 将文档标记为已发布并记录发布时间。
-- name: PublishDocument :one
UPDATE documents
SET status = 'published',
    published_at = now(),
    content_hash = $2,
    updated_by = $3,
    updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;
