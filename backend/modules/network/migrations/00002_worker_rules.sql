-- +goose Up
-- The rules of a worker, read after the platform's and before those of the
-- worker's workspaces.
CREATE TABLE network_workers (
    worker_id uuid NOT NULL,
    rules jsonb NOT NULL DEFAULT '[]',
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_network_workers PRIMARY KEY (worker_id),
    CONSTRAINT fk_network_workers_worker_id_workers FOREIGN KEY (worker_id) REFERENCES workers (id) ON DELETE CASCADE
);
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON network_workers FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
DROP TABLE network_workers;
