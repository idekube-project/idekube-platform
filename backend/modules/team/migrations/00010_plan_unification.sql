-- Plan unification: cascade plan-owned credit schedules, add temporary plan
-- overrides, and record temporary plan request expiration.

-- +goose Up
ALTER TABLE credit_schedules DROP CONSTRAINT fk_credit_schedules_target_plan_id_team_plans;
ALTER TABLE credit_schedules ADD CONSTRAINT fk_credit_schedules_target_plan_id_team_plans
    FOREIGN KEY (target_plan_id) REFERENCES team_plans (id) ON DELETE CASCADE;

CREATE INDEX ix_credit_schedules_target_plan_id
    ON credit_schedules (target_plan_id)
    WHERE target_plan_id IS NOT NULL;

CREATE TABLE team_plan_overrides (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    team_id uuid NOT NULL,
    plan_id uuid,
    plan_name varchar(64) DEFAULT '' NOT NULL,
    note text DEFAULT '' NOT NULL,
    starts_at timestamptz DEFAULT now() NOT NULL,
    expires_at timestamptz NOT NULL,
    status varchar(16) DEFAULT 'active' NOT NULL,
    created_by uuid,
    created_name varchar(128) DEFAULT 'system' NOT NULL,
    ended_by uuid,
    ended_name varchar(128) DEFAULT '' NOT NULL,
    ended_at timestamptz,
    request_id uuid,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_team_plan_overrides PRIMARY KEY (id),
    CONSTRAINT ck_team_plan_overrides_status CHECK (status IN ('active', 'expired', 'revoked')),
    CONSTRAINT ck_team_plan_overrides_window CHECK (expires_at > starts_at),
    CONSTRAINT fk_team_plan_overrides_team_id_teams FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE,
    CONSTRAINT fk_team_plan_overrides_plan_id_team_plans FOREIGN KEY (plan_id) REFERENCES team_plans (id) ON DELETE SET NULL,
    CONSTRAINT fk_team_plan_overrides_created_by_users FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_team_plan_overrides_ended_by_users FOREIGN KEY (ended_by) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_team_plan_overrides_request_id_team_requests FOREIGN KEY (request_id) REFERENCES team_requests (id) ON DELETE SET NULL
);

CREATE UNIQUE INDEX uq_team_plan_overrides_active ON team_plan_overrides (team_id) WHERE status = 'active';
CREATE INDEX ix_team_plan_overrides_due ON team_plan_overrides (expires_at, team_id) WHERE status = 'active';
CREATE INDEX ix_team_plan_overrides_plan_active ON team_plan_overrides (plan_id) WHERE status = 'active' AND plan_id IS NOT NULL;
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON team_plan_overrides FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

ALTER TABLE team_requests ADD COLUMN plan_expires_at timestamptz;

-- Allow ON DELETE SET NULL on team_requests.plan_id when a previously requested plan is deleted.
ALTER TABLE team_requests DROP CONSTRAINT ck_team_requests_kind;
ALTER TABLE team_requests ADD CONSTRAINT ck_team_requests_kind CHECK (
    kind = 'plan'
    OR (kind = 'quota' AND (quota IS NOT NULL OR max_owned_teams IS NOT NULL))
    OR (kind = 'credits' AND credits > 0)
);

-- +goose Down
ALTER TABLE team_requests DROP CONSTRAINT ck_team_requests_kind;
ALTER TABLE team_requests ADD CONSTRAINT ck_team_requests_kind CHECK (
    (kind = 'plan' AND plan_id IS NOT NULL)
    OR (kind = 'quota' AND (quota IS NOT NULL OR max_owned_teams IS NOT NULL))
    OR (kind = 'credits' AND credits > 0)
);

ALTER TABLE team_requests DROP COLUMN plan_expires_at;

DROP TRIGGER touch_updated_at ON team_plan_overrides;
DROP INDEX ix_team_plan_overrides_plan_active;
DROP INDEX ix_team_plan_overrides_due;
DROP INDEX uq_team_plan_overrides_active;
DROP TABLE team_plan_overrides;

DROP INDEX ix_credit_schedules_target_plan_id;
ALTER TABLE credit_schedules DROP CONSTRAINT fk_credit_schedules_target_plan_id_team_plans;
ALTER TABLE credit_schedules ADD CONSTRAINT fk_credit_schedules_target_plan_id_team_plans
    FOREIGN KEY (target_plan_id) REFERENCES team_plans (id) ON DELETE RESTRICT;
