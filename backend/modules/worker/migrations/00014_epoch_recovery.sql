-- Record the highest epoch any agent of the installation has reported so
-- resuming a worker after a database restore advances past it cleanly, and
-- index agent logs by timestamp for bounded log trimming.

-- +goose Up
ALTER TABLE worker_state ADD COLUMN max_agent_epoch bigint NOT NULL DEFAULT 0;
CREATE INDEX ix_worker_agent_logs_at ON worker_agent_logs (at);

-- +goose Down
DROP INDEX ix_worker_agent_logs_at;
ALTER TABLE worker_state DROP COLUMN max_agent_epoch;
