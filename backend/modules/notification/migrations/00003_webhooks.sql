-- Webhooks: those administrators configure, which hear of the notifications
-- of the kinds they ask for, and the one each person may set, which hears
-- of what reaches their inbox.

-- +goose Up
-- A person's webhook. Its URL usually holds a token, so it is sealed.
CREATE TABLE notification_user_webhooks (
    user_id uuid NOT NULL,
    url_sealed bytea NOT NULL,
    -- Where the URL points, without its path or query, to show it.
    host varchar(255) NOT NULL,
    format varchar(16) NOT NULL,
    -- How the last delivery went, to tell its owner.
    last_at timestamptz,
    last_error text DEFAULT '' NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_notification_user_webhooks PRIMARY KEY (user_id),
    CONSTRAINT fk_notification_user_webhooks_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON notification_user_webhooks FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- Which kinds someone wants at their webhook; a missing value sends them.
ALTER TABLE notification_preferences ADD COLUMN webhook boolean;

-- What is owed to a webhook: to one of the platform's, by its name, or to a
-- person's. A notification reaches each once: source names it.
CREATE TABLE notification_hooks_due (
    id bigint GENERATED ALWAYS AS IDENTITY,
    webhook varchar(64),
    user_id uuid,
    kind varchar(64) NOT NULL,
    source varchar(256) NOT NULL,
    locale varchar(8) DEFAULT '' NOT NULL,
    params jsonb DEFAULT '{}' NOT NULL,
    title varchar(200) DEFAULT '' NOT NULL,
    body text DEFAULT '' NOT NULL,
    link varchar(512) DEFAULT '' NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    due_at timestamptz DEFAULT now() NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    error text DEFAULT '' NOT NULL,
    CONSTRAINT pk_notification_hooks_due PRIMARY KEY (id),
    CONSTRAINT fk_notification_hooks_due_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT ck_notification_hooks_due_target CHECK ((webhook IS NULL) <> (user_id IS NULL))
);
CREATE UNIQUE INDEX uq_notification_hooks_due_webhook_source ON notification_hooks_due (webhook, source) WHERE webhook IS NOT NULL;
CREATE UNIQUE INDEX uq_notification_hooks_due_user_id_source ON notification_hooks_due (user_id, source) WHERE user_id IS NOT NULL;
CREATE INDEX ix_notification_hooks_due_due_at ON notification_hooks_due (due_at);

-- +goose Down
DROP TABLE notification_hooks_due;
ALTER TABLE notification_preferences DROP COLUMN webhook;
DROP TABLE notification_user_webhooks;
