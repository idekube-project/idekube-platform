-- +goose Up
CREATE INDEX ix_notification_inbox_source ON notification_inbox (source);

-- +goose Down
DROP INDEX ix_notification_inbox_source;
