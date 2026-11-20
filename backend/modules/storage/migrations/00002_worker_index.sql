-- A snapshot of a worker's cluster is compared with all the worker's volumes.

-- +goose Up
CREATE INDEX ix_volumes_worker_id ON volumes (worker_id);

-- +goose Down
DROP INDEX ix_volumes_worker_id;
