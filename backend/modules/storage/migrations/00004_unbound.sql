-- A volume may wait for the first workspace that mounts it to say which
-- worker it goes to: until then it has none, and nothing in any cluster.

-- +goose Up
ALTER TABLE volumes ALTER COLUMN worker_id DROP NOT NULL;
ALTER TABLE volumes DROP CONSTRAINT ck_volumes_phase;
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_phase
    CHECK (phase IN ('unbound', 'pending', 'ready', 'failed', 'deleting'));
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_unbound CHECK ((phase = 'unbound') = (worker_id IS NULL));

-- +goose Down
DELETE FROM volumes WHERE worker_id IS NULL;
ALTER TABLE volumes DROP CONSTRAINT ck_volumes_unbound;
ALTER TABLE volumes DROP CONSTRAINT ck_volumes_phase;
ALTER TABLE volumes ADD CONSTRAINT ck_volumes_phase CHECK (phase IN ('pending', 'ready', 'failed', 'deleting'));
ALTER TABLE volumes ALTER COLUMN worker_id SET NOT NULL;
