-- Per-plan, per-personal-team, and per-request limits on how many shared
-- teams an account may own. NULL inherits the plan or platform default.

-- +goose Up
ALTER TABLE teams ADD COLUMN max_owned_teams integer;
ALTER TABLE teams ADD CONSTRAINT ck_teams_max_owned_teams CHECK (max_owned_teams IS NULL OR max_owned_teams >= 0);

ALTER TABLE team_plans ADD COLUMN max_owned_teams integer;
ALTER TABLE team_plans ADD CONSTRAINT ck_team_plans_max_owned_teams CHECK (max_owned_teams IS NULL OR max_owned_teams >= 0);

ALTER TABLE team_requests ADD COLUMN max_owned_teams integer;
ALTER TABLE team_requests ADD CONSTRAINT ck_team_requests_max_owned_teams CHECK (max_owned_teams IS NULL OR max_owned_teams >= 0);

-- Quota requests may ask for a resource quota, a higher max_owned_teams on a personal team, or both.
ALTER TABLE team_requests DROP CONSTRAINT ck_team_requests_kind;
ALTER TABLE team_requests ADD CONSTRAINT ck_team_requests_kind CHECK (
    (kind = 'plan' AND plan_id IS NOT NULL)
    OR (kind = 'quota' AND (quota IS NOT NULL OR max_owned_teams IS NOT NULL))
    OR (kind = 'credits' AND credits > 0)
);

-- +goose Down
ALTER TABLE team_requests DROP CONSTRAINT ck_team_requests_kind;
ALTER TABLE team_requests ADD CONSTRAINT ck_team_requests_kind CHECK (
    (kind = 'plan' AND plan_id IS NOT NULL)
    OR (kind = 'quota' AND quota IS NOT NULL)
    OR (kind = 'credits' AND credits > 0)
);
ALTER TABLE team_requests DROP COLUMN max_owned_teams;
ALTER TABLE team_plans DROP COLUMN max_owned_teams;
ALTER TABLE teams DROP COLUMN max_owned_teams;
