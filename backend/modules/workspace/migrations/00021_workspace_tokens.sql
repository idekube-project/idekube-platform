-- +goose Up
ALTER TABLE workspaces ADD COLUMN sealed_tokens bytea;

-- A previous replica rotating both tokens supersedes the current sealed pair.
-- +goose StatementBegin
CREATE FUNCTION replace_workspace_tokens() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.access_token <> '' OR NEW.sidecar_token <> '' THEN
        NEW.sealed_tokens := NULL;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER replace_workspace_tokens BEFORE UPDATE OF access_token, sidecar_token ON workspaces
    FOR EACH ROW EXECUTE FUNCTION replace_workspace_tokens();

-- +goose Down
DROP TRIGGER replace_workspace_tokens ON workspaces;
DROP FUNCTION replace_workspace_tokens();
ALTER TABLE workspaces DROP COLUMN sealed_tokens;
