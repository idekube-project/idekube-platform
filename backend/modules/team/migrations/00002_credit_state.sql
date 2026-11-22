-- How a team fares with its credit, as metering last found it, so that its
-- owners are told once each time it comes to run low, run out, or have its
-- storage frozen; and since when it has had none, for the grace its
-- storage is given.

-- +goose Up
ALTER TABLE teams ADD COLUMN credit_state varchar(16) DEFAULT 'ok' NOT NULL;
ALTER TABLE teams ADD CONSTRAINT ck_teams_credit_state CHECK (credit_state IN ('ok', 'low', 'exhausted', 'frozen'));
ALTER TABLE teams ADD COLUMN exhausted_at timestamptz;

-- +goose Down
ALTER TABLE teams DROP COLUMN exhausted_at;
ALTER TABLE teams DROP CONSTRAINT ck_teams_credit_state;
ALTER TABLE teams DROP COLUMN credit_state;
