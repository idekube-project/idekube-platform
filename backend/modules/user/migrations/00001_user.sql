-- Accounts, their roles, avatars, SSH keys, API tokens, second factors and
-- identities at outside providers.
-- +goose Up
CREATE TABLE api_tokens (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    name varchar(128) NOT NULL,
    token_hash bytea NOT NULL,
    prefix varchar(16) NOT NULL,
    expires_at timestamptz,
    last_used_at timestamptz,
    created_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_api_tokens PRIMARY KEY (id),
    CONSTRAINT uq_api_tokens_token_hash UNIQUE (token_hash)
);

CREATE TABLE avatars (
    user_id uuid NOT NULL,
    image bytea NOT NULL,
    CONSTRAINT pk_avatars PRIMARY KEY (user_id)
);

CREATE TABLE recovery_codes (
    user_id uuid NOT NULL,
    code_hash bytea NOT NULL,
    used_at timestamptz,
    CONSTRAINT pk_recovery_codes PRIMARY KEY (user_id, code_hash)
);

CREATE TABLE roles (
    name varchar(32) NOT NULL,
    description text DEFAULT '' NOT NULL,
    permissions text[] DEFAULT '{}' NOT NULL,
    builtin boolean DEFAULT false NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT ck_roles_name CHECK ((name ~ '^[a-z][a-z0-9_]{0,31}$')),
    CONSTRAINT pk_roles PRIMARY KEY (name)
);

-- The built-in roles; what each grants is declared by the modules.
INSERT INTO roles (name, builtin) VALUES
    ('super_admin', true), ('admin', true), ('operator', true), ('monitor', true),
    ('hr', true), ('template_author', true), ('auditor', true), ('user', true);

CREATE TABLE ssh_keys (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    name varchar(128) NOT NULL,
    public_key text NOT NULL,
    fingerprint varchar(128) NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_ssh_keys PRIMARY KEY (id),
    CONSTRAINT uq_ssh_keys_user_id_fingerprint UNIQUE (user_id, fingerprint)
);

CREATE TABLE user_identities (
    provider varchar(64) NOT NULL,
    subject varchar(256) NOT NULL,
    user_id uuid NOT NULL,
    linked_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_user_identities PRIMARY KEY (provider, subject)
);

CREATE TABLE user_roles (
    user_id uuid NOT NULL,
    role varchar(32) NOT NULL,
    CONSTRAINT pk_user_roles PRIMARY KEY (user_id, role),
    CONSTRAINT fk_user_roles_role_roles FOREIGN KEY (role) REFERENCES roles(name) ON DELETE CASCADE
);

CREATE TABLE users (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    username varchar(64) NOT NULL,
    email varchar(254),
    display_name varchar(128) DEFAULT '' NOT NULL,
    password_hash varchar(256),
    status varchar(16) DEFAULT 'active' NOT NULL,
    last_login_at timestamptz,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    totp_secret bytea,
    avatar_version integer DEFAULT 0 NOT NULL,
    locale varchar(8) DEFAULT '' NOT NULL,
    CONSTRAINT ck_users_status CHECK (status IN ('active', 'disabled', 'deleting')),
    CONSTRAINT pk_users PRIMARY KEY (id)
);

CREATE TABLE webauthn_credentials (
    id bytea NOT NULL,
    user_id uuid NOT NULL,
    name varchar(64) NOT NULL,
    credential jsonb NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    last_used_at timestamptz,
    CONSTRAINT pk_webauthn_credentials PRIMARY KEY (id),
    CONSTRAINT fk_webauthn_credentials_user_id_users FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX ix_api_tokens_user_id ON api_tokens (user_id);

CREATE INDEX ix_user_identities_user_id ON user_identities (user_id);

CREATE INDEX ix_user_roles_role ON user_roles (role);

CREATE INDEX ix_webauthn_credentials_user_id ON webauthn_credentials (user_id);

CREATE UNIQUE INDEX uq_users_username_lower ON users (lower(username));

ALTER TABLE api_tokens
    ADD CONSTRAINT fk_api_tokens_user_id_users FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE avatars
    ADD CONSTRAINT fk_avatars_user_id_users FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE recovery_codes
    ADD CONSTRAINT fk_recovery_codes_user_id_users FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ssh_keys
    ADD CONSTRAINT fk_ssh_keys_user_id_users FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE user_identities
    ADD CONSTRAINT fk_user_identities_user_id_users FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE user_roles
    ADD CONSTRAINT fk_user_roles_user_id_users FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

CREATE TRIGGER touch_updated_at BEFORE UPDATE ON roles FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TRIGGER touch_updated_at BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
DROP TRIGGER touch_updated_at ON roles;
DROP TRIGGER touch_updated_at ON users;
DROP TABLE webauthn_credentials;
DROP TABLE users;
DROP TABLE user_roles;
DROP TABLE user_identities;
DROP TABLE ssh_keys;
DROP TABLE roles;
DROP TABLE recovery_codes;
DROP TABLE avatars;
DROP TABLE api_tokens;
