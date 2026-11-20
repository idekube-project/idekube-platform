-- The agents of each worker, one row per instance: which of its links is
-- current and held by which replica, and how it last fared. A newer link of
-- an instance replaces the older, on whatever replica that one is held.

-- +goose Up
CREATE TABLE worker_agents (
    worker_id uuid NOT NULL REFERENCES workers (id) ON DELETE CASCADE,
    instance varchar(128) NOT NULL,
    -- The current link; the nil UUID before one was accepted.
    session uuid NOT NULL,
    replica varchar(253) NOT NULL DEFAULT '',
    version varchar(64) NOT NULL DEFAULT '',
    protocol integer NOT NULL DEFAULT 0,
    boot varchar(64) NOT NULL DEFAULT '',
    connected_at timestamptz,
    seen_at timestamptz,
    disconnected_at timestamptz,
    -- Why the agent was last refused, e.g. a protocol this release does not speak.
    last_error text NOT NULL DEFAULT '',
    last_error_at timestamptz,
    PRIMARY KEY (worker_id, instance)
);

-- +goose Down
DROP TABLE worker_agents;
