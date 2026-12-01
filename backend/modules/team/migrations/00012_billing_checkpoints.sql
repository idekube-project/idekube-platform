-- Track settlement checkpoint timestamp on teams and index active-team
-- metering lag for O(1) oldest-lag lookups.

-- +goose Up
ALTER TABLE teams ADD COLUMN settled_at timestamptz;

CREATE INDEX ix_teams_active_metered_at ON teams (metered_at)
    WHERE status = 'active' AND NOT metered_idle;

-- +goose Down
DROP INDEX ix_teams_active_metered_at;
ALTER TABLE teams DROP COLUMN settled_at;
