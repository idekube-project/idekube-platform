-- Emails to addresses of no account, e.g. whom a team invites to join: no
-- inbox holds them, and they are forgotten once sent or given up on.

-- +goose Up
CREATE TABLE notification_mail (
    id bigint GENERATED ALWAYS AS IDENTITY,
    kind varchar(64) NOT NULL,
    source varchar(256) NOT NULL,
    address varchar(254) NOT NULL,
    locale varchar(8) DEFAULT '' NOT NULL,
    params jsonb DEFAULT '{}' NOT NULL,
    link varchar(512) DEFAULT '' NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    error text DEFAULT '' NOT NULL,
    CONSTRAINT pk_notification_mail PRIMARY KEY (id),
    CONSTRAINT uq_notification_mail_address_source UNIQUE (address, source)
);

-- +goose Down
DROP TABLE notification_mail;
