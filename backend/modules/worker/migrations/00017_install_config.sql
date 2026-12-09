-- Persist non-secret enrollment configuration on workers so operators can
-- revisit, edit, and regenerate Helm commands, values.yaml, and kubectl
-- manifests without rotating the worker token.

-- +goose Up
ALTER TABLE workers ADD COLUMN install_config jsonb NOT NULL DEFAULT '{}'::jsonb;

-- +goose Down
ALTER TABLE workers DROP COLUMN install_config;
