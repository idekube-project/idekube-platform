-- Tracks backoff time after transient OAuth refresh failures so failing
-- accounts cannot starve healthy accounts in the expiring-token batch.

-- +goose Up
ALTER TABLE git_accounts ADD COLUMN refresh_retry_at timestamptz;
CREATE INDEX ix_git_accounts_expiring ON git_accounts (expires_at)
    WHERE refresh_token IS NOT NULL AND expires_at IS NOT NULL;

-- +goose Down
DROP INDEX ix_git_accounts_expiring;
ALTER TABLE git_accounts DROP COLUMN refresh_retry_at;
