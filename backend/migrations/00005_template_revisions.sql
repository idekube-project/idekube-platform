-- +goose Up
-- Templates are rewritten in the template language; the old specs are not kept.
ALTER TABLE workspaces DROP CONSTRAINT fk_workspaces_template_id_templates;
UPDATE workspaces SET template_id = NULL;
DROP TABLE templates;

CREATE TABLE templates (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    -- NO ACTION: a team under deletion releases its templates first.
    team_id uuid NOT NULL,
    visibility varchar(8) NOT NULL DEFAULT 'team',
    enabled boolean NOT NULL DEFAULT true,
    -- The approved revision workspaces are created from; NULL until there is one.
    published integer,
    -- Of the published revision, or else of the latest one, for lists and search.
    name varchar(128) NOT NULL,
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_templates PRIMARY KEY (id),
    CONSTRAINT fk_templates_team_id_teams FOREIGN KEY (team_id) REFERENCES teams (id),
    CONSTRAINT fk_templates_created_by_users FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT ck_templates_visibility CHECK (visibility IN ('team', 'public'))
);
CREATE INDEX ix_templates_team_id ON templates (team_id);

-- A revision is written as a draft, then submitted; once submitted it never
-- changes, so an approval covers exactly what the reviewer read.
CREATE TABLE template_revisions (
    template_id uuid NOT NULL,
    number integer NOT NULL,
    -- The document as written.
    source text NOT NULL,
    -- The document as JSON, unknown fields included.
    spec jsonb NOT NULL,
    name varchar(128) NOT NULL,
    status varchar(16) NOT NULL DEFAULT 'draft',
    author_id uuid,
    submitted_at timestamptz,
    reviewer_id uuid,
    reviewed_at timestamptz,
    review_note text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_template_revisions PRIMARY KEY (template_id, number),
    CONSTRAINT fk_template_revisions_template_id_templates
        FOREIGN KEY (template_id) REFERENCES templates (id) ON DELETE CASCADE,
    CONSTRAINT fk_template_revisions_author_id_users FOREIGN KEY (author_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_template_revisions_reviewer_id_users
        FOREIGN KEY (reviewer_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT ck_template_revisions_status CHECK (status IN ('draft', 'pending', 'approved', 'rejected', 'withdrawn')),
    CONSTRAINT ck_template_revisions_submitted CHECK ((status = 'draft') = (submitted_at IS NULL)),
    CONSTRAINT ck_template_revisions_reviewed CHECK ((status IN ('approved', 'rejected')) = (reviewed_at IS NOT NULL))
);
-- At most one revision is being written or reviewed at a time.
CREATE UNIQUE INDEX uq_template_revisions_open ON template_revisions (template_id) WHERE status IN ('draft', 'pending');
CREATE INDEX ix_template_revisions_pending ON template_revisions (submitted_at) WHERE status = 'pending';

ALTER TABLE templates ADD CONSTRAINT fk_templates_published_template_revisions
    FOREIGN KEY (id, published) REFERENCES template_revisions (template_id, number);

ALTER TABLE workspaces
    -- The revision the workspace's copy of the spec was taken from.
    ADD COLUMN template_revision integer,
    ADD CONSTRAINT fk_workspaces_template_id_templates
        FOREIGN KEY (template_id) REFERENCES templates (id) ON DELETE SET NULL;

CREATE TRIGGER touch_updated_at BEFORE UPDATE ON templates FOR EACH ROW EXECUTE FUNCTION touch_updated_at();
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON template_revisions
    FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
ALTER TABLE workspaces DROP CONSTRAINT fk_workspaces_template_id_templates, DROP COLUMN template_revision;
UPDATE workspaces SET template_id = NULL;
ALTER TABLE templates DROP CONSTRAINT fk_templates_published_template_revisions;
DROP TABLE template_revisions;
DROP TABLE templates;
CREATE TABLE templates (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    name varchar(128) NOT NULL,
    description text NOT NULL DEFAULT '',
    spec jsonb NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pk_templates PRIMARY KEY (id),
    CONSTRAINT uq_templates_name UNIQUE (name),
    CONSTRAINT fk_templates_created_by_users FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE SET NULL
);
CREATE TRIGGER touch_updated_at BEFORE UPDATE ON templates FOR EACH ROW EXECUTE FUNCTION touch_updated_at();
ALTER TABLE workspaces ADD CONSTRAINT fk_workspaces_template_id_templates
    FOREIGN KEY (template_id) REFERENCES templates (id) ON DELETE SET NULL;
