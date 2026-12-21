-- +goose Up
-- Legacy writers do not track usage sessions during a rolling upgrade.
-- +goose StatementBegin
CREATE FUNCTION sync_workspace_usage() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' OR NEW.phase <> 'running' OR NEW.deleted_at IS NOT NULL THEN
        UPDATE workspace_usage_sessions SET stopped_at = greatest(checkpoint_at, statement_timestamp()),
            close_reason = CASE WHEN TG_OP = 'DELETE' THEN 'deleted'
                WHEN NEW.deleted_at IS NOT NULL THEN 'deleting' ELSE NEW.phase END
        WHERE workspace_id = OLD.id AND stopped_at IS NULL;
    ELSIF NOT EXISTS (SELECT 1 FROM workspace_usage_sessions WHERE workspace_id = NEW.id AND stopped_at IS NULL) THEN
        INSERT INTO workspace_usage_sessions
            (workspace_id, team_id, started_at, checkpoint_at, cpu_m, memory_mb, gpu_count, accelerators, end_user_subject, idempotency_key)
        VALUES (NEW.id, NEW.team_id, statement_timestamp(), statement_timestamp(), NEW.cpu_m, NEW.memory_mb, NEW.gpu,
            CASE WHEN jsonb_array_length(NEW.accelerators) = 0 AND NEW.gpu > 0 AND NEW.accelerator <> ''
                 THEN jsonb_build_array(jsonb_build_object('class', NEW.accelerator, 'count', NEW.gpu))
                 ELSE NEW.accelerators END,
            NEW.end_user_subject, 'transition:' || gen_random_uuid()::text)
        ON CONFLICT DO NOTHING;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER sync_workspace_usage AFTER UPDATE OF phase, deleted_at OR DELETE ON workspaces
    FOR EACH ROW EXECUTE FUNCTION sync_workspace_usage();

-- Resolve transitions between the initial backfill and this migration.
UPDATE workspaces w SET phase = phase
WHERE phase = 'running' AND deleted_at IS NULL AND NOT EXISTS (
    SELECT 1 FROM workspace_usage_sessions s WHERE s.workspace_id = w.id AND s.stopped_at IS NULL
);

UPDATE workspace_usage_sessions s SET stopped_at = checkpoint_at, close_reason = 'orphaned'
WHERE stopped_at IS NULL AND NOT EXISTS (
    SELECT 1 FROM workspaces w WHERE w.id = s.workspace_id AND w.deleted_at IS NULL AND w.phase = 'running'
);

-- +goose Down
DROP TRIGGER sync_workspace_usage ON workspaces;
DROP FUNCTION sync_workspace_usage();
