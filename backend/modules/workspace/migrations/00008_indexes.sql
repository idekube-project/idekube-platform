-- Indexes for due reconciliation claims, team listings, template/creator lookups and phase counts.

-- +goose Up
CREATE INDEX ix_workspaces_due_ready ON workspaces (worker_id, reconcile_at) WHERE lease_until IS NULL AND reconcile_at IS NOT NULL;
CREATE INDEX ix_workspaces_team_created ON workspaces (team_id, created_at DESC, id);
CREATE INDEX ix_workspaces_template_id ON workspaces (template_id) WHERE template_id IS NOT NULL;
CREATE INDEX ix_workspaces_created_by ON workspaces (created_by) WHERE created_by IS NOT NULL;
CREATE INDEX ix_workspaces_phase ON workspaces (phase) WHERE deleted_at IS NULL;

-- +goose Down
DROP INDEX ix_workspaces_phase;
DROP INDEX ix_workspaces_created_by;
DROP INDEX ix_workspaces_template_id;
DROP INDEX ix_workspaces_team_created;
DROP INDEX ix_workspaces_due_ready;
