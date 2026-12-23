-- name: CreateSpace :one
INSERT INTO spaces (slug, name, description, space_type, default_view, visibility, owner_id, settings)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: GetSpaceByID :one
SELECT * FROM spaces WHERE id = $1;

-- name: GetSpaceBySlug :one
SELECT * FROM spaces WHERE slug = $1;

-- name: GetPersonalSpaceByOwner :one
SELECT * FROM spaces
WHERE owner_id = $1 AND space_type = 'personal'
LIMIT 1;

-- name: ListVisibleSpaces :many
SELECT s.*
FROM spaces s
WHERE
    (s.space_type = 'personal' AND s.owner_id = sqlc.arg(user_id))
    OR (
        s.space_type = 'team' AND (
            sqlc.arg(is_admin)::boolean
            OR s.owner_id = sqlc.arg(user_id)
            OR s.visibility IN ('internal', 'public')
            OR EXISTS (
                SELECT 1 FROM space_members m
                WHERE m.space_id = s.id AND m.user_id = sqlc.arg(user_id)
            )
        )
    )
ORDER BY s.space_type, s.name;

-- name: UpdateSpace :one
UPDATE spaces
SET name = $2,
    description = $3,
    default_view = $4,
    visibility = $5,
    settings = $6,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: GetSpaceMember :one
SELECT * FROM space_members
WHERE space_id = $1 AND user_id = $2;

-- name: ListSpaceMembers :many
SELECT m.space_id, m.user_id, m.role, m.joined_at, u.username, u.display_name, u.email
FROM space_members m
JOIN users u ON u.id = m.user_id
WHERE m.space_id = $1
ORDER BY m.joined_at;

-- name: AddSpaceMember :one
INSERT INTO space_members (space_id, user_id, role)
VALUES ($1, $2, $3)
RETURNING *;

-- name: RemoveSpaceMember :exec
DELETE FROM space_members
WHERE space_id = $1 AND user_id = $2;
