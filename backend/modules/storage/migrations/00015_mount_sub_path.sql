-- Per-mount relative sub_path inside a volume, and primary key migration from
-- (volume_id, workspace_id) to (workspace_id, mount_path) so a workspace can
-- mount multiple distinct sub_paths of the same shared (RWX) volume.
-- Non-shared (RWO) volumes remain restricted to a single mount across all
-- workspaces by uq_volume_mounts_once.

-- +goose Up
ALTER TABLE volume_mounts ADD COLUMN sub_path varchar(512) NOT NULL DEFAULT '';

-- contract: replaces pk_volume_mounts(volume_id, workspace_id) with
-- (workspace_id, mount_path), which was already enforced by
-- uq_volume_mounts_workspace_id_mount_path. Adds ix_volume_mounts_volume_id to
-- preserve index coverage for volume_id lookups and ON DELETE CASCADE.
ALTER TABLE volume_mounts
    DROP CONSTRAINT pk_volume_mounts,
    DROP CONSTRAINT uq_volume_mounts_workspace_id_mount_path,
    ADD CONSTRAINT pk_volume_mounts PRIMARY KEY (workspace_id, mount_path);

CREATE INDEX ix_volume_mounts_volume_id ON volume_mounts (volume_id);

-- +goose Down
DROP INDEX ix_volume_mounts_volume_id;
ALTER TABLE volume_mounts
    DROP CONSTRAINT pk_volume_mounts,
    ADD CONSTRAINT pk_volume_mounts PRIMARY KEY (volume_id, workspace_id),
    ADD CONSTRAINT uq_volume_mounts_workspace_id_mount_path UNIQUE (workspace_id, mount_path);
ALTER TABLE volume_mounts DROP COLUMN sub_path;
