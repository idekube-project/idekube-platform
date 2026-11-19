-- +goose Up
-- A keyed job that is triggered while one of its key runs is queued behind
-- it, rather than merged into it and lost: one queued and one running at most.
DROP INDEX uq_jobs_key_active;
CREATE UNIQUE INDEX uq_jobs_key_queued ON jobs (key) WHERE status = 'queued';
CREATE UNIQUE INDEX uq_jobs_key_running ON jobs (key) WHERE status = 'running';

-- +goose Down
DROP INDEX uq_jobs_key_running;
DROP INDEX uq_jobs_key_queued;
CREATE UNIQUE INDEX uq_jobs_key_active ON jobs (key) WHERE status IN ('queued', 'running');
