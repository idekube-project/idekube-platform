-- +goose Up
CREATE TABLE password_reset_tokens (
    digest              bytea       PRIMARY KEY,
    user_id             uuid        NOT NULL,
    credentials_version bigint      NOT NULL,
    created_at          timestamptz NOT NULL DEFAULT now(),
    expires_at          timestamptz NOT NULL
);

CREATE INDEX idx_password_reset_tokens_expires_at
    ON password_reset_tokens (expires_at);

CREATE INDEX idx_password_reset_tokens_user_id
    ON password_reset_tokens (user_id);

-- +goose Down
DROP TABLE password_reset_tokens;
