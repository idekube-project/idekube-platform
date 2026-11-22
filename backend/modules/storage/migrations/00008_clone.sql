-- The volume a volume was cloned from, which fills it before it is ready;
-- of no use once it was, and left as it is if that volume goes.

-- +goose Up
ALTER TABLE volumes ADD COLUMN clone_of varchar(16);

-- +goose Down
ALTER TABLE volumes DROP COLUMN clone_of;
