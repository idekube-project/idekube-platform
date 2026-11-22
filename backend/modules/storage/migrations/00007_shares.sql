-- The teams a volume is shared with, read-only or read-write, whose members
-- may mount it in their workspaces; the volume stays its team's, which is
-- charged for it.

-- +goose Up
CREATE TABLE volume_shares (
    volume_id varchar(16) NOT NULL,
    team_id uuid NOT NULL,
    access varchar(2) NOT NULL,
    shared_by uuid,
    created_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_volume_shares PRIMARY KEY (volume_id, team_id),
    CONSTRAINT ck_volume_shares_access CHECK (access IN ('ro', 'rw')),
    CONSTRAINT fk_volume_shares_volume_id_volumes FOREIGN KEY (volume_id) REFERENCES volumes(id) ON DELETE CASCADE,
    CONSTRAINT fk_volume_shares_team_id_teams FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE,
    CONSTRAINT fk_volume_shares_shared_by_users FOREIGN KEY (shared_by) REFERENCES users(id) ON DELETE SET NULL
);

CREATE INDEX ix_volume_shares_team_id ON volume_shares (team_id);

-- +goose Down
DROP TABLE volume_shares;
