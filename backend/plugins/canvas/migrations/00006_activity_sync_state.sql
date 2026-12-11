-- +goose Up
ALTER TABLE canvas_activities
    ADD COLUMN sync_state varchar(16) NOT NULL DEFAULT 'pending',
    ADD COLUMN requested_generation bigint NOT NULL DEFAULT 1,
    ADD COLUMN synced_generation bigint NOT NULL DEFAULT 0;

UPDATE canvas_activities
SET sync_state = CASE
        WHEN state IN ('pending', 'ready', 'failed') THEN state
        ELSE 'pending'
    END,
    synced_generation = CASE WHEN state = 'ready' THEN 1 ELSE 0 END;

ALTER TABLE canvas_activities
    ADD CONSTRAINT ck_canvas_activities_sync_state CHECK (sync_state IN ('pending', 'syncing', 'ready', 'failed'));

-- +goose Down
ALTER TABLE canvas_activities
    DROP CONSTRAINT ck_canvas_activities_sync_state,
    DROP COLUMN synced_generation,
    DROP COLUMN requested_generation,
    DROP COLUMN sync_state;
