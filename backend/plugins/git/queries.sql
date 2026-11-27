-- name: ListAccounts :many
SELECT * FROM git_accounts WHERE user_id = $1 ORDER BY host;

-- name: GetAccount :one
SELECT * FROM git_accounts WHERE id = $1 AND user_id = $2;

-- name: SaveAccount :one
-- Connecting a host again replaces what was kept for it.
INSERT INTO git_accounts (user_id, host, provider, login, username, access_token, refresh_token, expires_at, author_name, author_email, scope)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (user_id, host) DO UPDATE SET
    provider = excluded.provider, login = excluded.login, username = excluded.username,
    access_token = excluded.access_token, refresh_token = excluded.refresh_token, expires_at = excluded.expires_at,
    author_name = excluded.author_name, author_email = excluded.author_email, scope = excluded.scope,
    refresh_retry_at = NULL
RETURNING *;

-- name: DeleteAccount :one
DELETE FROM git_accounts WHERE id = $1 AND user_id = $2 RETURNING host;

-- name: DeleteAccountIfTokensMatch :one
DELETE FROM git_accounts
WHERE id = $1 AND user_id = $2
  AND access_token = $3
  AND refresh_token IS NOT DISTINCT FROM $4
RETURNING host;

-- name: Expiring :many
-- Accounts whose token runs out soon and can be refreshed, excluding accounts
-- currently in transient refresh backoff.
SELECT id FROM git_accounts
WHERE refresh_token IS NOT NULL
  AND expires_at < now() + make_interval(secs => @within_s::double precision)
  AND (refresh_retry_at IS NULL OR refresh_retry_at <= now())
ORDER BY expires_at
LIMIT 100;

-- name: LockAccount :one
-- A refresh token may be spent once: whoever refreshes holds the row, and
-- finds it still running out, not refreshed by whoever held it before.
SELECT * FROM git_accounts
WHERE id = @id AND expires_at < now() + make_interval(secs => @within_s::double precision)
FOR UPDATE SKIP LOCKED;

-- name: Refreshed :exec
UPDATE git_accounts
SET access_token = $2, refresh_token = coalesce($3, refresh_token), expires_at = $4, refresh_retry_at = NULL
WHERE id = $1;

-- name: ClearRefreshToken :exec
-- Clears a permanently rejected refresh token (invalid_grant) so it no longer
-- occupies the expiring refresh batch.
UPDATE git_accounts
SET refresh_token = NULL, refresh_retry_at = NULL
WHERE id = $1;

-- name: DeferRefresh :exec
-- Defers retrying an account after a transient refresh failure to prevent
-- head-of-line starvation of healthy accounts.
UPDATE git_accounts
SET refresh_retry_at = now() + make_interval(secs => @delay_s::double precision)
WHERE id = $1;

-- name: ListAccountsForReseal :many
SELECT id, access_token, refresh_token FROM git_accounts ORDER BY id;

-- name: UpdateAccountSealed :exec
UPDATE git_accounts SET access_token = $2, refresh_token = $3 WHERE id = $1;

-- name: GetUserIdentity :one
SELECT username, display_name, email FROM users WHERE id = $1;

-- name: AddRepository :exec
INSERT INTO git_repositories (workspace_id, position, url, ref, dir, mode, shallow) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: ClearRepositories :exec
DELETE FROM git_repositories WHERE workspace_id = $1;

-- name: ListRepositories :many
SELECT * FROM git_repositories WHERE workspace_id = ANY(@ids::varchar[]) ORDER BY workspace_id, position;
