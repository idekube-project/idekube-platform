-- +goose Up
-- contract: courses share a bound team's own quota instead of scaling per learner.
ALTER TABLE canvas_platforms DROP COLUMN learner_quota;

ALTER TABLE canvas_activities ADD COLUMN platform_id uuid;
ALTER TABLE canvas_activities ADD COLUMN context_id varchar(255);
UPDATE canvas_activities a
SET platform_id = c.platform_id, context_id = c.context_id
FROM canvas_courses c
WHERE c.team_id = a.team_id;
DELETE FROM canvas_activities WHERE platform_id IS NULL OR context_id IS NULL;
-- contract: activities belong to their course, not a team, and existing rows are backfilled above.
ALTER TABLE canvas_activities ALTER COLUMN platform_id SET NOT NULL;
-- contract: activities belong to their course, not a team, and existing rows are backfilled above.
ALTER TABLE canvas_activities ALTER COLUMN context_id SET NOT NULL;
ALTER TABLE canvas_activities ADD CONSTRAINT fk_canvas_activities_course
    FOREIGN KEY (platform_id, context_id) REFERENCES canvas_courses (platform_id, context_id) ON DELETE CASCADE;
CREATE INDEX ix_canvas_activities_course ON canvas_activities (platform_id, context_id);
DROP INDEX ix_canvas_activities_team_id;
ALTER TABLE canvas_activities DROP CONSTRAINT fk_canvas_activities_team_id_teams;
-- contract: activities belong to their course, and workspaces choose their own team.
ALTER TABLE canvas_activities DROP COLUMN team_id;

ALTER TABLE canvas_courses DROP CONSTRAINT uq_canvas_courses_team_id;
ALTER TABLE canvas_courses DROP CONSTRAINT fk_canvas_courses_team_id_teams;
ALTER TABLE canvas_courses ALTER COLUMN team_id DROP NOT NULL;
ALTER TABLE canvas_courses ADD CONSTRAINT fk_canvas_courses_team_id_teams
    FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE SET NULL;
CREATE INDEX ix_canvas_courses_team_id ON canvas_courses (team_id) WHERE team_id IS NOT NULL;

CREATE INDEX ix_canvas_enrollments_course_user ON canvas_enrollments (platform_id, context_id, user_id);

-- +goose Down
DROP INDEX ix_canvas_enrollments_course_user;
DROP INDEX ix_canvas_courses_team_id;
ALTER TABLE canvas_courses DROP CONSTRAINT fk_canvas_courses_team_id_teams;
DELETE FROM canvas_courses WHERE team_id IS NULL;
ALTER TABLE canvas_courses ALTER COLUMN team_id SET NOT NULL;
ALTER TABLE canvas_courses ADD CONSTRAINT fk_canvas_courses_team_id_teams
    FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE;
ALTER TABLE canvas_courses ADD CONSTRAINT uq_canvas_courses_team_id UNIQUE (team_id);

ALTER TABLE canvas_activities ADD COLUMN team_id uuid;
UPDATE canvas_activities a
SET team_id = c.team_id
FROM canvas_courses c
WHERE c.platform_id = a.platform_id AND c.context_id = a.context_id;
DELETE FROM canvas_activities WHERE team_id IS NULL;
ALTER TABLE canvas_activities ALTER COLUMN team_id SET NOT NULL;
ALTER TABLE canvas_activities ADD CONSTRAINT fk_canvas_activities_team_id_teams
    FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE;
CREATE INDEX ix_canvas_activities_team_id ON canvas_activities (team_id);
DROP INDEX ix_canvas_activities_course;
ALTER TABLE canvas_activities DROP CONSTRAINT fk_canvas_activities_course;
ALTER TABLE canvas_activities DROP COLUMN context_id;
ALTER TABLE canvas_activities DROP COLUMN platform_id;

ALTER TABLE canvas_platforms ADD COLUMN learner_quota jsonb NOT NULL DEFAULT '{}';
