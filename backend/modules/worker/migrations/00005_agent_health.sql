-- How each agent fares, and what it logged lately, for administrators to see
-- without going to its cluster.

-- +goose Up
ALTER TABLE worker_agents ADD COLUMN unready text NOT NULL DEFAULT '';
ALTER TABLE worker_agents ADD COLUMN synced_at timestamptz;

CREATE TABLE worker_agent_logs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    worker_id uuid NOT NULL REFERENCES workers (id) ON DELETE CASCADE,
    instance varchar(128) NOT NULL,
    at timestamptz NOT NULL,
    level varchar(8) NOT NULL,
    message text NOT NULL
);
CREATE INDEX ix_worker_agent_logs_worker_id_at ON worker_agent_logs (worker_id, at DESC);

-- +goose Down
DROP TABLE worker_agent_logs;
ALTER TABLE worker_agents DROP COLUMN synced_at;
ALTER TABLE worker_agents DROP COLUMN unready;
