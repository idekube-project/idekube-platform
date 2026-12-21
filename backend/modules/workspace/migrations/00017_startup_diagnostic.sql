-- +goose Up
ALTER TABLE workspaces ADD COLUMN startup_diagnostic varchar(500) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE workspaces DROP COLUMN startup_diagnostic;
