-- +goose Up
ALTER TABLE workspaces ADD CONSTRAINT ck_workspaces_positive_limits
    CHECK (cpu_m >= 100 AND memory_mb >= 128) NOT VALID;

-- +goose Down
ALTER TABLE workspaces DROP CONSTRAINT ck_workspaces_positive_limits;
