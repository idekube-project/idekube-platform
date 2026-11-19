-- +goose Up
-- The keys the platform signs what it sends Canvas with; the newest signs,
-- all are published until retired.
CREATE TABLE canvas_keys (
    kid varchar(64) NOT NULL,
    -- PKCS #8, sealed.
    private_key bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_canvas_keys PRIMARY KEY (kid)
);

-- The LMS installations the platform is registered with, as an LTI 1.3 tool.
CREATE TABLE canvas_platforms (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    title varchar(128) NOT NULL,
    issuer varchar(512) NOT NULL,
    client_id varchar(255) NOT NULL,
    -- Where the installation is served: its REST API and OAuth live there.
    base_url varchar(512) NOT NULL,
    auth_url varchar(512) NOT NULL,
    token_url varchar(512) NOT NULL,
    jwks_url varchar(512) NOT NULL,
    -- A developer key for the REST API, through which teachers pick course files.
    api_client_id varchar(255) NOT NULL DEFAULT '',
    api_client_secret bytea,
    -- Accounts are made for people launching for the first time.
    auto_create boolean NOT NULL DEFAULT true,
    -- What each learner adds to their course team's quota.
    learner_quota jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_canvas_platforms PRIMARY KEY (id),
    CONSTRAINT uq_canvas_platforms_issuer_client_id UNIQUE (issuer, client_id)
);

-- A course of a platform is a team: instructors administer it, learners are members.
CREATE TABLE canvas_courses (
    platform_id uuid NOT NULL,
    context_id varchar(255) NOT NULL,
    team_id uuid NOT NULL,
    title varchar(255) NOT NULL DEFAULT '',
    -- The course's id in the REST API, which the LTI context id is not.
    api_id varchar(64) NOT NULL DEFAULT '',
    CONSTRAINT pk_canvas_courses PRIMARY KEY (platform_id, context_id),
    CONSTRAINT uq_canvas_courses_team_id UNIQUE (team_id),
    CONSTRAINT fk_canvas_courses_platform_id_canvas_platforms FOREIGN KEY (platform_id) REFERENCES canvas_platforms (id) ON DELETE CASCADE,
    CONSTRAINT fk_canvas_courses_team_id_teams FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE
);

-- What a person allowed the platform to do with the REST API of a platform, sealed.
CREATE TABLE canvas_tokens (
    user_id uuid NOT NULL,
    platform_id uuid NOT NULL,
    access_token bytea NOT NULL,
    refresh_token bytea,
    expires_at timestamptz,
    CONSTRAINT pk_canvas_tokens PRIMARY KEY (user_id, platform_id),
    CONSTRAINT fk_canvas_tokens_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT fk_canvas_tokens_platform_id_canvas_platforms FOREIGN KEY (platform_id) REFERENCES canvas_platforms (id) ON DELETE CASCADE
);

-- An activity a teacher placed in a course: what a workspace runs and the
-- course files it starts with, taken when the teacher chose them.
CREATE TABLE canvas_activities (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    team_id uuid NOT NULL,
    title varchar(200) NOT NULL,
    template_id uuid,
    cpu_m integer NOT NULL,
    memory_mb integer NOT NULL,
    -- The course files, as [{"id", "path"}].
    files jsonb NOT NULL DEFAULT '[]',
    -- The files as a tar.gz archive in the object store, once taken.
    bundle varchar(512) NOT NULL DEFAULT '',
    bundle_bytes bigint NOT NULL DEFAULT 0,
    state varchar(16) NOT NULL DEFAULT 'pending',
    status_message text NOT NULL DEFAULT '',
    synced_at timestamptz,
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_canvas_activities PRIMARY KEY (id),
    CONSTRAINT ck_canvas_activities_state CHECK (state IN ('pending', 'ready', 'failed')),
    CONSTRAINT fk_canvas_activities_team_id_teams FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE,
    CONSTRAINT fk_canvas_activities_template_id_templates FOREIGN KEY (template_id) REFERENCES templates (id) ON DELETE SET NULL,
    CONSTRAINT fk_canvas_activities_created_by_users FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE SET NULL
);
CREATE INDEX ix_canvas_activities_team_id ON canvas_activities (team_id);

-- Each person works on an activity in one workspace.
CREATE TABLE canvas_workspaces (
    activity_id uuid NOT NULL,
    user_id uuid NOT NULL,
    workspace_id varchar(16) NOT NULL,
    CONSTRAINT pk_canvas_workspaces PRIMARY KEY (activity_id, user_id),
    CONSTRAINT uq_canvas_workspaces_workspace_id UNIQUE (workspace_id),
    CONSTRAINT fk_canvas_workspaces_activity_id_canvas_activities FOREIGN KEY (activity_id) REFERENCES canvas_activities (id) ON DELETE CASCADE,
    CONSTRAINT fk_canvas_workspaces_user_id_users FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT fk_canvas_workspaces_workspace_id_workspaces FOREIGN KEY (workspace_id) REFERENCES workspaces (id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE canvas_workspaces;
DROP TABLE canvas_activities;
DROP TABLE canvas_tokens;
DROP TABLE canvas_courses;
DROP TABLE canvas_platforms;
DROP TABLE canvas_keys;
