-- Which agent of a worker leads the others in its cluster, and which is
-- stopping, as each last said.

-- +goose Up
ALTER TABLE worker_agents ADD COLUMN leads boolean NOT NULL DEFAULT false;
ALTER TABLE worker_agents ADD COLUMN leaving boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE worker_agents DROP COLUMN leaving;
ALTER TABLE worker_agents DROP COLUMN leads;
