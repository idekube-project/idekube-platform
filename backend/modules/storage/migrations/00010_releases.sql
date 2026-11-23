-- A volume that is not shared, unmounted from a workspace whose pod may
-- still use it: no other workspace mounts it until the workspace was seen
-- running or stopped without it, as ReadWriteOnce does not keep two pods
-- of one node from mounting it.

-- +goose Up
CREATE TABLE volume_releases (
    volume_id varchar(16) NOT NULL,
    workspace_id varchar(16) NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_volume_releases PRIMARY KEY (volume_id, workspace_id),
    CONSTRAINT fk_volume_releases_volume_id_volumes FOREIGN KEY (volume_id)
        REFERENCES volumes(id) ON DELETE CASCADE,
    CONSTRAINT fk_volume_releases_workspace_id_workspaces FOREIGN KEY (workspace_id)
        REFERENCES workspaces(id) ON DELETE CASCADE
);

CREATE INDEX ix_volume_releases_workspace_id ON volume_releases (workspace_id);

-- +goose Down
DROP TABLE volume_releases;
