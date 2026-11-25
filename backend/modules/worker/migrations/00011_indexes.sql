-- Speed up offline worker detection and per-agent log queries.

-- +goose Up
CREATE INDEX ix_workers_seen_at ON workers (seen_at);
CREATE INDEX ix_worker_agent_logs_worker_instance_at ON worker_agent_logs (worker_id, instance, at DESC, id DESC);

-- +goose Down
DROP INDEX ix_worker_agent_logs_worker_instance_at;
DROP INDEX ix_workers_seen_at;
