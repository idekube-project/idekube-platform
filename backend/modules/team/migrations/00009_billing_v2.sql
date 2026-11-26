-- Billing v2: flexible expiration on requests, temporary quota overrides,
-- unlimited cron-scheduled credit grants, and wider ledger idempotency keys.

-- +goose Up

-- contract: widen credit_ledger.key from varchar(64) to varchar(128) for cron schedule idempotency keys; backward-compatible expansion.
ALTER TABLE credit_ledger ALTER COLUMN key TYPE varchar(128);

-- Allow flexible credit expiration and temporary quota overrides on requests.
ALTER TABLE team_requests DROP CONSTRAINT ck_team_requests_credit_validity;
ALTER TABLE team_requests ADD COLUMN quota_expires_at timestamptz;

CREATE TABLE team_quota_overrides (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    team_id uuid NOT NULL,
    quota jsonb,
    max_owned_teams integer,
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
    CONSTRAINT pk_team_quota_overrides PRIMARY KEY (id),
    CONSTRAINT ck_team_quota_overrides_max_owned_teams CHECK (max_owned_teams IS NULL OR max_owned_teams >= 0),
    CONSTRAINT ck_team_quota_overrides_status CHECK (status IN ('active', 'expired', 'revoked')),
    CONSTRAINT ck_team_quota_overrides_window CHECK (expires_at > starts_at),
    CONSTRAINT ck_team_quota_overrides_payload CHECK (quota IS NOT NULL OR max_owned_teams IS NOT NULL),
    CONSTRAINT fk_team_quota_overrides_team_id_teams FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE,
    CONSTRAINT fk_team_quota_overrides_created_by_users FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_team_quota_overrides_ended_by_users FOREIGN KEY (ended_by) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_team_quota_overrides_request_id_team_requests FOREIGN KEY (request_id) REFERENCES team_requests (id) ON DELETE SET NULL
);

CREATE UNIQUE INDEX uq_team_quota_overrides_active ON team_quota_overrides (team_id) WHERE status = 'active';
CREATE INDEX ix_team_quota_overrides_due ON team_quota_overrides (expires_at, team_id) WHERE status = 'active';
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON team_quota_overrides FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TABLE credit_schedules (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name varchar(128) NOT NULL,
    description text DEFAULT '' NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    target_kind varchar(16) NOT NULL,
    target_team_id uuid,
    target_plan_id uuid,
    cron_expr varchar(128) NOT NULL,
    timezone varchar(64) DEFAULT 'UTC' NOT NULL,
    credits bigint NOT NULL,
    validity_spec varchar(32) DEFAULT '' NOT NULL,
    note text DEFAULT '' NOT NULL,
    next_run_at timestamptz,
    last_slot_at timestamptz,
    last_run_at timestamptz,
    last_granted_teams integer DEFAULT 0 NOT NULL,
    last_error text DEFAULT '' NOT NULL,
    created_by uuid,
    created_name varchar(128) DEFAULT '' NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_credit_schedules PRIMARY KEY (id),
    CONSTRAINT ck_credit_schedules_credits CHECK (credits > 0),
    CONSTRAINT ck_credit_schedules_target_kind CHECK (target_kind IN ('team', 'plan', 'all_personal', 'all_shared', 'all_teams')),
    CONSTRAINT ck_credit_schedules_target CHECK (
        (target_kind = 'team' AND target_team_id IS NOT NULL AND target_plan_id IS NULL)
        OR (target_kind = 'plan' AND target_plan_id IS NOT NULL AND target_team_id IS NULL)
        OR (target_kind IN ('all_personal', 'all_shared', 'all_teams') AND target_team_id IS NULL AND target_plan_id IS NULL)
    ),
    CONSTRAINT fk_credit_schedules_target_team_id_teams FOREIGN KEY (target_team_id) REFERENCES teams (id) ON DELETE CASCADE,
    CONSTRAINT fk_credit_schedules_target_plan_id_team_plans FOREIGN KEY (target_plan_id) REFERENCES team_plans (id) ON DELETE RESTRICT,
    CONSTRAINT fk_credit_schedules_created_by_users FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE SET NULL
);

CREATE INDEX ix_credit_schedules_due ON credit_schedules (next_run_at) WHERE enabled AND next_run_at IS NOT NULL;
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON credit_schedules FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
DROP TRIGGER touch_updated_at ON credit_schedules;
DROP INDEX ix_credit_schedules_due;
DROP TABLE credit_schedules;

DROP TRIGGER touch_updated_at ON team_quota_overrides;
DROP INDEX ix_team_quota_overrides_due;
DROP INDEX uq_team_quota_overrides_active;
DROP TABLE team_quota_overrides;

ALTER TABLE team_requests DROP COLUMN quota_expires_at;
ALTER TABLE team_requests ADD CONSTRAINT ck_team_requests_credit_validity
    CHECK (credit_validity IS NULL OR credit_validity IN ('permanent', '7d', '1m'));

ALTER TABLE credit_ledger ALTER COLUMN key TYPE varchar(64);
