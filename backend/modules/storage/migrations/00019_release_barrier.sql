-- +goose Up
-- Unsharing changes mounts before the workspace receives its event. An
-- observation of its previous generation cannot release the volume yet.
ALTER TABLE volume_releases ADD COLUMN awaiting_unshare boolean NOT NULL DEFAULT false;
CREATE INDEX ix_volumes_cloning_source ON volumes (clone_of) WHERE clone_pending;

-- +goose Down
DROP INDEX ix_volumes_cloning_source;
ALTER TABLE volume_releases DROP COLUMN awaiting_unshare;
