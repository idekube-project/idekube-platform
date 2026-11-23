-- What workers' agents last said their workspaces, the volumes these mount
-- and their nodes use. Only the latest is kept: Prometheus, scraping the API
-- servers, keeps the history.

-- +goose Up
CREATE TABLE observability_workspaces (
    workspace_id varchar(16) NOT NULL,
    worker_id uuid NOT NULL,
    at timestamptz NOT NULL,
    cpu_m bigint NOT NULL,
    memory_mb bigint NOT NULL,
    -- Bytes per second over the window.
    rx_bps bigint NOT NULL,
    tx_bps bigint NOT NULL,
    CONSTRAINT pk_observability_workspaces PRIMARY KEY (workspace_id),
    CONSTRAINT fk_observability_workspaces_workspace_id_workspaces FOREIGN KEY (workspace_id) REFERENCES workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_observability_workspaces_worker_id_workers FOREIGN KEY (worker_id) REFERENCES workers (id) ON DELETE CASCADE
);
CREATE INDEX ix_observability_workspaces_worker_id ON observability_workspaces (worker_id);

-- A volume is measured while it is mounted; what was last measured stays.
CREATE TABLE observability_volumes (
    volume_id varchar(16) NOT NULL,
    worker_id uuid NOT NULL,
    at timestamptz NOT NULL,
    used_mb bigint NOT NULL,
    capacity_mb bigint NOT NULL,
    -- Its people were told it is nearly full, and not since it was less so.
    alerted boolean DEFAULT false NOT NULL,
    CONSTRAINT pk_observability_volumes PRIMARY KEY (volume_id),
    CONSTRAINT fk_observability_volumes_volume_id_volumes FOREIGN KEY (volume_id) REFERENCES volumes (id) ON DELETE CASCADE,
    CONSTRAINT fk_observability_volumes_worker_id_workers FOREIGN KEY (worker_id) REFERENCES workers (id) ON DELETE CASCADE
);

CREATE TABLE observability_nodes (
    worker_id uuid NOT NULL,
    name varchar(253) NOT NULL,
    at timestamptz NOT NULL,
    cpu_m bigint NOT NULL,
    memory_mb bigint NOT NULL,
    allocatable_cpu_m bigint NOT NULL,
    allocatable_memory_mb bigint NOT NULL,
    CONSTRAINT pk_observability_nodes PRIMARY KEY (worker_id, name),
    CONSTRAINT fk_observability_nodes_worker_id_workers FOREIGN KEY (worker_id) REFERENCES workers (id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE observability_nodes;
DROP TABLE observability_volumes;
DROP TABLE observability_workspaces;
