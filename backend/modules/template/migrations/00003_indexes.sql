-- Index template and revision user foreign keys.

-- +goose Up
CREATE INDEX ix_templates_created_by ON templates (created_by)
    WHERE created_by IS NOT NULL;
CREATE INDEX ix_template_revisions_author_id ON template_revisions (author_id)
    WHERE author_id IS NOT NULL;
CREATE INDEX ix_template_revisions_reviewer_id ON template_revisions (reviewer_id)
    WHERE reviewer_id IS NOT NULL;

-- +goose Down
DROP INDEX ix_template_revisions_reviewer_id;
DROP INDEX ix_template_revisions_author_id;
DROP INDEX ix_templates_created_by;
