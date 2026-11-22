-- What those who manage accounts note about them: tags to find them by,
-- and a note. Nobody else sees either.

-- +goose Up
ALTER TABLE users ADD COLUMN tags text[] DEFAULT '{}' NOT NULL;
ALTER TABLE users ADD COLUMN note text DEFAULT '' NOT NULL;
CREATE INDEX ix_users_tags ON users USING gin (tags);

-- +goose Down
DROP INDEX ix_users_tags;
ALTER TABLE users DROP COLUMN note;
ALTER TABLE users DROP COLUMN tags;
