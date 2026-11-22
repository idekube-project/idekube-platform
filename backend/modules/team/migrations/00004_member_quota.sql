-- How much of what a team holds each of its members may make, so that no
-- one of them takes all of it: the team's default, and one member's own.
-- Unset limits nobody; admins and owners are not limited.

-- +goose Up
ALTER TABLE teams ADD COLUMN member_quota jsonb;
ALTER TABLE team_members ADD COLUMN quota jsonb;

-- +goose Down
ALTER TABLE team_members DROP COLUMN quota;
ALTER TABLE teams DROP COLUMN member_quota;
