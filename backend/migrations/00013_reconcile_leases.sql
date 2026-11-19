-- +goose Up
-- A reconciled row's lease is apart from when it is due: a change makes the
-- row due again without breaking the lease of the replica acting on it, which
-- sees at the end that it is due and leaves the next turn to whoever claims
-- it. claims counts the leases taken, the fencing token of the outcome;
-- failures counts the attempts that failed since the last that did not, for
-- the backoff; status_code says why the last one failed.
ALTER TABLE workspaces
    ADD COLUMN lease_until timestamptz,
    ADD COLUMN claims integer NOT NULL DEFAULT 0,
    ADD COLUMN failures integer NOT NULL DEFAULT 0,
    ADD COLUMN status_code varchar(64) NOT NULL DEFAULT '';
ALTER TABLE volumes
    ADD COLUMN lease_until timestamptz,
    ADD COLUMN claims integer NOT NULL DEFAULT 0,
    ADD COLUMN failures integer NOT NULL DEFAULT 0,
    ADD COLUMN status_code varchar(64) NOT NULL DEFAULT '';
-- reconcile_at held leases until now: what was leased is due.
UPDATE workspaces SET reconcile_at = now() WHERE reconcile_at > now();
UPDATE volumes SET reconcile_at = now() WHERE reconcile_at > now();
DROP INDEX ix_workspaces_worker_id_reconcile_at;
DROP INDEX ix_volumes_worker_id_reconcile_at;
CREATE INDEX ix_workspaces_due ON workspaces (worker_id, reconcile_at) WHERE lease_until IS NULL;
CREATE INDEX ix_workspaces_lease_until ON workspaces (lease_until) WHERE lease_until IS NOT NULL;
CREATE INDEX ix_volumes_due ON volumes (worker_id, reconcile_at) WHERE lease_until IS NULL;
CREATE INDEX ix_volumes_lease_until ON volumes (lease_until) WHERE lease_until IS NOT NULL;

-- A new generation is due at once, whatever failed before: the database
-- keeps that, not each caller.
-- +goose StatementBegin
CREATE FUNCTION reconcile_requested() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.reconcile_at := now();
    NEW.failures := 0;
    NEW.status_code := '';
    NEW.status_message := '';
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER reconcile_requested BEFORE UPDATE OF generation ON workspaces
    FOR EACH ROW WHEN (NEW.generation <> OLD.generation) EXECUTE FUNCTION reconcile_requested();
CREATE TRIGGER reconcile_requested BEFORE UPDATE OF generation ON volumes
    FOR EACH ROW WHEN (NEW.generation <> OLD.generation) EXECUTE FUNCTION reconcile_requested();

-- +goose Down
DROP TRIGGER reconcile_requested ON volumes;
DROP TRIGGER reconcile_requested ON workspaces;
DROP FUNCTION reconcile_requested();
DROP INDEX ix_volumes_lease_until;
DROP INDEX ix_volumes_due;
DROP INDEX ix_workspaces_lease_until;
DROP INDEX ix_workspaces_due;
CREATE INDEX ix_workspaces_worker_id_reconcile_at ON workspaces (worker_id, reconcile_at);
CREATE INDEX ix_volumes_worker_id_reconcile_at ON volumes (worker_id, reconcile_at);
ALTER TABLE volumes DROP COLUMN status_code, DROP COLUMN failures, DROP COLUMN claims, DROP COLUMN lease_until;
ALTER TABLE workspaces DROP COLUMN status_code, DROP COLUMN failures, DROP COLUMN claims, DROP COLUMN lease_until;
