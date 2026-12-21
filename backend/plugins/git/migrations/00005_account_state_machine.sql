-- +goose Up
ALTER TABLE git_accounts
    ADD COLUMN auth_kind varchar(16) NOT NULL DEFAULT 'pat',
    ADD COLUMN status varchar(24) NOT NULL DEFAULT 'active',
    ADD COLUMN refresh_lease_until timestamptz,
    ADD COLUMN last_refresh_error text NOT NULL DEFAULT '';

UPDATE git_accounts
SET auth_kind = CASE WHEN provider <> '' THEN 'oauth' ELSE 'pat' END,
    status = CASE
        WHEN provider <> '' AND refresh_token IS NULL AND expires_at IS NOT NULL AND expires_at <= now() THEN 'reauth_required'
        ELSE 'active'
    END;

ALTER TABLE git_accounts
    ADD CONSTRAINT ck_git_accounts_auth_kind CHECK (auth_kind IN ('pat', 'oauth')),
    ADD CONSTRAINT ck_git_accounts_status CHECK (status IN ('active', 'reauth_required', 'revoking'));

-- +goose Down
ALTER TABLE git_accounts
    DROP CONSTRAINT ck_git_accounts_status,
    DROP CONSTRAINT ck_git_accounts_auth_kind,
    DROP COLUMN last_refresh_error,
    DROP COLUMN refresh_lease_until,
    DROP COLUMN status,
    DROP COLUMN auth_kind;
