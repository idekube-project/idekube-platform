-- Isolate observed agent epochs per worker so a compromised agent cannot
-- inject an extreme epoch and wedge recovery for the whole installation.

-- +goose Up
ALTER TABLE workers ADD COLUMN max_agent_epoch bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE workers DROP COLUMN max_agent_epoch;
