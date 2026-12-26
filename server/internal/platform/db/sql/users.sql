-- sqlc 查询文件：users 相关读写语句。

-- 统计用户总数，用于判断系统是否已初始化。
-- name: CountUsers :one
SELECT COUNT(*)::bigint FROM users;

-- 创建用户并返回完整记录。
-- name: CreateUser :one
INSERT INTO users (email, username, display_name, password_hash, global_role, preferences)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- 按用户 ID 查询用户。
-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- 按用户名或邮箱查询登录用户。
-- name: GetUserByLogin :one
SELECT * FROM users
WHERE username = $1 OR email = $1
LIMIT 1;

-- 更新用户偏好 JSON 并刷新更新时间。
-- name: UpdateUserPreferences :one
UPDATE users
SET preferences = $2, updated_at = now()
WHERE id = $1
RETURNING *;
