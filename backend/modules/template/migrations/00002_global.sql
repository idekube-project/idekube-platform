-- A template of no team is the platform's own: everyone may use it once it
-- publishes a revision, and those who manage templates keep it.

-- +goose Up
ALTER TABLE templates ALTER COLUMN team_id DROP NOT NULL;

-- +goose Down
DELETE FROM templates WHERE team_id IS NULL;
ALTER TABLE templates ALTER COLUMN team_id SET NOT NULL;
