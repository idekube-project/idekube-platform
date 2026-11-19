-- +goose Up
-- The events handed to handlers lately, so that an occurrence published again,
-- e.g. a crash-looping workspace failing once more, reaches them only once.
CREATE TABLE events (
    id varchar(256) NOT NULL,
    type varchar(128) NOT NULL,
    published_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_events PRIMARY KEY (id)
);
CREATE INDEX ix_events_published_at ON events (published_at);

-- +goose Down
DROP TABLE events;
