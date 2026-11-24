-- +goose Up
CREATE INDEX ix_volumes_due_ready ON volumes (worker_id, reconcile_at) WHERE lease_until IS NULL AND reconcile_at IS NOT NULL;
CREATE INDEX ix_volumes_team_created ON volumes (team_id, created_at DESC, id);
CREATE INDEX ix_volumes_created_by ON volumes (created_by) WHERE created_by IS NOT NULL;
CREATE INDEX ix_volumes_phase ON volumes (phase) WHERE deleted_at IS NULL;
CREATE INDEX ix_volumes_idle ON volumes (last_used_at) WHERE archive IS NULL AND phase = 'ready' AND deleted_at IS NULL;

-- +goose Down
DROP INDEX ix_volumes_idle;
DROP INDEX ix_volumes_phase;
DROP INDEX ix_volumes_created_by;
DROP INDEX ix_volumes_team_created;
DROP INDEX ix_volumes_due_ready;
