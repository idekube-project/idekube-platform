-- Workspaces, a reconciled resource (see core/reconcile). config_revision
-- tells a workspace's sidecar to ask again for what it serves: it is raised
-- whenever something it serves changes, e.g. the creator's SSH keys or the
-- members of its team.
-- +goose Up
CREATE SEQUENCE workspace_config_revisions;

CREATE TABLE workspaces (
    id varchar(16) NOT NULL,
    name varchar(128) NOT NULL,
    description text DEFAULT '' NOT NULL,
    template_id uuid,
    spec jsonb NOT NULL,
    cpu_m integer NOT NULL,
    memory_mb integer NOT NULL,
    gpu integer DEFAULT 0 NOT NULL,
    desired varchar(16) DEFAULT 'running' NOT NULL,
    idle_timeout_s integer DEFAULT 0 NOT NULL,
    last_active_at timestamptz DEFAULT now() NOT NULL,
    started_at timestamptz,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    generation integer DEFAULT 1 NOT NULL,
    observed_generation integer DEFAULT 0 NOT NULL,
    reconcile_at timestamptz DEFAULT now(),
    deleted_at timestamptz,
    phase varchar(16) DEFAULT 'pending' NOT NULL,
    status_message varchar(512) DEFAULT '' NOT NULL,
    team_id uuid NOT NULL,
    created_by uuid,
    template_revision integer,
    accelerator varchar(63) DEFAULT '' NOT NULL,
    shm_mb integer DEFAULT 0 NOT NULL,
    worker_id uuid NOT NULL,
    access_token varchar(64) DEFAULT '' NOT NULL,
    config_revision bigint DEFAULT nextval('workspace_config_revisions') NOT NULL,
    sidecar_image varchar(512) DEFAULT '' NOT NULL,
    lease_until timestamptz,
    claims integer DEFAULT 0 NOT NULL,
    failures integer DEFAULT 0 NOT NULL,
    status_code varchar(64) DEFAULT '' NOT NULL,
    CONSTRAINT ck_workspaces_accelerator CHECK (((gpu > 0) = (accelerator <> ''))),
    CONSTRAINT ck_workspaces_desired CHECK (desired IN ('running', 'stopped')),
    CONSTRAINT ck_workspaces_phase CHECK (phase IN ('pending', 'starting', 'running', 'stopping', 'stopped', 'failed', 'deleting', 'unreachable')),
    CONSTRAINT ck_workspaces_shm_mb CHECK (((shm_mb >= 0) AND (shm_mb <= memory_mb))),
    CONSTRAINT pk_workspaces PRIMARY KEY (id),
    CONSTRAINT fk_workspaces_created_by_users FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
    CONSTRAINT fk_workspaces_team_id_teams FOREIGN KEY (team_id) REFERENCES teams(id),
    CONSTRAINT fk_workspaces_template_id_templates FOREIGN KEY (template_id) REFERENCES templates(id) ON DELETE SET NULL,
    CONSTRAINT fk_workspaces_worker_id_workers FOREIGN KEY (worker_id) REFERENCES workers(id)
);

CREATE INDEX ix_workspaces_due ON workspaces (worker_id, reconcile_at) WHERE (lease_until IS NULL);

CREATE INDEX ix_workspaces_lease_until ON workspaces (lease_until) WHERE (lease_until IS NOT NULL);

CREATE INDEX ix_workspaces_team_id ON workspaces (team_id);

CREATE INDEX ix_workspaces_worker_id_config_revision ON workspaces (worker_id, config_revision);

-- +goose StatementBegin
CREATE FUNCTION revise_ssh_keys() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    UPDATE workspaces SET config_revision = nextval('workspace_config_revisions')
    WHERE created_by = coalesce(NEW.user_id, OLD.user_id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION revise_team_members() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    UPDATE workspaces SET config_revision = nextval('workspace_config_revisions')
    WHERE team_id = coalesce(NEW.team_id, OLD.team_id) AND created_by = coalesce(NEW.user_id, OLD.user_id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER reconcile_requested BEFORE UPDATE OF generation ON workspaces FOR EACH ROW WHEN ((new.generation <> old.generation)) EXECUTE FUNCTION reconcile_requested();

CREATE TRIGGER revise AFTER INSERT OR DELETE OR UPDATE ON ssh_keys FOR EACH ROW EXECUTE FUNCTION revise_ssh_keys();

CREATE TRIGGER revise AFTER INSERT OR DELETE OR UPDATE ON team_members FOR EACH ROW EXECUTE FUNCTION revise_team_members();

CREATE TRIGGER touch_updated_at BEFORE UPDATE ON workspaces FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
DROP TRIGGER reconcile_requested ON workspaces;
DROP TRIGGER revise ON ssh_keys;
DROP TRIGGER revise ON team_members;
DROP TRIGGER touch_updated_at ON workspaces;
DROP TABLE workspaces;
DROP SEQUENCE workspace_config_revisions;
DROP FUNCTION revise_ssh_keys();
DROP FUNCTION revise_team_members();
