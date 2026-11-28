-- Enforce at most one running backup at the database level so concurrent
-- manual and scheduled backups cannot both pass the NOT EXISTS check under
-- READ COMMITTED isolation.

-- +goose Up
CREATE UNIQUE INDEX ix_backup_runs_one_running ON backup_runs ((status)) WHERE status = 'running';

-- +goose Down
DROP INDEX ix_backup_runs_one_running;
