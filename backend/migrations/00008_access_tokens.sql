-- +goose Up
-- Drawn at every start: the gateway adds it to every request it passes on,
-- and the workspace refuses requests without it.
ALTER TABLE workspaces ADD COLUMN access_token varchar(64) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE workspaces DROP COLUMN access_token;
