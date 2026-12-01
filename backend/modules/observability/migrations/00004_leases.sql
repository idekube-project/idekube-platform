-- Leader leases for cluster-wide metrics snapshots (PgBouncer transaction-pool
-- safe, regular logged tables for streaming read replicas) and deduplicated
-- per-storage-class physical storage observations.

-- +goose Up
CREATE TABLE observability_leases (
    name varchar(64) NOT NULL,
    owner varchar(128) NOT NULL,
    lease_until timestamptz NOT NULL,
    CONSTRAINT pk_observability_leases PRIMARY KEY (name)
);

ALTER TABLE observability_volumes
    ADD COLUMN storage_class varchar(128) NOT NULL DEFAULT '',
    ADD COLUMN shared boolean NOT NULL DEFAULT false;

CREATE TABLE observability_storage_classes (
    worker_id uuid NOT NULL,
    storage_class varchar(128) NOT NULL,
    shared boolean NOT NULL DEFAULT false,
    at timestamptz NOT NULL,
    physical_used_mb bigint NOT NULL DEFAULT 0,
    physical_capacity_mb bigint NOT NULL DEFAULT 0,
    CONSTRAINT pk_observability_storage_classes PRIMARY KEY (worker_id, storage_class),
    CONSTRAINT fk_observability_storage_classes_worker_id_workers FOREIGN KEY (worker_id) REFERENCES workers (id) ON DELETE CASCADE
);

CREATE INDEX ix_observability_storage_classes_at ON observability_storage_classes (at);

-- +goose Down
DROP INDEX ix_observability_storage_classes_at;
DROP TABLE observability_storage_classes;
ALTER TABLE observability_volumes
    DROP COLUMN shared,
    DROP COLUMN storage_class;
DROP TABLE observability_leases;
