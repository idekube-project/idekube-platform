-- +goose Up
-- Legacy writers do not close the sessions backfilled during an upgrade.
-- +goose StatementBegin
CREATE FUNCTION close_workspace_usage() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' OR NEW.phase <> 'running' OR NEW.deleted_at IS NOT NULL THEN
        UPDATE workspace_usage_sessions SET stopped_at = greatest(checkpoint_at, statement_timestamp()),
            close_reason = CASE WHEN TG_OP = 'DELETE' THEN 'deleted'
                WHEN NEW.deleted_at IS NOT NULL THEN 'deleting' ELSE NEW.phase END
        WHERE workspace_id = OLD.id AND stopped_at IS NULL;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER close_workspace_usage AFTER UPDATE OF phase, deleted_at OR DELETE ON workspaces
    FOR EACH ROW EXECUTE FUNCTION close_workspace_usage();

UPDATE workspace_usage_sessions s SET stopped_at = checkpoint_at, close_reason = 'orphaned'
WHERE stopped_at IS NULL AND NOT EXISTS (
    SELECT 1 FROM workspaces w WHERE w.id = s.workspace_id AND w.deleted_at IS NULL AND w.phase = 'running'
);

-- +goose Down
DROP TRIGGER close_workspace_usage ON workspaces;
DROP FUNCTION close_workspace_usage();
