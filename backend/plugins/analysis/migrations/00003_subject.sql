-- Track delegated end-user subjects so single-service-account LMS deployments count distinct students.
-- +goose Up
ALTER TABLE analysis_events
    ADD COLUMN subject text NOT NULL DEFAULT '';

ALTER TABLE analysis_minutes
    ADD COLUMN subject text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE analysis_minutes
    DROP COLUMN subject;

ALTER TABLE analysis_events
    DROP COLUMN subject;
