-- Bind workspace_config_revisions to its owning column so pg_dump/pg_restore
-- preserves sequence ownership, and add indexes for reconciler claiming,
-- global listings and lifecycle sweeps.

-- +goose Up
ALTER SEQUENCE workspace_config_revisions OWNED BY workspaces.config_revision;
CREATE INDEX ix_workspaces_reconcile_due ON workspaces (worker_id, (coalesce(lease_until, reconcile_at)))
    WHERE lease_until IS NOT NULL OR reconcile_at IS NOT NULL;
CREATE INDEX ix_workspaces_created_id ON workspaces (created_at DESC, id);
CREATE INDEX ix_workspaces_running_last_active ON workspaces (last_active_at)
    WHERE desired = 'running' AND deleted_at IS NULL;
CREATE INDEX ix_workspaces_running_disconnected ON workspaces (disconnected_at)
    WHERE desired = 'running' AND deleted_at IS NULL AND disconnected_at IS NOT NULL;
CREATE INDEX ix_workspaces_running_started ON workspaces (started_at)
    WHERE desired = 'running' AND deleted_at IS NULL AND started_at IS NOT NULL;
CREATE INDEX ix_workspaces_starting_started ON workspaces (started_at)
    WHERE desired = 'running' AND phase = 'starting' AND deleted_at IS NULL;

-- +goose Down
DROP INDEX ix_workspaces_starting_started;
DROP INDEX ix_workspaces_running_started;
DROP INDEX ix_workspaces_running_disconnected;
DROP INDEX ix_workspaces_running_last_active;
DROP INDEX ix_workspaces_created_id;
DROP INDEX ix_workspaces_reconcile_due;
ALTER SEQUENCE workspace_config_revisions OWNED BY NONE;
