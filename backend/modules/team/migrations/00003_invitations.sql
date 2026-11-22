-- Whom a team's admins invited to join it, until they accept, decline or
-- the invitation expires: an account, or an address with a link whose
-- token only its digest is kept of.

-- +goose Up
CREATE TABLE team_invitations (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    team_id uuid NOT NULL,
    user_id uuid,
    email varchar(254),
    token_hash bytea,
    role varchar(16) NOT NULL,
    invited_by uuid,
    created_at timestamptz DEFAULT now() NOT NULL,
    expires_at timestamptz NOT NULL,
    CONSTRAINT pk_team_invitations PRIMARY KEY (id),
    CONSTRAINT ck_team_invitations_role CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
    CONSTRAINT ck_team_invitations_whom CHECK ((user_id IS NULL) <> (email IS NULL) AND (email IS NULL) = (token_hash IS NULL)),
    CONSTRAINT fk_team_invitations_team_id_teams FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE,
    CONSTRAINT fk_team_invitations_user_id_users FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    CONSTRAINT fk_team_invitations_invited_by_users FOREIGN KEY (invited_by) REFERENCES users(id) ON DELETE SET NULL
);

CREATE UNIQUE INDEX uq_team_invitations_user ON team_invitations (team_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX uq_team_invitations_email ON team_invitations (team_id, lower(email)) WHERE email IS NOT NULL;
CREATE UNIQUE INDEX uq_team_invitations_token_hash ON team_invitations (token_hash) WHERE token_hash IS NOT NULL;
CREATE INDEX ix_team_invitations_user_id ON team_invitations (user_id);
CREATE INDEX ix_team_invitations_expires_at ON team_invitations (expires_at);

-- +goose Down
DROP TABLE team_invitations;
