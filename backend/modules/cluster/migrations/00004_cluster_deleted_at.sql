-- +goose Up
ALTER TABLE cluster_clusters ADD COLUMN deleted_at timestamptz;

-- +goose Down
ALTER TABLE cluster_clusters DROP COLUMN deleted_at;
