-- +goose Up
-- Per-repository credential mode and shallow clone option, plus optional
-- read-only OAuth scope recorded on connected Git accounts.
ALTER TABLE git_repositories
    ADD COLUMN mode varchar(16) NOT NULL DEFAULT 'rw'
        CONSTRAINT ck_git_repositories_mode CHECK (mode IN ('rw', 'ro', 'clone_only')),
    ADD COLUMN shallow boolean NOT NULL DEFAULT false;

ALTER TABLE git_accounts
    ADD COLUMN scope varchar(16) NOT NULL DEFAULT 'rw'
        CONSTRAINT ck_git_accounts_scope CHECK (scope IN ('rw', 'ro'));

-- +goose Down
ALTER TABLE git_accounts DROP COLUMN scope;
ALTER TABLE git_repositories DROP COLUMN shallow;
ALTER TABLE git_repositories DROP COLUMN mode;
