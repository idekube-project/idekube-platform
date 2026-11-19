-- name: CreateWorker :one
INSERT INTO workers (name, title, token_digest, token_prefix)
VALUES (@name, @title, @token_digest, @token_prefix)
RETURNING *;

-- name: GetWorker :one
SELECT * FROM workers WHERE id = @id;

-- name: LockWorker :one
SELECT * FROM workers WHERE id = @id FOR UPDATE;

-- name: GetWorkerByName :one
SELECT * FROM workers WHERE name = @name;

-- name: ListWorkers :many
SELECT sqlc.embed(w),
    coalesce(w.seen_at > now() - interval '90 seconds', false)::bool AS online,
    (SELECT count(*) FROM workspaces ws WHERE ws.worker_id = w.id AND ws.deleted_at IS NULL)::bigint AS workspaces,
    (SELECT count(*) FROM workspaces ws
        WHERE ws.worker_id = w.id AND ws.deleted_at IS NULL AND ws.desired = 'running')::bigint AS running,
    (SELECT count(*) FROM volumes v WHERE v.worker_id = w.id AND v.deleted_at IS NULL)::bigint AS volumes
FROM workers w
ORDER BY w.name;

-- name: UpdateWorker :one
UPDATE workers SET title = @title, state = @state, weight = @weight, overrides = @overrides
WHERE id = @id
RETURNING *;

-- name: SetWorkerToken :exec
UPDATE workers SET token_digest = @token_digest, token_prefix = @token_prefix WHERE id = @id;

-- name: WorkerByToken :one
SELECT * FROM workers WHERE token_digest = @token_digest;

-- name: Greet :exec
UPDATE workers SET domain = @domain, scheme = @scheme, agent_version = @agent_version, seen_at = now()
WHERE id = @id;

-- name: Heartbeat :one
UPDATE workers SET seen_at = now() WHERE id = @id RETURNING *;

-- name: ReportInventory :exec
UPDATE workers SET inventory = @inventory
WHERE id = @id
  AND coalesce((inventory ->> 'reported_at')::timestamptz, '-infinity') < (@inventory::jsonb ->> 'reported_at')::timestamptz;

-- name: DeleteWorker :exec
DELETE FROM workers WHERE id = @id;

-- name: Candidates :many
SELECT sqlc.embed(w),
    coalesce(w.seen_at > now() - interval '90 seconds', false)::bool AS online,
    coalesce((SELECT sum(ws.cpu_m) FROM workspaces ws
        WHERE ws.worker_id = w.id AND ws.deleted_at IS NULL AND ws.desired = 'running'), 0)::bigint AS running_cpu_m,
    (SELECT count(*) FROM volumes v WHERE v.worker_id = w.id AND v.deleted_at IS NULL)::bigint AS volumes
FROM workers w
WHERE w.state = 'active'
ORDER BY w.name;

-- name: DevicesInUse :many
SELECT accelerator, sum(gpu)::bigint AS devices
FROM workspaces
WHERE worker_id = @worker_id AND deleted_at IS NULL AND desired = 'running' AND gpu > 0
GROUP BY accelerator;

-- name: Orphans :many
SELECT candidate::text
FROM unnest(@ids::text[]) AS candidate
WHERE NOT EXISTS (SELECT 1 FROM workspaces w WHERE w.id = candidate AND w.worker_id = @worker_id);

-- name: OrphanVolumes :many
SELECT candidate::text
FROM unnest(@ids::text[]) AS candidate
WHERE NOT EXISTS (SELECT 1 FROM volumes v WHERE v.id = candidate AND v.worker_id = @worker_id);

-- name: Revisions :many
SELECT id, config_revision FROM workspaces
WHERE worker_id = @worker_id AND desired = 'running' AND deleted_at IS NULL;
