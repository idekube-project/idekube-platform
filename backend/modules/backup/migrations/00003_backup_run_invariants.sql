-- +goose Up
ALTER TABLE backup_runs ADD CONSTRAINT ck_backup_runs_finished
    CHECK ((status = 'running') = (finished_at IS NULL)) NOT VALID;

-- +goose Down
ALTER TABLE backup_runs DROP CONSTRAINT IF EXISTS ck_backup_runs_finished;
