-- Drop ix_workspaces_team_id, which is strictly subsumed by the left-prefix
-- index ix_workspaces_team_created (team_id, created_at DESC, id).
-- Reconcile indexes (ix_workspaces_due, ix_workspaces_due_ready,
-- ix_workspaces_lease_until) are deferred until Wave 2 after reconcile.Claim's
-- predicate guard lands and EXPLAIN (ANALYZE, BUFFERS) verifies them.

-- +goose Up
-- contract: ix_workspaces_team_id is strictly subsumed by ix_workspaces_team_created (team_id, created_at DESC, id).
DROP INDEX IF EXISTS ix_workspaces_team_id;

-- +goose Down
CREATE INDEX ix_workspaces_team_id ON workspaces (team_id);
