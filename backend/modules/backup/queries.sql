-- name: StartRun :one
-- One backup is taken at a time, whoever asked for it.
INSERT INTO backup_runs (actor_name)
SELECT $1 WHERE NOT EXISTS (SELECT 1 FROM backup_runs WHERE status = 'running')
RETURNING *;

-- name: FinishRun :exec
UPDATE backup_runs SET status = @status, name = @name, bytes = @bytes, tables = @tables, error = @error, finished_at = now()
WHERE id = @id;

-- name: ListRuns :many
SELECT * FROM backup_runs ORDER BY started_at DESC LIMIT @lim OFFSET @off;

-- name: CountRuns :one
SELECT count(*) FROM backup_runs;

-- name: GetRun :one
SELECT * FROM backup_runs WHERE id = $1;

-- name: LastDone :one
SELECT coalesce(max(started_at), 'epoch'::timestamptz)::timestamptz FROM backup_runs WHERE status = 'done';

-- name: Surplus :many
-- The backups kept beyond the most recent ones.
SELECT * FROM backup_runs WHERE status = 'done' ORDER BY started_at DESC OFFSET @keep;

-- name: Pruned :exec
UPDATE backup_runs SET status = 'pruned' WHERE id = $1;

-- name: Abandoned :exec
-- Runs a replica that died left running.
UPDATE backup_runs SET status = 'failed', error = 'it stopped half-way', finished_at = now()
WHERE status = 'running' AND started_at < now() - interval '6 hours';
