-- +goose Up
-- The language someone reads the platform in, as their browser last told it:
-- what reaches them outside of it, e.g. an email, is written in it.
ALTER TABLE users ADD COLUMN locale varchar(8) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE users DROP COLUMN locale;
