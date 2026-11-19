-- Environment variables of an account or of a workspace, sealed. A change
-- raises the config_revision of the workspaces that get them.
-- +goose Up
CREATE TABLE variables (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid,
    workspace_id varchar(16),
    name varchar(128) NOT NULL,
    value bytea NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT ck_variables_owner CHECK (((user_id IS NULL) <> (workspace_id IS NULL))),
    CONSTRAINT pk_variables PRIMARY KEY (id),
    CONSTRAINT fk_variables_user_id_users FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    CONSTRAINT fk_variables_workspace_id_workspaces FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX uq_variables_user_id_name ON variables (user_id, name) WHERE (user_id IS NOT NULL);

CREATE UNIQUE INDEX uq_variables_workspace_id_name ON variables (workspace_id, name) WHERE (workspace_id IS NOT NULL);

-- +goose StatementBegin
CREATE FUNCTION revise_variables() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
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

CREATE TRIGGER revise AFTER INSERT OR DELETE OR UPDATE ON variables FOR EACH ROW EXECUTE FUNCTION revise_variables();

CREATE TRIGGER touch_updated_at BEFORE UPDATE ON variables FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
DROP TRIGGER revise ON variables;
DROP TRIGGER touch_updated_at ON variables;
DROP TABLE variables;
DROP FUNCTION revise_variables();
