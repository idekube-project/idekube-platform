-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: LockUser :one
SELECT * FROM users WHERE id = $1 FOR NO KEY UPDATE;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE lower(username) = lower(@username::text);

-- name: ListUsers :many
SELECT * FROM users
WHERE (@status::text = '' AND status <> 'deleting' OR status = @status)
  AND (@q::text = '' OR username ILIKE '%' || @q || '%' OR email ILIKE '%' || @q || '%'
       OR display_name ILIKE '%' || @q || '%')
  AND (@role::text = '' OR EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = users.id AND r.role = @role))
  AND tags @> @tags::text[]
ORDER BY created_at DESC, id
LIMIT @lim OFFSET @off;

-- name: CountUsers :one
SELECT count(*) FROM users
WHERE (@status::text = '' AND status <> 'deleting' OR status = @status)
  AND (@q::text = '' OR username ILIKE '%' || @q || '%' OR email ILIKE '%' || @q || '%'
       OR display_name ILIKE '%' || @q || '%')
  AND (@role::text = '' OR EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = users.id AND r.role = @role))
  AND tags @> @tags::text[];

-- name: Tags :many
-- The tags accounts have, with how many have each.
SELECT tag::text, count(*)::bigint AS accounts
FROM users, unnest(tags) AS tag
WHERE status <> 'deleting'
GROUP BY tag ORDER BY tag;

-- name: LocalByEmail :many
-- The local accounts that use an address, to be sent a link to set a password.
SELECT * FROM users WHERE lower(email) = lower(@email::text) AND source = 'local' AND status = 'active';

-- name: LockIdentity :exec
-- Holds the first sign-ins of one identity back until this one is done.
SELECT pg_advisory_xact_lock(hashtextextended(@provider::text || ':' || @subject::text, 0));

-- name: CreateUser :one
INSERT INTO users (username, email, display_name, password_hash, source)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: UpdateUser :one
UPDATE users
SET email = $2, display_name = $3, password_hash = $4, status = $5, locale = $6, tags = $7, note = $8
WHERE id = $1 AND status <> 'deleting'
RETURNING *;

-- name: MarkUserDeleting :one
UPDATE users
SET status = 'deleting'
WHERE id = $1 AND status <> 'deleting'
RETURNING *;

-- name: SignOut :one
UPDATE users SET credentials_version = credentials_version + 1 WHERE id = $1 RETURNING credentials_version;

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

-- name: LockRole :one
SELECT * FROM roles WHERE name = $1 FOR UPDATE;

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

-- name: CreateAPIToken :one
INSERT INTO api_tokens (user_id, name, token_hash, prefix, scopes, expires_at, delegated_subject, client_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: LiveAPIToken :one
SELECT prefix, scopes FROM api_tokens
WHERE id = $1 AND user_id = $2 AND (expires_at IS NULL OR expires_at > now());

-- name: APITokenOwner :many
-- The account a token is of with the roles it holds, one row per role, or
-- one without a role when it holds none: a request is one round trip.
SELECT t.id AS token_id, t.prefix AS token_prefix, t.scopes AS token_scopes,
       t.expires_at AS token_expires_at, t.last_used_at AS token_used_at,
       t.delegated_subject AS token_delegated_subject, t.client_id AS token_client_id,
       u.id AS user_id, u.username, u.status,
       r.name AS role, r.builtin, r.permissions
FROM api_tokens t JOIN users u ON u.id = t.user_id
     LEFT JOIN user_roles ur ON ur.user_id = u.id LEFT JOIN roles r ON r.name = ur.role
WHERE t.token_hash = $1 AND (t.expires_at IS NULL OR t.expires_at > now())
ORDER BY r.name;

-- name: Bearer :many
-- An account with the roles it holds, as APITokenOwner.
SELECT u.id, u.username, u.status, u.credentials_version, r.name AS role, r.builtin, r.permissions
FROM users u LEFT JOIN user_roles ur ON ur.user_id = u.id LEFT JOIN roles r ON r.name = ur.role
WHERE u.id = $1
ORDER BY r.name;

-- name: TouchAPIToken :exec
UPDATE api_tokens SET last_used_at = now()
WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');

-- name: TouchAPITokens :exec
UPDATE api_tokens t
SET last_used_at = v.used_at
FROM (
    SELECT a.id, b.used_at
    FROM unnest(@ids::uuid[]) WITH ORDINALITY AS a(id, ord)
    JOIN unnest(@used_at::timestamptz[]) WITH ORDINALITY AS b(used_at, ord) USING (ord)
) AS v
WHERE t.id = v.id AND (t.last_used_at IS NULL OR t.last_used_at < v.used_at);

-- name: ListAPITokens :many
SELECT * FROM api_tokens WHERE user_id = $1 ORDER BY created_at DESC;

-- name: DeleteAPIToken :execrows
DELETE FROM api_tokens WHERE id = $1 AND user_id = $2;

-- name: ListSSHKeys :many
SELECT * FROM ssh_keys WHERE user_id = $1 ORDER BY created_at;

-- name: CreateSSHKey :one
INSERT INTO ssh_keys (user_id, name, public_key, fingerprint) VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: DeleteSSHKey :execrows
DELETE FROM ssh_keys WHERE id = $1 AND user_id = $2;

-- name: GetAvatar :one
SELECT a.image, u.avatar_version
FROM avatars a
JOIN users u ON u.id = a.user_id
WHERE a.user_id = $1;

-- name: SetAvatar :exec
INSERT INTO avatars (user_id, image) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET image = excluded.image;

-- name: DeleteAvatar :exec
DELETE FROM avatars WHERE user_id = $1;

-- name: BumpAvatar :one
UPDATE users SET avatar_version = CASE WHEN @present::boolean THEN avatar_version + 1 ELSE 0 END
WHERE id = @id
RETURNING avatar_version;

-- name: SetTOTP :exec
UPDATE users SET totp_secret = $2 WHERE id = $1;

-- name: GetUserTOTP :one
SELECT totp_secret FROM users WHERE id = $1;

-- name: ResealTOTP :execrows
UPDATE users SET totp_secret = @new_sealed
WHERE id = @id AND totp_secret IS NOT DISTINCT FROM @old_sealed;

-- name: ListUsersWithTOTP :many
SELECT id, totp_secret FROM users WHERE totp_secret IS NOT NULL ORDER BY id;

-- name: ReplaceRecoveryCodes :exec
WITH cleared AS (DELETE FROM recovery_codes WHERE recovery_codes.user_id = @user_id)
INSERT INTO recovery_codes (user_id, code_hash) SELECT @user_id, unnest(@hashes::bytea[]);

-- name: ClearRecoveryCodes :exec
DELETE FROM recovery_codes WHERE user_id = $1;

-- name: UseRecoveryCode :execrows
UPDATE recovery_codes SET used_at = now() WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL;

-- name: CountRecoveryCodes :one
SELECT count(*) FROM recovery_codes WHERE user_id = $1 AND used_at IS NULL;

-- name: ListWebAuthn :many
SELECT * FROM webauthn_credentials WHERE user_id = $1 ORDER BY created_at;

-- name: LockWebAuthn :many
SELECT * FROM webauthn_credentials WHERE user_id = $1 ORDER BY created_at FOR UPDATE;

-- name: CreateWebAuthn :exec
INSERT INTO webauthn_credentials (id, user_id, name, credential) VALUES ($1, $2, $3, $4);

-- name: UpdateWebAuthnCredential :exec
UPDATE webauthn_credentials SET credential = $2, last_used_at = now() WHERE id = $1;

-- name: RenameWebAuthn :execrows
UPDATE webauthn_credentials SET name = $3 WHERE id = $1 AND user_id = $2;

-- name: DeleteWebAuthn :execrows
DELETE FROM webauthn_credentials WHERE id = $1 AND user_id = $2;

-- name: ClearWebAuthn :exec
DELETE FROM webauthn_credentials WHERE user_id = $1;

-- name: ListIdentities :many
SELECT * FROM user_identities WHERE user_id = $1 ORDER BY provider;

-- name: DeleteIdentity :execrows
DELETE FROM user_identities WHERE user_id = $1 AND provider = $2;

-- name: Holders :many
-- The active accounts a role of which grants a permission: one of the
-- built-in roles given, or a custom role that bundles it.
SELECT DISTINCT u.id FROM users u
JOIN user_roles ur ON ur.user_id = u.id JOIN roles r ON r.name = ur.role
WHERE u.status = 'active'
  AND (ur.role = ANY(@builtin::text[]) OR @permission::text = ANY(r.permissions) OR '*' = ANY(r.permissions))
ORDER BY u.id;

-- name: PruneTokens :execrows
-- Tokens that expired a month ago, which their owners saw expire.
DELETE FROM api_tokens WHERE expires_at < now() - interval '30 days';
