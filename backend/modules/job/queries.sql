-- name: GetJob :one
SELECT * FROM jobs WHERE id = $1;

-- name: LockJob :one
SELECT * FROM jobs WHERE id = $1 FOR UPDATE;

-- name: ListJobs :many
SELECT * FROM jobs
WHERE (@status::text = '' OR status = @status)
  AND (@kind::text = '' OR kind = @kind)
  AND (@q::text = '' OR id::text = @q OR kind ILIKE '%' || @q || '%' OR coalesce(key, '') ILIKE '%' || @q || '%'
       OR created_by_name ILIKE '%' || @q || '%')
ORDER BY id DESC
LIMIT @lim OFFSET @off;

-- name: CountJobs :one
SELECT count(*) FROM jobs
WHERE (@status::text = '' OR status = @status)
  AND (@kind::text = '' OR kind = @kind)
  AND (@q::text = '' OR id::text = @q OR kind ILIKE '%' || @q || '%' OR coalesce(key, '') ILIKE '%' || @q || '%'
       OR created_by_name ILIKE '%' || @q || '%');

-- name: RequeueJob :one
UPDATE jobs SET status = 'queued', attempts = 0, run_at = now(), error = '', finished_at = NULL
WHERE id = $1
RETURNING *;

-- name: CancelJob :one
UPDATE jobs SET status = 'cancelled', lease_until = NULL, finished_at = now(), error = 'cancelled by ' || @actor::text
WHERE id = @id
RETURNING *;

-- name: GetSchedule :one
SELECT * FROM job_schedules WHERE kind = $1;

-- name: ListSchedules :many
SELECT * FROM job_schedules;

-- name: UpsertSchedule :one
INSERT INTO job_schedules (kind, interval_s, enabled) VALUES ($1, $2, $3)
ON CONFLICT (kind) DO UPDATE SET interval_s = excluded.interval_s, enabled = excluded.enabled,
    next_run_at = least(job_schedules.next_run_at,
                        now() + make_interval(secs => coalesce(excluded.interval_s, @default_s::int)))
RETURNING *;
