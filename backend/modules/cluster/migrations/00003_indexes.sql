-- Index cluster creator foreign key for user deletion and lookups.

-- +goose Up
CREATE INDEX ix_cluster_clusters_created_by ON cluster_clusters (created_by)
    WHERE created_by IS NOT NULL;

-- +goose Down
DROP INDEX ix_cluster_clusters_created_by;
