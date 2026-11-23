-- What a workspace may send and receive each way, in Mbit/s; 0 is not
-- limited, nor counted against its team's quota.

-- +goose Up
ALTER TABLE workspaces ADD COLUMN bandwidth_mbps integer DEFAULT 0 NOT NULL;

-- +goose Down
ALTER TABLE workspaces DROP COLUMN bandwidth_mbps;
