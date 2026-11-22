-- What a worker's cluster holds that another worker's agent made, as its
-- agents last said: an agent enrolled anew over a cluster an earlier
-- worker ran leaves those objects alone, and an administrator is shown them.

-- +goose Up
ALTER TABLE workers ADD COLUMN strangers jsonb DEFAULT '[]' NOT NULL;

-- +goose Down
ALTER TABLE workers DROP COLUMN strangers;
