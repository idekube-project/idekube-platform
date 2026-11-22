-- A workspace takes the revision its template publishes when it starts,
-- unless its people turned that off; a revision its template's people
-- require is taken all the same.

-- +goose Up
ALTER TABLE workspaces ADD COLUMN auto_upgrade boolean DEFAULT true NOT NULL;
ALTER TABLE workspaces ADD COLUMN required_revision integer;

-- +goose Down
ALTER TABLE workspaces DROP COLUMN required_revision;
ALTER TABLE workspaces DROP COLUMN auto_upgrade;
