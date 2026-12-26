-- sqlc 查询文件：invites 相关读写语句。

-- 创建用户邀请并返回完整记录。
-- name: CreateInvite :one
INSERT INTO user_invites (token_hash, token_prefix, role, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- 按令牌哈希查询邀请。
-- name: GetInviteByHash :one
SELECT * FROM user_invites WHERE token_hash = $1;

-- 将邀请标记为已消费。
-- name: ConsumeInvite :one
UPDATE user_invites
SET consumed_at = now(), consumed_by = $2
WHERE id = $1 AND consumed_at IS NULL AND expires_at > now()
RETURNING *;
