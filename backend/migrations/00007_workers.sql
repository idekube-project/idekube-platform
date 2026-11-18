-- +goose Up
CREATE TABLE workers (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    name varchar(63) NOT NULL,
    title varchar(128) NOT NULL DEFAULT '',
    -- An active worker takes new workspaces and volumes; a cordoned one only keeps its own.
    state varchar(16) NOT NULL DEFAULT 'active',
    -- Share of new workspaces and volumes, relative to the other active workers.
    weight integer NOT NULL DEFAULT 1,
    -- Digest of the token its agents connect with; NULL lets none connect.
    token_digest bytea,
    -- The first characters of the token, to recognise it.
    token_prefix varchar(16) NOT NULL DEFAULT '',
    -- Top-level fields that replace those of the worker settings.
    overrides jsonb NOT NULL DEFAULT '{}',
    -- What its agents last reported.
    domain varchar(253) NOT NULL DEFAULT '',
    scheme varchar(8) NOT NULL DEFAULT 'https',
    agent_version varchar(64) NOT NULL DEFAULT '',
    inventory jsonb NOT NULL DEFAULT '{}',
    seen_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_workers PRIMARY KEY (id),
    CONSTRAINT uq_workers_name UNIQUE (name),
    CONSTRAINT uq_workers_token_digest UNIQUE (token_digest),
    CONSTRAINT ck_workers_state CHECK (state IN ('active', 'cordoned')),
    CONSTRAINT ck_workers_weight CHECK (weight BETWEEN 1 AND 1000),
    CONSTRAINT ck_workers_scheme CHECK (scheme IN ('http', 'https'))
);
-- Two workers cannot serve workspaces on the same domain.
CREATE UNIQUE INDEX uq_workers_domain ON workers (domain) WHERE domain <> '';
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON workers FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- The worker installed with the control plane; its token comes from the deployment.
INSERT INTO workers (name, title) VALUES ('local', 'Local');

ALTER TABLE workspaces ADD COLUMN worker_id uuid;
ALTER TABLE volumes ADD COLUMN worker_id uuid;
UPDATE workspaces SET worker_id = (SELECT id FROM workers WHERE name = 'local');
UPDATE volumes SET worker_id = (SELECT id FROM workers WHERE name = 'local');
DROP INDEX ix_workspaces_reconcile_at;
DROP INDEX ix_volumes_reconcile_at;
ALTER TABLE workspaces
    DROP COLUMN cluster,
    ALTER COLUMN worker_id SET NOT NULL,
    ADD CONSTRAINT fk_workspaces_worker_id_workers FOREIGN KEY (worker_id) REFERENCES workers (id),
    -- Unreachable: it should run, but its worker has not been heard from for a while.
    DROP CONSTRAINT ck_workspaces_phase,
    ADD CONSTRAINT ck_workspaces_phase CHECK (
        phase IN ('pending', 'starting', 'running', 'stopping', 'stopped', 'failed', 'deleting', 'unreachable')
    );
ALTER TABLE volumes
    DROP COLUMN cluster,
    ALTER COLUMN worker_id SET NOT NULL,
    ADD CONSTRAINT fk_volumes_worker_id_workers FOREIGN KEY (worker_id) REFERENCES workers (id);
-- A replica claims the due rows of the workers it reaches.
CREATE INDEX ix_workspaces_worker_id_reconcile_at ON workspaces (worker_id, reconcile_at);
CREATE INDEX ix_volumes_worker_id_reconcile_at ON volumes (worker_id, reconcile_at);

-- +goose Down
DROP INDEX ix_volumes_worker_id_reconcile_at;
DROP INDEX ix_workspaces_worker_id_reconcile_at;
UPDATE workspaces SET phase = 'pending' WHERE phase = 'unreachable';
ALTER TABLE workspaces
    DROP CONSTRAINT ck_workspaces_phase,
    ADD CONSTRAINT ck_workspaces_phase CHECK (
        phase IN ('pending', 'starting', 'running', 'stopping', 'stopped', 'failed', 'deleting')
    ),
    DROP COLUMN worker_id,
    ADD COLUMN cluster varchar(64) NOT NULL DEFAULT 'default';
ALTER TABLE volumes
    DROP COLUMN worker_id,
    ADD COLUMN cluster varchar(64) NOT NULL DEFAULT 'default';
CREATE INDEX ix_workspaces_reconcile_at ON workspaces (reconcile_at);
CREATE INDEX ix_volumes_reconcile_at ON volumes (reconcile_at);
DROP TABLE workers;
