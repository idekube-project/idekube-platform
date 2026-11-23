-- What went out over the last minute, by channel, so that no minute sends
-- more than the settings allow, however often the senders run.

-- +goose Up
CREATE TABLE notification_sends (
    id bigint GENERATED ALWAYS AS IDENTITY,
    channel varchar(16) NOT NULL,
    at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_notification_sends PRIMARY KEY (id),
    CONSTRAINT ck_notification_sends_channel CHECK (channel IN ('email', 'webhook'))
);

CREATE INDEX ix_notification_sends_channel_at ON notification_sends (channel, at);

-- +goose Down
DROP TABLE notification_sends;
