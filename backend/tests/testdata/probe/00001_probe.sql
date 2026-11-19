-- +goose Up
-- What the probe plugin holds: while any is left, it refuses to turn off.
CREATE TABLE probe_holds (
    id serial PRIMARY KEY
);
CREATE TABLE probe_notes (
    workspace_id varchar(16) NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    note text NOT NULL
);

-- +goose Down
DROP TABLE probe_notes;
DROP TABLE probe_holds;
