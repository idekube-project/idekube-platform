-- +goose Up
-- Older templates could write explicit zero limits. Keep those rows
-- stoppable when the new constraint starts checking updates.
UPDATE workspaces SET cpu_m = greatest(cpu_m, 100), memory_mb = greatest(memory_mb, 128)
WHERE cpu_m < 100 OR memory_mb < 128;

ALTER TABLE workspaces ADD CONSTRAINT ck_workspaces_positive_limits
    CHECK (cpu_m >= 100 AND memory_mb >= 128) NOT VALID;

-- +goose Down
ALTER TABLE workspaces DROP CONSTRAINT ck_workspaces_positive_limits;
