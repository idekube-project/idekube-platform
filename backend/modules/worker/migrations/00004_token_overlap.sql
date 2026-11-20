-- A rotated token keeps working for a while, so that agents can be given
-- the new one before the old one stops working; a revoked one stops at once.

-- +goose Up
ALTER TABLE workers ADD COLUMN previous_token_digest bytea;
ALTER TABLE workers ADD COLUMN previous_token_until timestamptz;

-- +goose Down
ALTER TABLE workers DROP COLUMN previous_token_until;
ALTER TABLE workers DROP COLUMN previous_token_digest;
