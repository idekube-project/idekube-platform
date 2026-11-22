-- What a worker's cluster lacks for the workspaces meant to run on it, as
-- its inventory last said; empty when nothing.

-- +goose Up
ALTER TABLE workers ADD COLUMN shortfall varchar(256) DEFAULT '' NOT NULL;

-- +goose Down
ALTER TABLE workers DROP COLUMN shortfall;
