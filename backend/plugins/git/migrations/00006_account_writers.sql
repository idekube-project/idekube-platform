-- +goose Up
-- Every connection (including an older replica's upsert) names provider.
-- Refresh and reseal never write that column.
-- +goose StatementBegin
CREATE FUNCTION git_connect_account() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.auth_kind := CASE WHEN NEW.provider <> '' THEN 'oauth' ELSE 'pat' END;
    IF TG_OP = 'UPDATE' THEN
        NEW.status := 'active';
        NEW.refresh_lease_until := NULL;
        NEW.refresh_retry_at := NULL;
        NEW.last_refresh_error := '';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER git_connect_account BEFORE INSERT OR UPDATE OF provider ON git_accounts
    FOR EACH ROW EXECUTE FUNCTION git_connect_account();

-- A marker already in flight at upgrade might be a legacy lease.
UPDATE git_accounts SET refresh_lease_until = refresh_retry_at
WHERE status = 'active' AND refresh_retry_at > now() AND refresh_lease_until IS NULL;
UPDATE git_accounts SET refresh_retry_at = refresh_lease_until
WHERE status = 'active' AND refresh_lease_until > now() AND refresh_retry_at IS NULL;

-- Older replicas claim and release through refresh_retry_at alone. Even an
-- abandoned unlink must stay closed to them until another unlink takes over.
-- +goose StatementBegin
CREATE FUNCTION git_refresh_state() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.status = 'revoking' AND NEW.status = 'revoking'
       AND NEW.refresh_lease_until IS NOT DISTINCT FROM OLD.refresh_lease_until THEN
        RETURN NULL;
    END IF;
    IF OLD.status = 'active' AND NEW.status = 'active'
       AND NEW.refresh_lease_until IS NOT DISTINCT FROM OLD.refresh_lease_until THEN
        -- Only a legacy claim can advance an expired retry marker without
        -- writing a new lease. Its completion clears the marker or sets backoff.
        NEW.refresh_lease_until := CASE
            WHEN OLD.refresh_retry_at IS NULL OR OLD.refresh_retry_at <= now() THEN NEW.refresh_retry_at
            ELSE NULL
        END;
        NEW.last_refresh_error := '';
        IF OLD.refresh_token IS NOT NULL AND NEW.refresh_token IS NULL
           AND NEW.access_token = OLD.access_token AND NEW.provider <> '' THEN
            NEW.status := 'reauth_required';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER git_refresh_state BEFORE UPDATE OF refresh_retry_at ON git_accounts
    FOR EACH ROW EXECUTE FUNCTION git_refresh_state();

UPDATE git_accounts SET auth_kind = CASE WHEN provider <> '' THEN 'oauth' ELSE 'pat' END
WHERE (provider <> '') <> (auth_kind = 'oauth');
UPDATE git_accounts SET last_refresh_error = '' WHERE last_refresh_error <> '';

-- +goose Down
DROP TRIGGER git_refresh_state ON git_accounts;
DROP FUNCTION git_refresh_state();
DROP TRIGGER git_connect_account ON git_accounts;
DROP FUNCTION git_connect_account();
