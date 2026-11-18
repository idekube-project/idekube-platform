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
  AND (@role::text = '' OR EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = users.id AND r.role = @role))
  AND (@status::text = '' OR status = @status)
ORDER BY created_at DESC, id
LIMIT @lim OFFSET @off;

-- name: CountUsers :one
SELECT count(*) FROM users
WHERE status <> 'deleting'
  AND (@q::text = '' OR username ILIKE '%' || @q || '%' OR email ILIKE '%' || @q || '%'
       OR display_name ILIKE '%' || @q || '%')
  AND (@role::text = '' OR EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = users.id AND r.role = @role))
  AND (@status::text = '' OR status = @status);

-- name: CreateUser :one
INSERT INTO users (username, email, display_name, password_hash)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: UpdateUser :one
UPDATE users
SET email = $2, display_name = $3, password_hash = $4, status = $5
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

-- name: GrantsOf :many
SELECT r.name, r.builtin, r.permissions
FROM user_roles ur JOIN roles r ON r.name = ur.role
WHERE ur.user_id = $1
ORDER BY r.name;

-- name: RolesOfUsers :many
SELECT user_id, role FROM user_roles WHERE user_id = ANY(@ids::uuid[]) ORDER BY role;

-- name: ClearRoles :exec
DELETE FROM user_roles WHERE user_id = $1;

-- name: AddRoles :exec
INSERT INTO user_roles (user_id, role) SELECT @user_id, unnest(@roles::text[]);

-- name: ListRoles :many
SELECT r.*, (SELECT count(*) FROM user_roles ur WHERE ur.role = r.name) AS holders
FROM roles r
ORDER BY r.builtin DESC, r.name;

-- name: GetRoles :many
SELECT * FROM roles WHERE name = ANY(@names::text[]);

-- name: GetRole :one
SELECT * FROM roles WHERE name = $1;

-- name: CreateRole :one
INSERT INTO roles (name, description, permissions) VALUES ($1, $2, $3)
RETURNING *;

-- name: UpdateRole :one
UPDATE roles SET description = $2, permissions = $3 WHERE name = $1 AND NOT builtin
RETURNING *;

-- name: DeleteRole :exec
DELETE FROM roles WHERE name = $1 AND NOT builtin;

-- name: PersonalTeamsOf :many
SELECT id, personal_user_id::uuid AS user_id FROM teams WHERE personal_user_id = ANY(@ids::uuid[]);
