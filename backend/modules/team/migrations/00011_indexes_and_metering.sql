-- Missing FK indexes, active-team plan/metering indexes, idle-team metering
-- cadence flag, and partial retention pruning indexes.

-- +goose Up
ALTER TABLE teams ADD COLUMN metered_idle boolean DEFAULT false NOT NULL;

CREATE INDEX ix_teams_meter_active ON teams (metered_at) WHERE NOT metered_idle;
CREATE INDEX ix_teams_meter_idle ON teams (metered_at) WHERE metered_idle;
CREATE INDEX ix_teams_active_plan_id ON teams (plan_id, id) WHERE status = 'active';

CREATE INDEX ix_team_plan_overrides_plan_active_team
    ON team_plan_overrides (plan_id, team_id)
    WHERE status = 'active' AND plan_id IS NOT NULL;

CREATE INDEX ix_team_requests_team_id_created_at ON team_requests (team_id, created_at DESC);
CREATE INDEX ix_team_requests_plan_id ON team_requests (plan_id) WHERE plan_id IS NOT NULL;
CREATE INDEX ix_team_requests_requested_by ON team_requests (requested_by) WHERE requested_by IS NOT NULL;
CREATE INDEX ix_team_requests_decided_by ON team_requests (decided_by) WHERE decided_by IS NOT NULL;
CREATE INDEX ix_team_requests_terminal_prune ON team_requests (coalesce(decided_at, created_at), id) WHERE status <> 'pending';

CREATE INDEX ix_team_invitations_invited_by ON team_invitations (invited_by) WHERE invited_by IS NOT NULL;

CREATE INDEX ix_team_quota_overrides_created_by ON team_quota_overrides (created_by) WHERE created_by IS NOT NULL;
CREATE INDEX ix_team_quota_overrides_ended_by ON team_quota_overrides (ended_by) WHERE ended_by IS NOT NULL;
CREATE INDEX ix_team_quota_overrides_request_id ON team_quota_overrides (request_id) WHERE request_id IS NOT NULL;
CREATE INDEX ix_team_quota_overrides_ended_prune ON team_quota_overrides (coalesce(ended_at, expires_at), id) WHERE status <> 'active';

CREATE INDEX ix_team_plan_overrides_created_by ON team_plan_overrides (created_by) WHERE created_by IS NOT NULL;
CREATE INDEX ix_team_plan_overrides_ended_by ON team_plan_overrides (ended_by) WHERE ended_by IS NOT NULL;
CREATE INDEX ix_team_plan_overrides_request_id ON team_plan_overrides (request_id) WHERE request_id IS NOT NULL;
CREATE INDEX ix_team_plan_overrides_ended_prune ON team_plan_overrides (coalesce(ended_at, expires_at), id) WHERE status <> 'active';

CREATE INDEX ix_credit_schedules_target_team_id ON credit_schedules (target_team_id) WHERE target_team_id IS NOT NULL;
CREATE INDEX ix_credit_schedules_created_by ON credit_schedules (created_by) WHERE created_by IS NOT NULL;

-- +goose Down
DROP INDEX ix_credit_schedules_created_by;
DROP INDEX ix_credit_schedules_target_team_id;

DROP INDEX ix_team_plan_overrides_ended_prune;
DROP INDEX ix_team_plan_overrides_request_id;
DROP INDEX ix_team_plan_overrides_ended_by;
DROP INDEX ix_team_plan_overrides_created_by;

DROP INDEX ix_team_quota_overrides_ended_prune;
DROP INDEX ix_team_quota_overrides_request_id;
DROP INDEX ix_team_quota_overrides_ended_by;
DROP INDEX ix_team_quota_overrides_created_by;

DROP INDEX ix_team_invitations_invited_by;

DROP INDEX ix_team_requests_terminal_prune;
DROP INDEX ix_team_requests_decided_by;
DROP INDEX ix_team_requests_requested_by;
DROP INDEX ix_team_requests_plan_id;
DROP INDEX ix_team_requests_team_id_created_at;

DROP INDEX ix_team_plan_overrides_plan_active_team;

DROP INDEX ix_teams_active_plan_id;
DROP INDEX ix_teams_meter_idle;
DROP INDEX ix_teams_meter_active;

ALTER TABLE teams DROP COLUMN metered_idle;
