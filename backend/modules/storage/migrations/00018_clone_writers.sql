-- +goose Up
-- Older writers only know clone_of and bound_at. Clearing bound_at on
-- recreate must never restart a completed clone.
-- +goose StatementBegin
CREATE FUNCTION volume_clone_state() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        NEW.clone_pending := NEW.clone_of IS NOT NULL AND NEW.bound_at IS NULL;
    ELSIF NEW.bound_at IS NOT NULL THEN
        NEW.clone_pending := false;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER volume_clone_state BEFORE INSERT OR UPDATE OF bound_at ON volumes
    FOR EACH ROW EXECUTE FUNCTION volume_clone_state();

-- Catch initial inserts and completed binds between migrations. A recreate
-- always advances generation.
UPDATE volumes SET clone_pending = true
WHERE clone_of IS NOT NULL AND bound_at IS NULL AND deleted_at IS NULL
  AND generation = 1 AND NOT clone_pending;
UPDATE volumes SET clone_pending = false WHERE bound_at IS NOT NULL AND clone_pending;

-- +goose Down
DROP TRIGGER volume_clone_state ON volumes;
DROP FUNCTION volume_clone_state();
