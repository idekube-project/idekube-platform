-- +goose Up
-- What a cluster is for, said of each of its nodes, and what its nodes asked
-- of plugins, for the nodes it is given later.
ALTER TABLE cluster_clusters ADD COLUMN description text NOT NULL DEFAULT '';
ALTER TABLE cluster_clusters ADD COLUMN extensions jsonb NOT NULL DEFAULT '{}';
-- shared_volume_id, shared_path and shared_read_only are no longer read or
-- written: what the nodes mount is what the first one does. They go once no
-- release reads them.

-- +goose Down
ALTER TABLE cluster_clusters DROP COLUMN extensions;
ALTER TABLE cluster_clusters DROP COLUMN description;
