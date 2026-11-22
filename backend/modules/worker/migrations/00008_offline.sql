-- When the platform last told that a worker went silent: once for each time
-- it does, as it is next heard from after that.

-- +goose Up
ALTER TABLE workers ADD COLUMN offline_told_at timestamptz;

-- +goose Down
ALTER TABLE workers DROP COLUMN offline_told_at;
