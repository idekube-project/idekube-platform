-- Priority lanes for the job queue so critical maintenance and transactional
-- work is claimed ahead of bulk event and announcement bursts.

-- +goose Up
ALTER TABLE jobs ADD COLUMN priority smallint NOT NULL DEFAULT 0;
CREATE INDEX ix_jobs_due_priority ON jobs (priority DESC, run_at ASC) WHERE (status = 'queued');

-- +goose Down
DROP INDEX ix_jobs_due_priority;
ALTER TABLE jobs DROP COLUMN priority;
