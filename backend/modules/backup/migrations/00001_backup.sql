-- Backups of the database, taken to the object store.

-- +goose Up
CREATE TABLE backup_runs (
    id bigint GENERATED ALWAYS AS IDENTITY,
    -- The object it is kept under; empty until it is.
    name varchar(256) DEFAULT '' NOT NULL,
    status varchar(16) DEFAULT 'running' NOT NULL,
    started_at timestamptz DEFAULT now() NOT NULL,
    finished_at timestamptz,
    bytes bigint DEFAULT 0 NOT NULL,
    tables integer DEFAULT 0 NOT NULL,
    error text DEFAULT '' NOT NULL,
    actor_name varchar(64) DEFAULT 'system' NOT NULL,
    CONSTRAINT pk_backup_runs PRIMARY KEY (id),
    CONSTRAINT ck_backup_runs_status CHECK (status IN ('running', 'done', 'failed', 'pruned'))
);
CREATE INDEX ix_backup_runs_started_at ON backup_runs (started_at DESC);

-- +goose Down
DROP TABLE backup_runs;
