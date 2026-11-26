-- Node root filesystem and GPU metrics, plus per-workspace GPU usage.

-- +goose Up
ALTER TABLE observability_nodes ADD COLUMN fs_used_mb bigint NOT NULL DEFAULT 0;
ALTER TABLE observability_nodes ADD COLUMN fs_capacity_mb bigint NOT NULL DEFAULT 0;
ALTER TABLE observability_nodes ADD COLUMN gpu_count integer NOT NULL DEFAULT 0;
ALTER TABLE observability_nodes ADD COLUMN gpu_used integer NOT NULL DEFAULT 0;
ALTER TABLE observability_nodes ADD COLUMN gpu_busy_percent integer NOT NULL DEFAULT 0;
ALTER TABLE observability_nodes ADD COLUMN gpu_memory_used_mb bigint NOT NULL DEFAULT 0;
ALTER TABLE observability_nodes ADD COLUMN gpu_memory_total_mb bigint NOT NULL DEFAULT 0;
ALTER TABLE observability_workspaces ADD COLUMN gpu_busy_percent integer NOT NULL DEFAULT 0;
ALTER TABLE observability_workspaces ADD COLUMN gpu_memory_mb bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE observability_workspaces DROP COLUMN gpu_memory_mb;
ALTER TABLE observability_workspaces DROP COLUMN gpu_busy_percent;
ALTER TABLE observability_nodes DROP COLUMN gpu_memory_total_mb;
ALTER TABLE observability_nodes DROP COLUMN gpu_memory_used_mb;
ALTER TABLE observability_nodes DROP COLUMN gpu_busy_percent;
ALTER TABLE observability_nodes DROP COLUMN gpu_used;
ALTER TABLE observability_nodes DROP COLUMN gpu_count;
ALTER TABLE observability_nodes DROP COLUMN fs_capacity_mb;
ALTER TABLE observability_nodes DROP COLUMN fs_used_mb;
