-- A volume may be mounted by several workspaces at once when its storage
-- allows it (shared, ReadWriteMany), and read-only. Mounts move out of
-- volumes.workspace_id and volumes.mount_path, which are no longer read or
-- written and are dropped by a later release.

-- +goose Up
ALTER TABLE volumes ADD COLUMN shared boolean DEFAULT false NOT NULL;
ALTER TABLE volumes ADD CONSTRAINT uq_volumes_id_shared UNIQUE (id, shared);

CREATE TABLE volume_mounts (
    volume_id varchar(16) NOT NULL,
    -- The volume's, so that the index below can tell a mount of a volume
    -- that is not shared.
    shared boolean NOT NULL,
    workspace_id varchar(16) NOT NULL,
    mount_path varchar(256) NOT NULL,
    read_only boolean DEFAULT false NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_volume_mounts PRIMARY KEY (volume_id, workspace_id),
    CONSTRAINT uq_volume_mounts_workspace_id_mount_path UNIQUE (workspace_id, mount_path),
    CONSTRAINT fk_volume_mounts_volume_id_shared_volumes FOREIGN KEY (volume_id, shared)
        REFERENCES volumes(id, shared) ON DELETE CASCADE,
    CONSTRAINT fk_volume_mounts_workspace_id_workspaces FOREIGN KEY (workspace_id)
        REFERENCES workspaces(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX uq_volume_mounts_once ON volume_mounts (volume_id) WHERE NOT shared;

INSERT INTO volume_mounts (volume_id, shared, workspace_id, mount_path)
SELECT id, shared, workspace_id, mount_path FROM volumes
WHERE workspace_id IS NOT NULL AND deleted_at IS NULL;

UPDATE volumes SET workspace_id = NULL, mount_path = '' WHERE workspace_id IS NOT NULL;

-- +goose Down
UPDATE volumes v SET workspace_id = m.workspace_id, mount_path = m.mount_path
FROM volume_mounts m WHERE m.volume_id = v.id;
DROP TABLE volume_mounts;
ALTER TABLE volumes DROP CONSTRAINT uq_volumes_id_shared;
ALTER TABLE volumes DROP COLUMN shared;
