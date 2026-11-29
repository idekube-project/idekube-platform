-- Admin-adopted external Kubernetes PersistentVolumeClaims: tracked in PostgreSQL
-- for team sharing and workspace mounting without creating, mutating, archiving,
-- or deleting the underlying cluster PVC.

-- +goose Up
ALTER TABLE volumes ADD COLUMN external_claim varchar(253) NOT NULL DEFAULT '';

-- One active volume record per (worker_id, external_claim).
CREATE UNIQUE INDEX uq_volumes_worker_external_claim
    ON volumes (worker_id, external_claim)
    WHERE external_claim <> '' AND deleted_at IS NULL;

-- +goose Down
DROP INDEX uq_volumes_worker_external_claim;
ALTER TABLE volumes DROP COLUMN external_claim;
