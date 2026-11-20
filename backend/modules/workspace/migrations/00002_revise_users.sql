-- A workspace's sidecar serves its creator's keys, variables and credentials
-- only while the creator's account is active: a change of status is a change
-- of what the sidecars of their workspaces serve.

-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION revise_users() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    UPDATE workspaces SET config_revision = nextval('workspace_config_revisions')
    WHERE created_by = NEW.id;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER revise AFTER UPDATE OF status ON users FOR EACH ROW
    WHEN (NEW.status IS DISTINCT FROM OLD.status) EXECUTE FUNCTION revise_users();

-- +goose Down
DROP TRIGGER revise ON users;
DROP FUNCTION revise_users();
