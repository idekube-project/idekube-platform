-- What people do on the platform, kept day by day for those who study it.
-- It outlives the workspaces it counts: their rows are copied, not
-- referenced, and people, teams and templates that go leave it anonymous.

-- +goose Up
-- Sign-ins and starts, once per event.
CREATE TABLE analysis_events (
    id varchar(256) NOT NULL,
    day date NOT NULL,
    user_id uuid,
    kind varchar(32) NOT NULL,
    CONSTRAINT pk_analysis_events PRIMARY KEY (id),
    CONSTRAINT fk_analysis_events_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE SET NULL
);
CREATE INDEX ix_analysis_events_day ON analysis_events (day);

-- The samples taken, each counted once however often its job runs.
CREATE TABLE analysis_samples (
    slot timestamptz NOT NULL,
    CONSTRAINT pk_analysis_samples PRIMARY KEY (slot)
);

-- How long each workspace ran, and was used, each day.
CREATE TABLE analysis_minutes (
    day date NOT NULL,
    workspace_id varchar(16) NOT NULL,
    user_id uuid,
    team_id uuid,
    template_id uuid,
    running_minutes integer DEFAULT 0 NOT NULL,
    active_minutes integer DEFAULT 0 NOT NULL,
    CONSTRAINT pk_analysis_minutes PRIMARY KEY (day, workspace_id),
    CONSTRAINT fk_analysis_minutes_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_analysis_minutes_team_id_teams FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE SET NULL,
    CONSTRAINT fk_analysis_minutes_template_id_templates FOREIGN KEY (template_id) REFERENCES templates (id) ON DELETE SET NULL
);

-- +goose Down
DROP TABLE analysis_minutes;
DROP TABLE analysis_samples;
DROP TABLE analysis_events;
