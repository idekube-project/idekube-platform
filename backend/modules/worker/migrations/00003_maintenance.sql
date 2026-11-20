-- What tells this installation's state from an earlier one: an id kept with
-- the data, and an epoch that only ever grows while the database does. An
-- agent that sees an epoch lower than one it saw before knows the database
-- was restored, and holds its cluster as it is. A worker may also be put in
-- maintenance by hand, e.g. before a restore.

-- +goose Up
CREATE TABLE worker_state (
    one boolean PRIMARY KEY DEFAULT true CHECK (one),
    installation_id uuid NOT NULL DEFAULT gen_random_uuid(),
    epoch bigint NOT NULL DEFAULT 1
);
INSERT INTO worker_state DEFAULT VALUES;

ALTER TABLE workers DROP CONSTRAINT ck_workers_state;
ALTER TABLE workers ADD CONSTRAINT ck_workers_state CHECK (state IN ('active', 'cordoned', 'maintenance'));
-- Why the worker is in maintenance, when it was not put there by hand.
ALTER TABLE workers ADD COLUMN maintenance_reason text NOT NULL DEFAULT '';
-- When an administrator last asked its agents to leave maintenance.
ALTER TABLE workers ADD COLUMN resumed_at timestamptz;

-- Why the agent holds its cluster as it is; empty when it does not.
ALTER TABLE worker_agents ADD COLUMN maintenance text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE worker_agents DROP COLUMN maintenance;
ALTER TABLE workers DROP COLUMN resumed_at;
ALTER TABLE workers DROP COLUMN maintenance_reason;
UPDATE workers SET state = 'cordoned' WHERE state = 'maintenance';
ALTER TABLE workers DROP CONSTRAINT ck_workers_state;
ALTER TABLE workers ADD CONSTRAINT ck_workers_state CHECK (state IN ('active', 'cordoned'));
DROP TABLE worker_state;
