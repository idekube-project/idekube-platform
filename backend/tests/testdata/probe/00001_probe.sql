-- +goose Up
-- What the probe plugin holds: while any is left, it refuses to turn off.
CREATE TABLE probe_holds (
    id serial PRIMARY KEY
);
-- What the plugins' handlers heard.
CREATE TABLE probe_heard (
    handler text NOT NULL,
    event_id text NOT NULL,
    type text NOT NULL,
    target text NOT NULL,
    PRIMARY KEY (handler, event_id)
);
CREATE TABLE probe_notes (
    workspace_id varchar(16) NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    note text NOT NULL
);

-- +goose Down
DROP TABLE probe_notes;
DROP TABLE probe_heard;
DROP TABLE probe_holds;
