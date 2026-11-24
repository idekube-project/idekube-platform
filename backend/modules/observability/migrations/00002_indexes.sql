-- +goose Up
CREATE INDEX ix_observability_volumes_worker_id ON observability_volumes (worker_id);
CREATE INDEX ix_observability_workspaces_at ON observability_workspaces (at);
CREATE INDEX ix_observability_nodes_at ON observability_nodes (at);

-- +goose Down
DROP INDEX ix_observability_nodes_at;
DROP INDEX ix_observability_workspaces_at;
DROP INDEX ix_observability_volumes_worker_id;
