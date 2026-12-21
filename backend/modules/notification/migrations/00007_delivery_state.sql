-- +goose Up
ALTER TABLE notification_inbox
    ADD COLUMN email_status varchar(16) NOT NULL DEFAULT 'none';

UPDATE notification_inbox
SET email_status = CASE
    WHEN email_due THEN 'pending'
    WHEN emailed_at IS NOT NULL THEN 'sent'
    WHEN email_error <> '' THEN 'failed'
    ELSE 'none'
END;

ALTER TABLE notification_inbox
    ADD CONSTRAINT ck_notification_inbox_email_status
    CHECK (email_status IN ('none', 'pending', 'sent', 'failed'));

ALTER TABLE notification_announcements
    ADD COLUMN status varchar(16) NOT NULL DEFAULT 'sent';

ALTER TABLE notification_announcements
    ADD CONSTRAINT ck_notification_announcements_status
    CHECK (status IN ('pending', 'delivering', 'sent'));

-- +goose Down
ALTER TABLE notification_announcements DROP CONSTRAINT ck_notification_announcements_status;
ALTER TABLE notification_announcements DROP COLUMN status;
ALTER TABLE notification_inbox DROP CONSTRAINT ck_notification_inbox_email_status;
ALTER TABLE notification_inbox DROP COLUMN email_status;
