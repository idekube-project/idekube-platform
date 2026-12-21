-- +goose Up
ALTER TABLE workspaces ADD COLUMN starting_at timestamptz;

-- An old writer may restart a pod without changing the continuous run's started_at.
-- +goose StatementBegin
CREATE FUNCTION workspace_start_attempt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.phase = 'starting' AND (TG_OP = 'INSERT' OR NEW.generation <> OLD.generation) THEN
        NEW.starting_at := statement_timestamp();
        NEW.startup_diagnostic := '';
    ELSIF NEW.phase = 'running' THEN
        NEW.startup_diagnostic := '';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER workspace_start_attempt BEFORE INSERT OR UPDATE OF phase, generation ON workspaces
    FOR EACH ROW EXECUTE FUNCTION workspace_start_attempt();

UPDATE workspaces SET starting_at = CASE WHEN phase IN ('starting','failed') THEN now() ELSE started_at END
WHERE desired = 'running';

-- +goose Down
DROP TRIGGER workspace_start_attempt ON workspaces;
DROP FUNCTION workspace_start_attempt();
ALTER TABLE workspaces DROP COLUMN starting_at;
