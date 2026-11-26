-- +goose Up
-- Commit author identity fetched from connected Git providers, used as the
-- default git user.name and user.email in personal workspaces when unset.
ALTER TABLE git_accounts ADD COLUMN author_name varchar(128) NOT NULL DEFAULT '';
ALTER TABLE git_accounts ADD COLUMN author_email varchar(254) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE git_accounts DROP COLUMN author_email;
ALTER TABLE git_accounts DROP COLUMN author_name;
