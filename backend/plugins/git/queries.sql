-- name: ListAccounts :many
SELECT * FROM git_accounts WHERE user_id = $1 ORDER BY host;

-- name: GetAccount :one
SELECT * FROM git_accounts WHERE id = $1 AND user_id = $2;

-- name: SaveAccount :one
-- The provider write resets the credential state for all writer versions.
INSERT INTO git_accounts (user_id, host, provider, login, username, access_token, refresh_token, expires_at, author_name, author_email, scope)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (user_id, host) DO UPDATE SET
    provider = excluded.provider, login = excluded.login, username = excluded.username,
    access_token = excluded.access_token, refresh_token = excluded.refresh_token, expires_at = excluded.expires_at,
    author_name = excluded.author_name, author_email = excluded.author_email, scope = excluded.scope
RETURNING *;

-- name: DeleteAccount :one
DELETE FROM git_accounts WHERE id = $1 AND user_id = $2 RETURNING host;

-- name: DeleteAccountIfTokensMatch :one
DELETE FROM git_accounts
WHERE id = @id AND user_id = @user_id AND status = 'revoking'
  AND refresh_lease_until = @lease_until AND refresh_lease_until > now()
  AND access_token = @access_token
  AND refresh_token IS NOT DISTINCT FROM @refresh_token
RETURNING host;

-- name: BeginRevokingAccount :one
-- Both versions register refresh leases in refresh_lease_until. Backoff alone
-- must not block the user from disconnecting.
UPDATE git_accounts
SET status = 'revoking',
    refresh_lease_until = now() + make_interval(secs => @lease_s::double precision),
    refresh_retry_at = now() + make_interval(secs => @lease_s::double precision)
WHERE id = @id AND user_id = @user_id AND status = @status
  AND (refresh_lease_until IS NULL OR refresh_lease_until <= now())
RETURNING *;

-- name: CancelRevokingAccount :exec
UPDATE git_accounts
SET status = @status, refresh_lease_until = NULL, refresh_retry_at = @retry_at
WHERE id = @id AND user_id = @user_id AND status = 'revoking'
  AND refresh_lease_until = @lease_until;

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
SET refresh_lease_until = now() + make_interval(secs => @lease_s::double precision),
    refresh_retry_at = now() + make_interval(secs => @lease_s::double precision)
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
  AND status = 'active' AND refresh_lease_until = @lease_until AND refresh_lease_until > now()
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
WHERE id = @id AND status = 'active' AND refresh_lease_until = @lease_until AND refresh_lease_until > now()
  AND refresh_token IS NOT DISTINCT FROM @old_refresh_token;

-- name: DeferRefresh :exec
-- Releases the short lease and defers retrying an account after a transient
-- refresh failure to prevent head-of-line starvation without clobbering
-- concurrently rotated tokens.
UPDATE git_accounts
SET refresh_lease_until = NULL,
    refresh_retry_at = now() + make_interval(secs => @delay_s::double precision),
    last_refresh_error = @last_error
WHERE id = @id AND status = 'active' AND refresh_lease_until = @lease_until AND refresh_lease_until > now()
  AND refresh_token IS NOT DISTINCT FROM @old_refresh_token;

-- name: ListAccountsForReseal :many
SELECT id, access_token, refresh_token FROM git_accounts ORDER BY id;

-- name: GetAccountForReseal :one
SELECT id, access_token, refresh_token FROM git_accounts WHERE id = $1;

-- name: UpdateAccountSealed :execrows
UPDATE git_accounts
SET access_token = @access_token, refresh_token = @refresh_token
WHERE id = @id
  AND (refresh_lease_until IS NULL OR refresh_lease_until <= now())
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
