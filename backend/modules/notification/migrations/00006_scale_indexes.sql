-- Indexes for notification rate-limit cleanup and announcement author lookups.

-- +goose Up
CREATE INDEX ix_notification_sends_at ON notification_sends (at);
CREATE INDEX ix_notification_announcements_author_id ON notification_announcements (author_id) WHERE author_id IS NOT NULL;

-- +goose Down
DROP INDEX ix_notification_announcements_author_id;
DROP INDEX ix_notification_sends_at;
