-- Delegated end-user subject and group attribution for workspaces created by
-- authorized service accounts (e.g. LMS integrations).

-- +goose Up
ALTER TABLE workspaces ADD COLUMN end_user_subject text DEFAULT '' NOT NULL;
ALTER TABLE workspaces ADD COLUMN group_slug text DEFAULT '' NOT NULL;

CREATE INDEX ix_workspaces_team_subject ON workspaces (team_id, end_user_subject)
    WHERE end_user_subject <> '' AND deleted_at IS NULL;

-- +goose Down
DROP INDEX ix_workspaces_team_subject;
ALTER TABLE workspaces DROP COLUMN group_slug;
ALTER TABLE workspaces DROP COLUMN end_user_subject;
