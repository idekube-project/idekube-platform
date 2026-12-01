-- Structured request, trace, team and delegated-client attribution on audit_logs.
-- +goose Up
ALTER TABLE audit_logs
    ADD COLUMN request_id text NOT NULL DEFAULT '',
    ADD COLUMN trace_id text NOT NULL DEFAULT '',
    ADD COLUMN team_id uuid,
    ADD COLUMN actor_client_id text NOT NULL DEFAULT '',
    ADD COLUMN end_user_subject text NOT NULL DEFAULT '';

CREATE INDEX ix_audit_logs_team_id_at ON audit_logs (team_id, at DESC, id DESC) WHERE team_id IS NOT NULL;
CREATE INDEX ix_audit_logs_target_at ON audit_logs (target, at DESC, id DESC);
CREATE INDEX ix_audit_logs_end_user_subject_at ON audit_logs (end_user_subject, at DESC, id DESC) WHERE end_user_subject <> '';

-- +goose Down
DROP INDEX ix_audit_logs_end_user_subject_at;
DROP INDEX ix_audit_logs_target_at;
DROP INDEX ix_audit_logs_team_id_at;
ALTER TABLE audit_logs
    DROP COLUMN end_user_subject,
    DROP COLUMN actor_client_id,
    DROP COLUMN team_id,
    DROP COLUMN trace_id,
    DROP COLUMN request_id;
