-- +goose Up
-- What administrators announce, delivered to every recipient's inbox at once.
CREATE TABLE notification_announcements (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    author_id uuid,
    author_name varchar(64) NOT NULL,
    title varchar(200) NOT NULL,
    body text NOT NULL,
    -- {"kind": "all"} or {"kind": "teams" | "roles" | "users", "ids": [...]}
    audience jsonb NOT NULL,
    email boolean NOT NULL,
    recipients integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_notification_announcements PRIMARY KEY (id),
    CONSTRAINT fk_notification_announcements_author_id_users FOREIGN KEY (author_id) REFERENCES users (id) ON DELETE SET NULL
);
CREATE INDEX ix_notification_announcements_created_at ON notification_announcements (created_at);

-- Every notification someone received. An event or announcement reaches a
-- person once: source names it. The UI writes what a kind says from its
-- params in the reader's language; announcements carry their own words.
CREATE TABLE notification_inbox (
    id bigint GENERATED ALWAYS AS IDENTITY,
    user_id uuid NOT NULL,
    kind varchar(64) NOT NULL,
    source varchar(256) NOT NULL,
    params jsonb NOT NULL DEFAULT '{}',
    title varchar(200) NOT NULL DEFAULT '',
    body text NOT NULL DEFAULT '',
    link varchar(512) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    read_at timestamptz,
    -- An email is owed until it is sent or given up on.
    email_due boolean NOT NULL DEFAULT false,
    emailed_at timestamptz,
    email_attempts integer NOT NULL DEFAULT 0,
    email_error text NOT NULL DEFAULT '',
    CONSTRAINT pk_notification_inbox PRIMARY KEY (id),
    CONSTRAINT fk_notification_inbox_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT uq_notification_inbox_user_id_source UNIQUE (user_id, source)
);
CREATE INDEX ix_notification_inbox_user_id_id ON notification_inbox (user_id, id DESC);
CREATE INDEX ix_notification_inbox_unread ON notification_inbox (user_id) WHERE read_at IS NULL;
CREATE INDEX ix_notification_inbox_email_due ON notification_inbox (id) WHERE email_due;
CREATE INDEX ix_notification_inbox_created_at ON notification_inbox (created_at);

-- Which kinds someone wants by email too; a missing row takes the kind's default.
CREATE TABLE notification_preferences (
    user_id uuid NOT NULL,
    kind varchar(64) NOT NULL,
    email boolean NOT NULL,
    CONSTRAINT pk_notification_preferences PRIMARY KEY (user_id, kind),
    CONSTRAINT fk_notification_preferences_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE notification_preferences;
DROP TABLE notification_inbox;
DROP TABLE notification_announcements;
