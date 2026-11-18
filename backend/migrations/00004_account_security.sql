-- +goose Up
ALTER TABLE users
    -- Sealed with the server's secret key; NULL until TOTP is confirmed.
    ADD COLUMN totp_secret bytea,
    ADD COLUMN avatar_version integer NOT NULL DEFAULT 0;

ALTER TABLE user_identities ADD COLUMN linked_at timestamptz NOT NULL DEFAULT now();

CREATE TABLE recovery_codes (
    user_id uuid NOT NULL,
    code_hash bytea NOT NULL,
    used_at timestamptz,
    CONSTRAINT pk_recovery_codes PRIMARY KEY (user_id, code_hash),
    CONSTRAINT fk_recovery_codes_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);

CREATE TABLE webauthn_credentials (
    id bytea NOT NULL,
    user_id uuid NOT NULL,
    name varchar(64) NOT NULL,
    -- The credential as the WebAuthn library stores it.
    credential jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    CONSTRAINT pk_webauthn_credentials PRIMARY KEY (id),
    CONSTRAINT fk_webauthn_credentials_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);
CREATE INDEX ix_webauthn_credentials_user_id ON webauthn_credentials (user_id);

CREATE TABLE avatars (
    user_id uuid NOT NULL,
    image bytea NOT NULL,
    CONSTRAINT pk_avatars PRIMARY KEY (user_id),
    CONSTRAINT fk_avatars_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);

CREATE TABLE ssh_keys (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL,
    name varchar(128) NOT NULL,
    -- One line of authorized_keys, without options.
    public_key text NOT NULL,
    fingerprint varchar(128) NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_ssh_keys PRIMARY KEY (id),
    CONSTRAINT uq_ssh_keys_user_id_fingerprint UNIQUE (user_id, fingerprint),
    CONSTRAINT fk_ssh_keys_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);

CREATE TABLE api_tokens (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL,
    name varchar(128) NOT NULL,
    token_hash bytea NOT NULL,
    -- The first characters of the token, to recognise it.
    prefix varchar(16) NOT NULL,
    expires_at timestamptz,
    last_used_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_api_tokens PRIMARY KEY (id),
    CONSTRAINT uq_api_tokens_token_hash UNIQUE (token_hash),
    CONSTRAINT fk_api_tokens_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);
CREATE INDEX ix_api_tokens_user_id ON api_tokens (user_id);

-- +goose Down
DROP TABLE api_tokens;
DROP TABLE ssh_keys;
DROP TABLE avatars;
DROP TABLE webauthn_credentials;
DROP TABLE recovery_codes;
ALTER TABLE user_identities DROP COLUMN linked_at;
ALTER TABLE users DROP COLUMN avatar_version, DROP COLUMN totp_secret;
