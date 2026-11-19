-- Templates and their revisions; a revision is immutable once submitted.
-- +goose Up
CREATE TABLE template_revisions (
    template_id uuid NOT NULL,
    number integer NOT NULL,
    source text NOT NULL,
    spec jsonb NOT NULL,
    name varchar(128) NOT NULL,
    status varchar(16) DEFAULT 'draft' NOT NULL,
    author_id uuid,
    submitted_at timestamptz,
    reviewer_id uuid,
    reviewed_at timestamptz,
    review_note text DEFAULT '' NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT ck_template_revisions_reviewed CHECK ((status IN ('approved', 'rejected') = (reviewed_at IS NOT NULL))),
    CONSTRAINT ck_template_revisions_status CHECK (status IN ('draft', 'pending', 'approved', 'rejected', 'withdrawn')),
    CONSTRAINT ck_template_revisions_submitted CHECK (((status = 'draft') = (submitted_at IS NULL))),
    CONSTRAINT pk_template_revisions PRIMARY KEY (template_id, number),
    CONSTRAINT fk_template_revisions_author_id_users FOREIGN KEY (author_id) REFERENCES users(id) ON DELETE SET NULL,
    CONSTRAINT fk_template_revisions_reviewer_id_users FOREIGN KEY (reviewer_id) REFERENCES users(id) ON DELETE SET NULL
);

CREATE TABLE templates (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    team_id uuid NOT NULL,
    visibility varchar(8) DEFAULT 'team' NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    published integer,
    name varchar(128) NOT NULL,
    created_by uuid,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT ck_templates_visibility CHECK (visibility IN ('team', 'public')),
    CONSTRAINT pk_templates PRIMARY KEY (id),
    CONSTRAINT fk_templates_created_by_users FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
    CONSTRAINT fk_templates_published_template_revisions FOREIGN KEY (id, published) REFERENCES template_revisions(template_id, number),
    CONSTRAINT fk_templates_team_id_teams FOREIGN KEY (team_id) REFERENCES teams(id)
);

CREATE INDEX ix_template_revisions_pending ON template_revisions (submitted_at) WHERE (status = 'pending');

CREATE INDEX ix_templates_team_id ON templates (team_id);

CREATE UNIQUE INDEX uq_template_revisions_open ON template_revisions (template_id) WHERE status IN ('draft', 'pending');

ALTER TABLE template_revisions
    ADD CONSTRAINT fk_template_revisions_template_id_templates FOREIGN KEY (template_id) REFERENCES templates(id) ON DELETE CASCADE;

CREATE TRIGGER touch_updated_at BEFORE UPDATE ON template_revisions FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TRIGGER touch_updated_at BEFORE UPDATE ON templates FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
DROP TRIGGER touch_updated_at ON template_revisions;
DROP TRIGGER touch_updated_at ON templates;
DROP TABLE templates;
DROP TABLE template_revisions;
