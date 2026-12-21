-- name: StartRun :one
-- One backup is taken at a time, whoever asked for it.
INSERT INTO backup_runs (actor_name)
SELECT $1 WHERE NOT EXISTS (SELECT 1 FROM backup_runs WHERE status = 'running')
ON CONFLICT DO NOTHING
RETURNING *;

-- name: SetRunName :execrows
-- Persists the target object key before S3 upload begins so crashes cannot orphan objects.
UPDATE backup_runs SET name = $2 WHERE id = $1 AND status = 'running';

-- name: FinishRun :execrows
UPDATE backup_runs SET status = @status, name = @name, bytes = @bytes, tables = @tables, error = @error, finished_at = now()
WHERE id = @id AND status = 'running';

-- name: ListRuns :many
SELECT * FROM backup_runs ORDER BY started_at DESC LIMIT @lim OFFSET @off;

-- name: CountRuns :one
SELECT count(*) FROM backup_runs;

-- name: GetRun :one
SELECT * FROM backup_runs WHERE id = $1;

-- name: LastScheduledRun :one
-- When the most recent scheduled backup started, regardless of outcome,
-- so manual backups do not suppress scheduled ones and a slot never fires twice.
SELECT coalesce(max(started_at), 'epoch'::timestamptz)::timestamptz FROM backup_runs
WHERE actor_name = 'system';

-- name: ListDoneRuns :many
-- Completed backups, newest first, for retention policy evaluation.
SELECT * FROM backup_runs WHERE status = 'done' ORDER BY started_at DESC, id DESC;

-- name: ListActiveRunNames :many
-- Object keys referenced by running or completed backups that must not be swept.
SELECT name FROM backup_runs WHERE status IN ('running', 'done') AND name <> '';

-- name: ListOrphanCandidateNames :many
-- Object keys left on failed or pruned runs so orphan sweep can remove them immediately.
SELECT name FROM backup_runs WHERE status IN ('failed', 'pruned') AND name <> '';

-- name: Pruned :exec
UPDATE backup_runs SET status = 'pruned' WHERE id = $1 AND status = 'done';

-- name: PruneOldRuns :execrows
-- Removes old pruned/failed run history rows so backup_runs stays bounded.
DELETE FROM backup_runs
WHERE status IN ('pruned', 'failed') AND started_at < now() - make_interval(days => @days::int);

-- name: Abandoned :exec
-- Runs a replica that died left running.
UPDATE backup_runs SET status = 'failed', error = 'it stopped half-way', finished_at = now()
WHERE status = 'running' AND started_at < now() - interval '6 hours';
