-- Goes up when an account's sessions must end, e.g. its password was set
-- for it or it was disabled, in the transaction that does it: a session
-- made before cannot refresh, whether or not removing it then succeeded.

-- +goose Up
ALTER TABLE users ADD COLUMN credentials_version bigint DEFAULT 0 NOT NULL;

-- +goose Down
ALTER TABLE users DROP COLUMN credentials_version;
