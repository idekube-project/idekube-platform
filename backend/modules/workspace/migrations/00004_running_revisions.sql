-- Each replica looks every few seconds whether the revisions of a worker's
-- running workspaces changed, by their count and sum alone.

-- +goose Up
CREATE INDEX ix_workspaces_running_revisions ON workspaces (worker_id) INCLUDE (config_revision)
    WHERE desired = 'running' AND deleted_at IS NULL;

-- +goose Down
DROP INDEX ix_workspaces_running_revisions;
