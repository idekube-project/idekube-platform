-- +goose Up
ALTER TABLE volumes RENAME COLUMN storage_class TO class;
UPDATE volumes SET class = 'standard' WHERE class = '';
ALTER TABLE volumes
    ALTER COLUMN class DROP DEFAULT,
    -- When a running workspace last mounted it; see the archive lifecycle.
    ADD COLUMN last_used_at timestamptz NOT NULL DEFAULT now();

ALTER TABLE workspaces
    -- Class of the workspace's devices; empty exactly when it has none.
    ADD COLUMN accelerator varchar(63) NOT NULL DEFAULT '',
    ADD COLUMN shm_mb integer NOT NULL DEFAULT 0;
UPDATE workspaces SET accelerator = 'nvidia' WHERE gpu > 0;
ALTER TABLE workspaces
    ADD CONSTRAINT ck_workspaces_accelerator CHECK ((gpu > 0) = (accelerator <> '')),
    ADD CONSTRAINT ck_workspaces_shm_mb CHECK (shm_mb >= 0 AND shm_mb <= memory_mb);

-- +goose Down
ALTER TABLE workspaces
    DROP CONSTRAINT ck_workspaces_shm_mb,
    DROP CONSTRAINT ck_workspaces_accelerator,
    DROP COLUMN shm_mb,
    DROP COLUMN accelerator;
ALTER TABLE volumes DROP COLUMN last_used_at, ALTER COLUMN class SET DEFAULT '';
UPDATE volumes SET class = '' WHERE class = 'standard';
ALTER TABLE volumes RENAME COLUMN class TO storage_class;
