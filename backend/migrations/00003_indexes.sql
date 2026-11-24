-- Indexes for job listings, job status counts, job pruning, and audit action prefix search.

-- +goose Up
CREATE INDEX ix_jobs_status_id ON jobs (status, id DESC);
CREATE INDEX ix_jobs_kind_id ON jobs (kind, id DESC);
CREATE INDEX ix_jobs_finished_at_done ON jobs (finished_at) WHERE finished_at IS NOT NULL;
CREATE INDEX ix_audit_logs_action_pattern ON audit_logs (action text_pattern_ops);

-- +goose Down
DROP INDEX ix_audit_logs_action_pattern;
DROP INDEX ix_jobs_finished_at_done;
DROP INDEX ix_jobs_kind_id;
DROP INDEX ix_jobs_status_id;
