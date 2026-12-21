-- +goose Up
ALTER TABLE user_identities ADD CONSTRAINT uq_user_identities_user_provider UNIQUE (user_id, provider);

-- +goose Down
ALTER TABLE user_identities DROP CONSTRAINT uq_user_identities_user_provider;
