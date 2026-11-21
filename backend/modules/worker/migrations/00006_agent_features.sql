-- +goose Up
-- What an agent does besides applying its kinds, each as <name>.v<n>, as it
-- said when it last connected.
ALTER TABLE worker_agents ADD COLUMN features text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE worker_agents DROP COLUMN features;
