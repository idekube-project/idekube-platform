-- Add a persistent restore fence independent of the minute-granularity epoch
-- counter so any database restore deterministically fences every worker and
-- agent that observed pre-restore state.

-- +goose Up
ALTER TABLE worker_state ADD COLUMN restore_id uuid NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE workers ADD COLUMN resumed_restore_id uuid;

-- +goose Down
ALTER TABLE workers DROP COLUMN resumed_restore_id;
ALTER TABLE worker_state DROP COLUMN restore_id;
