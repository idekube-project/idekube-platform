-- +goose Up
-- Decouple active cloning from bound_at so recreating a lost cloned volume
-- never re-triggers cloning while keeping clone_of provenance intact for HomeOf.
ALTER TABLE volumes ADD COLUMN clone_pending boolean NOT NULL DEFAULT false;

UPDATE volumes SET clone_pending = true
WHERE clone_of IS NOT NULL AND bound_at IS NULL AND deleted_at IS NULL;

ALTER TABLE volumes ADD CONSTRAINT ck_volumes_external_invariants
    CHECK (external_claim = '' OR (worker_id IS NOT NULL AND archive IS NULL AND clone_of IS NULL)) NOT VALID;

-- +goose Down
ALTER TABLE volumes DROP CONSTRAINT IF EXISTS ck_volumes_external_invariants;
ALTER TABLE volumes DROP COLUMN IF EXISTS clone_pending;
