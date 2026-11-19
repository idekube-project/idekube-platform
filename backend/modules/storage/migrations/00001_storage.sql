-- Volumes, a reconciled resource (see core/reconcile).
-- +goose Up
CREATE TABLE volumes (
    id varchar(16) NOT NULL,
    name varchar(128) NOT NULL,
    size_mb bigint NOT NULL,
    class varchar(128) NOT NULL,
    workspace_id varchar(16),
    mount_path varchar(256) DEFAULT '' NOT NULL,
    auto_delete boolean DEFAULT false NOT NULL,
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
    last_used_at timestamptz DEFAULT now() NOT NULL,
    worker_id uuid NOT NULL,
    lease_until timestamptz,
    claims integer DEFAULT 0 NOT NULL,
    failures integer DEFAULT 0 NOT NULL,
    status_code varchar(64) DEFAULT '' NOT NULL,
    CONSTRAINT ck_volumes_phase CHECK (phase IN ('pending', 'ready', 'failed', 'deleting')),
    CONSTRAINT pk_volumes PRIMARY KEY (id),
    CONSTRAINT fk_volumes_created_by_users FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
    CONSTRAINT fk_volumes_team_id_teams FOREIGN KEY (team_id) REFERENCES teams(id),
    CONSTRAINT fk_volumes_worker_id_workers FOREIGN KEY (worker_id) REFERENCES workers(id),
    CONSTRAINT fk_volumes_workspace_id_workspaces FOREIGN KEY (workspace_id) REFERENCES workspaces(id)
);

CREATE INDEX ix_volumes_due ON volumes (worker_id, reconcile_at) WHERE (lease_until IS NULL);

CREATE INDEX ix_volumes_lease_until ON volumes (lease_until) WHERE (lease_until IS NOT NULL);

CREATE INDEX ix_volumes_team_id ON volumes (team_id);

CREATE INDEX ix_volumes_workspace_id ON volumes (workspace_id);

CREATE TRIGGER reconcile_requested BEFORE UPDATE OF generation ON volumes FOR EACH ROW WHEN ((new.generation <> old.generation)) EXECUTE FUNCTION reconcile_requested();

CREATE TRIGGER touch_updated_at BEFORE UPDATE ON volumes FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
DROP TRIGGER reconcile_requested ON volumes;
DROP TRIGGER touch_updated_at ON volumes;
DROP TABLE volumes;
