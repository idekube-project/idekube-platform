-- +goose Up
CREATE INDEX ix_analysis_minutes_user_id ON analysis_minutes (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX ix_analysis_minutes_team_id ON analysis_minutes (team_id) WHERE team_id IS NOT NULL;
CREATE INDEX ix_analysis_minutes_template_id ON analysis_minutes (template_id) WHERE template_id IS NOT NULL;
CREATE INDEX ix_analysis_events_user_id ON analysis_events (user_id) WHERE user_id IS NOT NULL;

-- +goose Down
DROP INDEX ix_analysis_events_user_id;
DROP INDEX ix_analysis_minutes_template_id;
DROP INDEX ix_analysis_minutes_team_id;
DROP INDEX ix_analysis_minutes_user_id;
