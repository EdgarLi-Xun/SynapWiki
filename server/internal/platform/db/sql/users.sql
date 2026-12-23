-- name: CountUsers :one
SELECT COUNT(*)::bigint FROM users;

-- name: CreateUser :one
INSERT INTO users (email, username, display_name, password_hash, global_role, preferences)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserByLogin :one
SELECT * FROM users
WHERE username = $1 OR email = $1
LIMIT 1;

-- name: UpdateUserPreferences :one
UPDATE users
SET preferences = $2, updated_at = now()
WHERE id = $1
RETURNING *;
