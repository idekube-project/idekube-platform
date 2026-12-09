-- Persist why the platform last stopped a workspace (e.g. idle, credit,
-- volume_lost, unschedulable, disconnected, max_runtime, worker_drain, or a
-- module name) so users and UI see why a stopped workspace is no longer running.

-- +goose Up
ALTER TABLE workspaces ADD COLUMN stop_reason text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE workspaces DROP COLUMN stop_reason;
