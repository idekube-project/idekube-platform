-- Partial indexes for the periodic deletion collector and case-insensitive
-- email lookups.

-- +goose Up
CREATE INDEX ix_users_deleting ON users (id) WHERE status = 'deleting';
CREATE INDEX ix_users_email_lower ON users (lower(email)) WHERE email IS NOT NULL;

-- +goose Down
DROP INDEX ix_users_email_lower;
DROP INDEX ix_users_deleting;
