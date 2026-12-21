-- +goose Up
ALTER TABLE team_quota_overrides
    ADD CONSTRAINT ck_team_quota_overrides_ended
    CHECK ((status = 'active') = (ended_at IS NULL)) NOT VALID;

ALTER TABLE team_plan_overrides
    ADD CONSTRAINT ck_team_plan_overrides_ended
    CHECK ((status = 'active') = (ended_at IS NULL)) NOT VALID;

ALTER TABLE credit_schedules
    ADD COLUMN status varchar(16) NOT NULL DEFAULT 'active';

UPDATE credit_schedules
SET status = CASE
    WHEN NOT enabled THEN 'disabled'
    WHEN next_run_at IS NULL THEN 'error'
    ELSE 'active'
END;

ALTER TABLE credit_schedules
    ADD CONSTRAINT ck_credit_schedules_status
    CHECK (status IN ('active', 'disabled', 'error'));

-- +goose Down
ALTER TABLE credit_schedules DROP CONSTRAINT ck_credit_schedules_status;
ALTER TABLE credit_schedules DROP COLUMN status;
ALTER TABLE team_plan_overrides DROP CONSTRAINT ck_team_plan_overrides_ended;
ALTER TABLE team_quota_overrides DROP CONSTRAINT ck_team_quota_overrides_ended;
