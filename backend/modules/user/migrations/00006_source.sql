-- Where an account signs in: local, with a password, or through one
-- identity provider, which made it on a first sign-in. An identity of one
-- provider is never matched to an account of another by its name.

-- +goose Up
ALTER TABLE users ADD COLUMN source varchar(72) DEFAULT 'local' NOT NULL;
UPDATE users u SET source = 'oidc:' || (
    SELECT i.provider FROM user_identities i WHERE i.user_id = u.id ORDER BY i.linked_at LIMIT 1
)
WHERE u.password_hash IS NULL AND EXISTS (SELECT 1 FROM user_identities i WHERE i.user_id = u.id);

-- +goose Down
ALTER TABLE users DROP COLUMN source;
