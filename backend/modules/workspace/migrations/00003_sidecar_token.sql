-- What only a workspace's sidecar and its worker's agent hold, drawn at every
-- start like the access token: the agent configures the sidecar with it,
-- which no shell of the workspace can do, as none can read it.

-- +goose Up
ALTER TABLE workspaces ADD COLUMN sidecar_token varchar(64) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE workspaces DROP COLUMN sidecar_token;
