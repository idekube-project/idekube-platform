-- Foreign-key indexes for cascades and per-user/per-platform lookups.

-- +goose Up
CREATE INDEX ix_canvas_activities_template ON canvas_activities (template_id) WHERE template_id IS NOT NULL;
CREATE INDEX ix_canvas_activities_created_by ON canvas_activities (created_by) WHERE created_by IS NOT NULL;
CREATE INDEX ix_canvas_workspaces_user ON canvas_workspaces (user_id);
CREATE INDEX ix_canvas_enrollments_user ON canvas_enrollments (user_id);
CREATE INDEX ix_canvas_tokens_platform ON canvas_tokens (platform_id);

-- +goose Down
DROP INDEX ix_canvas_tokens_platform;
DROP INDEX ix_canvas_enrollments_user;
DROP INDEX ix_canvas_workspaces_user;
DROP INDEX ix_canvas_activities_created_by;
DROP INDEX ix_canvas_activities_template;
