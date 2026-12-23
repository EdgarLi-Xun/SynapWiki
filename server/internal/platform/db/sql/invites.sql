-- name: CreateInvite :one
INSERT INTO user_invites (token_hash, token_prefix, role, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetInviteByHash :one
SELECT * FROM user_invites WHERE token_hash = $1;

-- name: ConsumeInvite :one
UPDATE user_invites
SET consumed_at = now(), consumed_by = $2
WHERE id = $1 AND consumed_at IS NULL AND expires_at > now()
RETURNING *;
