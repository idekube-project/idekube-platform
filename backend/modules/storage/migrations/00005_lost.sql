-- A volume that was ready once holds data: when its claim is gone from its
-- worker's cluster, it is lost, and not claimed again empty unless someone
-- asks for that.

-- +goose Up
ALTER TABLE volumes ADD COLUMN bound_at timestamptz;
UPDATE volumes SET bound_at = updated_at WHERE phase = 'ready';
ALTER TABLE volumes DROP CONSTRAINT ck_volumes_phase;
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_phase
    CHECK (phase IN ('unbound', 'pending', 'ready', 'failed', 'lost', 'deleting'));

-- +goose Down
UPDATE volumes SET phase = 'failed' WHERE phase = 'lost';
ALTER TABLE volumes DROP CONSTRAINT ck_volumes_phase;
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_phase
    CHECK (phase IN ('unbound', 'pending', 'ready', 'failed', 'deleting'));
ALTER TABLE volumes DROP COLUMN bound_at;
