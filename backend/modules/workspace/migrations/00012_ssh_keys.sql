-- Workspace-scoped OpenSSH public keys (JSON array of canonical authorized_keys lines),
-- merged with the creator's account SSH keys and pushed live to the sidecar via config_revision.

-- +goose Up
ALTER TABLE workspaces ADD COLUMN ssh_keys jsonb NOT NULL DEFAULT '[]'::jsonb;

-- +goose Down
ALTER TABLE workspaces DROP COLUMN ssh_keys;
