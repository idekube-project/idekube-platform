-- Drop ix_volumes_team_id, which is strictly subsumed by the left-prefix
-- index ix_volumes_team_created (team_id, created_at DESC, id).
-- Reconcile indexes (ix_volumes_due, ix_volumes_due_ready,
-- ix_volumes_lease_until) are deferred until Wave 2 after reconcile.Claim's
-- predicate guard lands and EXPLAIN (ANALYZE, BUFFERS) verifies them.

-- +goose Up
-- contract: ix_volumes_team_id is strictly subsumed by ix_volumes_team_created (team_id, created_at DESC, id).
DROP INDEX IF EXISTS ix_volumes_team_id;

-- +goose Down
CREATE INDEX ix_volumes_team_id ON volumes (team_id);
