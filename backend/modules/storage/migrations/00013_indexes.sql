-- Indexes for reconciler claiming, global volume listings, share creator FKs
-- and archive orphan garbage collection.

-- +goose Up
CREATE INDEX ix_volumes_reconcile_due ON volumes (worker_id, (coalesce(lease_until, reconcile_at)))
    WHERE lease_until IS NOT NULL OR reconcile_at IS NOT NULL;
CREATE INDEX ix_volumes_created_id ON volumes (created_at DESC, id);
CREATE INDEX ix_volume_shares_shared_by ON volume_shares (shared_by)
    WHERE shared_by IS NOT NULL;
CREATE INDEX ix_volumes_transfer_id ON volumes (transfer_id)
    WHERE transfer_id IS NOT NULL;

-- +goose Down
DROP INDEX ix_volumes_transfer_id;
DROP INDEX ix_volume_shares_shared_by;
DROP INDEX ix_volumes_created_id;
DROP INDEX ix_volumes_reconcile_due;
