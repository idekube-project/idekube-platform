-- Plans: presets of a quota and a credit policy that billing administrators
-- make and give teams, and the requests teams make for more.

-- +goose Up
CREATE TABLE team_plans (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name varchar(64) NOT NULL,
    description text DEFAULT '' NOT NULL,
    -- Null takes the platform's default for the team's kind.
    quota jsonb,
    credit_policy jsonb,
    -- The kind of team that has it unless given another: one plan each.
    default_for varchar(16),
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_team_plans PRIMARY KEY (id),
    CONSTRAINT uq_team_plans_name UNIQUE (name),
    CONSTRAINT ck_team_plans_default_for CHECK (default_for IN ('personal', 'shared'))
);
CREATE UNIQUE INDEX uq_team_plans_default_for ON team_plans (default_for) WHERE default_for IS NOT NULL;
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON team_plans FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- A team without a plan of its own has the default plan of its kind.
ALTER TABLE teams ADD COLUMN plan_id uuid;
ALTER TABLE teams ADD CONSTRAINT fk_teams_plan_id_team_plans FOREIGN KEY (plan_id) REFERENCES team_plans (id);
CREATE INDEX ix_teams_plan_id ON teams (plan_id) WHERE plan_id IS NOT NULL;

-- What a team asks for: another plan, a quota of its own, or credits. One
-- waits for a decision at a time; what is decided is kept as a record.
CREATE TABLE team_requests (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    team_id uuid NOT NULL,
    kind varchar(16) NOT NULL,
    plan_id uuid,
    quota jsonb,
    credits bigint,
    reason text DEFAULT '' NOT NULL,
    status varchar(16) DEFAULT 'pending' NOT NULL,
    requested_by uuid,
    requested_by_name varchar(64) NOT NULL,
    decided_by uuid,
    decided_by_name varchar(64) DEFAULT '' NOT NULL,
    note text DEFAULT '' NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    decided_at timestamptz,
    CONSTRAINT pk_team_requests PRIMARY KEY (id),
    CONSTRAINT ck_team_requests_kind CHECK (
        (kind = 'plan' AND plan_id IS NOT NULL) OR (kind = 'quota' AND quota IS NOT NULL)
        OR (kind = 'credits' AND credits > 0)
    ),
    CONSTRAINT ck_team_requests_status CHECK (status IN ('pending', 'approved', 'rejected', 'withdrawn')),
    CONSTRAINT fk_team_requests_team_id_teams FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE,
    CONSTRAINT fk_team_requests_plan_id_team_plans FOREIGN KEY (plan_id) REFERENCES team_plans (id) ON DELETE SET NULL,
    CONSTRAINT fk_team_requests_requested_by_users FOREIGN KEY (requested_by) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_team_requests_decided_by_users FOREIGN KEY (decided_by) REFERENCES users (id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX uq_team_requests_pending ON team_requests (team_id) WHERE status = 'pending';
CREATE INDEX ix_team_requests_status_created_at ON team_requests (status, created_at);

-- +goose Down
DROP TABLE team_requests;
ALTER TABLE teams DROP COLUMN plan_id;
DROP TABLE team_plans;
