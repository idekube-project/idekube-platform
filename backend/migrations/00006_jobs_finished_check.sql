-- +goose Up
ALTER TABLE jobs ADD CONSTRAINT ck_jobs_finished
    CHECK ((status IN ('succeeded', 'failed', 'cancelled')) = (finished_at IS NOT NULL)) NOT VALID;

-- +goose Down
ALTER TABLE jobs DROP CONSTRAINT IF EXISTS ck_jobs_finished;
