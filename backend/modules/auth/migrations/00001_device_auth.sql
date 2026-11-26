-- +goose Up
CREATE TABLE device_authorizations (
    digest          bytea       PRIMARY KEY,
    user_code       text        NOT NULL,
    name            text        NOT NULL,
    scopes          text[]      NOT NULL DEFAULT '{}',
    expires_in_days integer,
    client_ip       text        NOT NULL DEFAULT '',
    status          text        NOT NULL DEFAULT 'pending'
                                CHECK (status IN ('pending', 'approved', 'denied', 'consumed')),
    sealed_outcome  bytea,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL,
    CONSTRAINT chk_device_auth_outcome CHECK (
        (status = 'approved' AND sealed_outcome IS NOT NULL) OR
        (status <> 'approved' AND sealed_outcome IS NULL)
    )
);

CREATE UNIQUE INDEX uq_device_authorizations_pending_user_code
    ON device_authorizations (user_code)
    WHERE status = 'pending';

CREATE INDEX idx_device_authorizations_expires_at
    ON device_authorizations (expires_at);

-- +goose Down
DROP TABLE device_authorizations;
