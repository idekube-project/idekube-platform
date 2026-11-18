-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: LockUser :one
SELECT * FROM users WHERE id = $1 FOR UPDATE;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE lower(username) = lower(@username::text);

-- name: ListUsers :many
SELECT * FROM users
WHERE status <> 'deleting'
  AND (@q::text = '' OR username ILIKE '%' || @q || '%' OR email ILIKE '%' || @q || '%'
       OR display_name ILIKE '%' || @q || '%')
  AND (@role::text = '' OR role = @role)
  AND (@status::text = '' OR status = @status)
ORDER BY created_at DESC, id
LIMIT @lim OFFSET @off;

-- name: CountUsers :one
SELECT count(*) FROM users
WHERE status <> 'deleting'
  AND (@q::text = '' OR username ILIKE '%' || @q || '%' OR email ILIKE '%' || @q || '%'
       OR display_name ILIKE '%' || @q || '%')
  AND (@role::text = '' OR role = @role)
  AND (@status::text = '' OR status = @status);

-- name: CreateUser :one
INSERT INTO users (username, email, display_name, password_hash, role, quota)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: UpdateUser :one
UPDATE users
SET email = $2, display_name = $3, password_hash = $4, role = $5, status = $6, quota = $7
WHERE id = $1
RETURNING *;

-- name: TouchLogin :exec
UPDATE users SET last_login_at = now() WHERE id = $1;

-- name: ListDeletingUsers :many
SELECT id FROM users WHERE status = 'deleting';

-- name: DeleteUser :exec
DELETE FROM users WHERE id = $1;

-- name: GetIdentity :one
SELECT user_id FROM user_identities WHERE provider = $1 AND subject = $2;

-- name: CreateIdentity :exec
INSERT INTO user_identities (provider, subject, user_id) VALUES ($1, $2, $3);
