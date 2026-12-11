-- name: ListAccounts :many
SELECT * FROM git_accounts WHERE user_id = $1 ORDER BY host;

-- name: GetAccount :one
SELECT * FROM git_accounts WHERE id = $1 AND user_id = $2;

-- name: SaveAccount :one
-- Connecting a host again replaces what was kept for it.
INSERT INTO git_accounts (user_id, host, provider, auth_kind, status, login, username, access_token, refresh_token, expires_at, author_name, author_email, scope)
VALUES (
    @user_id, @host, @provider::varchar(64),
    CASE WHEN @provider::varchar(64) <> '' THEN 'oauth' ELSE 'pat' END,
    'active', @login, @username, @access_token, @refresh_token, @expires_at, @author_name, @author_email, @scope
)
ON CONFLICT (user_id, host) DO UPDATE SET
    provider = excluded.provider,
    auth_kind = excluded.auth_kind,
    status = 'active',
    login = excluded.login,
    username = excluded.username,
    access_token = excluded.access_token,
    refresh_token = excluded.refresh_token,
    expires_at = excluded.expires_at,
    author_name = excluded.author_name,
    author_email = excluded.author_email,
    scope = excluded.scope,
    refresh_lease_until = NULL,
    refresh_retry_at = NULL,
    last_refresh_error = ''
RETURNING *;

-- name: DeleteAccount :one
DELETE FROM git_accounts WHERE id = $1 AND user_id = $2 RETURNING host;

-- name: DeleteAccountIfTokensMatch :one
DELETE FROM git_accounts
WHERE id = $1 AND user_id = $2
  AND access_token = $3
  AND refresh_token IS NOT DISTINCT FROM $4
RETURNING host;

-- name: BeginRevokingAccount :one
-- Marks an account revoking before calling upstream token revocation so a
-- concurrent refresh cannot race with unlink.
UPDATE git_accounts
SET status = 'revoking', refresh_lease_until = NULL
WHERE id = @id AND user_id = @user_id
  AND status IN ('active', 'reauth_required')
  AND (refresh_lease_until IS NULL OR refresh_lease_until <= now())
RETURNING *;

-- name: CancelRevokingAccount :exec
UPDATE git_accounts
SET status = @status
WHERE id = @id AND user_id = @user_id AND status = 'revoking';

-- name: Expiring :many
-- Accounts whose token runs out soon and can be refreshed, excluding accounts
-- currently leased for refresh, in backoff, or needing re-authentication.
SELECT id FROM git_accounts
WHERE status = 'active'
  AND auth_kind = 'oauth'
  AND refresh_token IS NOT NULL
  AND expires_at < now() + make_interval(secs => @within_s::double precision)
  AND (refresh_lease_until IS NULL OR refresh_lease_until <= now())
  AND (refresh_retry_at IS NULL OR refresh_retry_at <= now())
ORDER BY expires_at
LIMIT 100;

-- name: ClaimAccountForRefresh :one
-- Atomically claims a short refresh lease so single-use refresh tokens are
-- never spent concurrently across replicas without holding a DB lock or
-- connection across the external OAuth HTTP call.
UPDATE git_accounts
SET refresh_lease_until = now() + make_interval(secs => @lease_s::double precision)
WHERE id = @id
  AND status = 'active'
  AND auth_kind = 'oauth'
  AND refresh_token IS NOT NULL
  AND expires_at < now() + make_interval(secs => @within_s::double precision)
  AND (refresh_lease_until IS NULL OR refresh_lease_until <= now())
  AND (refresh_retry_at IS NULL OR refresh_retry_at <= now())
RETURNING *;

-- name: Refreshed :exec
UPDATE git_accounts
SET access_token = $2, refresh_token = coalesce($3, refresh_token), expires_at = $4,
    status = 'active', refresh_lease_until = NULL, refresh_retry_at = NULL, last_refresh_error = ''
WHERE id = $1;

-- name: RefreshedIfTokensMatch :execrows
UPDATE git_accounts
SET access_token = @access_token,
    refresh_token = coalesce(@refresh_token, refresh_token),
    expires_at = @expires_at,
    status = 'active',
    refresh_lease_until = NULL,
    refresh_retry_at = NULL,
    last_refresh_error = ''
WHERE id = @id
  AND status = 'active'
  AND access_token = @old_access_token
  AND refresh_token IS NOT DISTINCT FROM @old_refresh_token;

-- name: ClearRefreshToken :exec
-- Clears a permanently rejected refresh token (invalid_grant) and marks the
-- account reauth_required without clobbering concurrently rotated tokens.
UPDATE git_accounts
SET status = 'reauth_required',
    refresh_token = NULL,
    refresh_lease_until = NULL,
    refresh_retry_at = NULL
WHERE id = @id
  AND refresh_token IS NOT DISTINCT FROM @old_refresh_token;

-- name: MarkReauthRequired :execrows
-- Transitions an OAuth account to reauth_required and records why.
UPDATE git_accounts
SET status = 'reauth_required',
    refresh_token = NULL,
    refresh_lease_until = NULL,
    refresh_retry_at = NULL,
    last_refresh_error = @last_error
WHERE id = @id
  AND refresh_token IS NOT DISTINCT FROM @old_refresh_token;

-- name: DeferRefresh :exec
-- Releases the short lease and defers retrying an account after a transient
-- refresh failure to prevent head-of-line starvation without clobbering
-- concurrently rotated tokens.
UPDATE git_accounts
SET refresh_lease_until = NULL,
    refresh_retry_at = now() + make_interval(secs => @delay_s::double precision),
    last_refresh_error = @last_error
WHERE id = @id
  AND refresh_token IS NOT DISTINCT FROM @old_refresh_token;

-- name: ListAccountsForReseal :many
SELECT id, access_token, refresh_token FROM git_accounts ORDER BY id;

-- name: GetAccountForReseal :one
SELECT id, access_token, refresh_token FROM git_accounts WHERE id = $1;

-- name: UpdateAccountSealed :execrows
UPDATE git_accounts
SET access_token = @access_token, refresh_token = @refresh_token
WHERE id = @id
  AND access_token = @old_access_token
  AND refresh_token IS NOT DISTINCT FROM @old_refresh_token;

-- name: GetUserIdentity :one
SELECT username, display_name, email FROM users WHERE id = $1;

-- name: AddRepository :exec
INSERT INTO git_repositories (workspace_id, position, url, ref, dir, mode, shallow) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: ClearRepositories :exec
DELETE FROM git_repositories WHERE workspace_id = $1;

-- name: ListRepositories :many
SELECT * FROM git_repositories WHERE workspace_id = ANY(@ids::varchar[]) ORDER BY workspace_id, position;
