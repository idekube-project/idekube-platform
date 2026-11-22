-- How long the workspaces of a team may stay idle, as its admins set it
-- within what the platform allows: their default and their most; unset
-- takes the platform's.

-- +goose Up
CREATE TABLE workspace_idle_limits (
    team_id uuid NOT NULL,
    idle_timeout_s integer,
    idle_timeout_max_s integer,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_workspace_idle_limits PRIMARY KEY (team_id),
    CONSTRAINT ck_workspace_idle_limits_positive CHECK (idle_timeout_s >= 0 AND idle_timeout_max_s >= 0),
    CONSTRAINT fk_workspace_idle_limits_team_id_teams FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE
);

CREATE TRIGGER touch_updated_at BEFORE UPDATE ON workspace_idle_limits FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
DROP TABLE workspace_idle_limits;
