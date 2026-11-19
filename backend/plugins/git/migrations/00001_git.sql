-- +goose Up
-- The Git hosts someone reaches from their workspaces: connected through a
-- provider's OAuth, or with a token they made. Tokens are sealed.
CREATE TABLE git_accounts (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL,
    -- scheme://host[:port], what git matches credentials against.
    host varchar(300) NOT NULL,
    -- The provider of the settings it was connected through; empty for a token.
    provider varchar(64) NOT NULL DEFAULT '',
    login varchar(128) NOT NULL,
    username varchar(128) NOT NULL,
    access_token bytea NOT NULL,
    refresh_token bytea,
    expires_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_git_accounts PRIMARY KEY (id),
    CONSTRAINT fk_git_accounts_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT uq_git_accounts_user_id_host UNIQUE (user_id, host)
);
CREATE INDEX ix_git_accounts_expires_at ON git_accounts (expires_at) WHERE refresh_token IS NOT NULL;
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON git_accounts FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- The repositories a workspace was created with, besides its template's.
CREATE TABLE git_repositories (
    workspace_id varchar(16) NOT NULL,
    position integer NOT NULL,
    url varchar(512) NOT NULL,
    ref varchar(255) NOT NULL DEFAULT '',
    dir varchar(255) NOT NULL DEFAULT '',
    CONSTRAINT pk_git_repositories PRIMARY KEY (workspace_id, position),
    CONSTRAINT fk_git_repositories_workspace_id_workspaces FOREIGN KEY (workspace_id) REFERENCES workspaces (id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE git_repositories;
DROP TABLE git_accounts;
