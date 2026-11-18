-- +goose Up
CREATE TABLE variables (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    -- Exactly one owner: a user, whose variables reach the workspaces they
    -- create in their personal team, or a workspace.
    user_id uuid,
    workspace_id varchar(16),
    name varchar(128) NOT NULL,
    -- Sealed with the secret key.
    value bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_variables PRIMARY KEY (id),
    CONSTRAINT ck_variables_owner CHECK ((user_id IS NULL) <> (workspace_id IS NULL)),
    CONSTRAINT fk_variables_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT fk_variables_workspace_id_workspaces FOREIGN KEY (workspace_id) REFERENCES workspaces (id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX uq_variables_user_id_name ON variables (user_id, name) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX uq_variables_workspace_id_name ON variables (workspace_id, name) WHERE workspace_id IS NOT NULL;
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON variables FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- One sequence for every workspace, so that a worker asks for what changed
-- since the highest revision it has seen.
CREATE SEQUENCE workspace_config_revisions;
ALTER TABLE workspaces
    -- Raised whenever what the workspace's sidecar serves changes: its
    -- variables, its creator's variables or SSH keys, or whether its creator
    -- is still a member of its team. The triggers below keep it.
    ADD COLUMN config_revision bigint NOT NULL DEFAULT nextval('workspace_config_revisions'),
    -- The sidecar image it was last started with: upgrading the platform
    -- restarts no running workspace.
    ADD COLUMN sidecar_image varchar(512) NOT NULL DEFAULT '';
CREATE INDEX ix_workspaces_worker_id_config_revision ON workspaces (worker_id, config_revision);

-- +goose StatementBegin
CREATE FUNCTION revise_variables() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v variables;
BEGIN
    v := coalesce(NEW, OLD);
    UPDATE workspaces SET config_revision = nextval('workspace_config_revisions')
    WHERE id = v.workspace_id
       OR created_by = v.user_id AND team_id = (SELECT id FROM teams WHERE personal_user_id = v.user_id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER revise AFTER INSERT OR UPDATE OR DELETE ON variables
    FOR EACH ROW EXECUTE FUNCTION revise_variables();

-- +goose StatementBegin
CREATE FUNCTION revise_ssh_keys() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE workspaces SET config_revision = nextval('workspace_config_revisions')
    WHERE created_by = coalesce(NEW.user_id, OLD.user_id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER revise AFTER INSERT OR UPDATE OR DELETE ON ssh_keys
    FOR EACH ROW EXECUTE FUNCTION revise_ssh_keys();

-- +goose StatementBegin
CREATE FUNCTION revise_team_members() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE workspaces SET config_revision = nextval('workspace_config_revisions')
    WHERE team_id = coalesce(NEW.team_id, OLD.team_id) AND created_by = coalesce(NEW.user_id, OLD.user_id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER revise AFTER INSERT OR UPDATE OR DELETE ON team_members
    FOR EACH ROW EXECUTE FUNCTION revise_team_members();

-- +goose Down
DROP TRIGGER revise ON team_members;
DROP TRIGGER revise ON ssh_keys;
DROP TRIGGER revise ON variables;
DROP FUNCTION revise_team_members();
DROP FUNCTION revise_ssh_keys();
DROP FUNCTION revise_variables();
DROP INDEX ix_workspaces_worker_id_config_revision;
ALTER TABLE workspaces DROP COLUMN sidecar_image, DROP COLUMN config_revision;
DROP SEQUENCE workspace_config_revisions;
DROP TABLE variables;
