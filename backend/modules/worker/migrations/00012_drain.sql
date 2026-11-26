-- A worker in manual maintenance may be drained: its workspaces are stopped
-- and its ready volumes archived, while new placements and starts stay blocked.

-- +goose Up
ALTER TABLE workers DROP CONSTRAINT ck_workers_state;
ALTER TABLE workers ADD CONSTRAINT ck_workers_state
    CHECK (state IN ('active', 'cordoned', 'maintenance', 'draining'));
ALTER TABLE workers ADD COLUMN drain_status jsonb DEFAULT '{}' NOT NULL;

-- +goose Down
ALTER TABLE workers DROP COLUMN drain_status;
UPDATE workers SET state = 'maintenance' WHERE state = 'draining';
ALTER TABLE workers DROP CONSTRAINT ck_workers_state;
ALTER TABLE workers ADD CONSTRAINT ck_workers_state
    CHECK (state IN ('active', 'cordoned', 'maintenance'));
