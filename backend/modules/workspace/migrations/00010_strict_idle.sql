-- Stricter per-team lifecycle policy: interactive-only idle tracking,
-- disconnect reclamation when active connections drop to zero, and a hard
-- maximum runtime limit.

-- +goose Up
ALTER TABLE workspace_idle_limits
    ADD COLUMN strict_idle boolean DEFAULT false NOT NULL,
    ADD COLUMN disconnect_timeout_s integer DEFAULT 0 NOT NULL,
    ADD COLUMN max_runtime_s integer DEFAULT 0 NOT NULL,
    ADD CONSTRAINT ck_workspace_idle_limits_strict_positive CHECK (disconnect_timeout_s >= 0 AND max_runtime_s >= 0);

ALTER TABLE workspaces
    ADD COLUMN disconnected_at timestamptz;

-- +goose Down
ALTER TABLE workspaces
    DROP COLUMN disconnected_at;

ALTER TABLE workspace_idle_limits
    DROP CONSTRAINT ck_workspace_idle_limits_strict_positive,
    DROP COLUMN max_runtime_s,
    DROP COLUMN disconnect_timeout_s,
    DROP COLUMN strict_idle;
