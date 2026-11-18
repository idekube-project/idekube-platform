-- name: GetWorkspace :one
SELECT sqlc.embed(w), u.username AS owner_name
FROM workspaces w JOIN users u ON u.id = w.owner_id
WHERE w.id = $1;

-- name: ListWorkspaces :many
SELECT sqlc.embed(w), u.username AS owner_name
FROM workspaces w JOIN users u ON u.id = w.owner_id
WHERE (sqlc.narg('only_owner')::uuid IS NULL OR w.owner_id = sqlc.narg('only_owner'))
  AND (sqlc.narg('owner_id')::uuid IS NULL OR w.owner_id = sqlc.narg('owner_id'))
  AND (@phase::text = '' OR w.phase = @phase)
  AND (@q::text = '' OR w.name ILIKE '%' || @q || '%' OR w.id ILIKE '%' || @q || '%'
       OR u.username ILIKE '%' || @q || '%')
ORDER BY w.created_at DESC, w.id
LIMIT @lim OFFSET @off;

-- name: CountWorkspaces :one
SELECT count(*)
FROM workspaces w JOIN users u ON u.id = w.owner_id
WHERE (sqlc.narg('only_owner')::uuid IS NULL OR w.owner_id = sqlc.narg('only_owner'))
  AND (sqlc.narg('owner_id')::uuid IS NULL OR w.owner_id = sqlc.narg('owner_id'))
  AND (@phase::text = '' OR w.phase = @phase)
  AND (@q::text = '' OR w.name ILIKE '%' || @q || '%' OR w.id ILIKE '%' || @q || '%'
       OR u.username ILIKE '%' || @q || '%');

-- name: CreateWorkspace :exec
INSERT INTO workspaces (id, owner_id, name, description, template_id, spec, cpu_m, memory_mb, gpu, desired,
                        idle_timeout_s, started_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: UpdateWorkspace :exec
UPDATE workspaces
SET name = $2, description = $3, template_id = $4, spec = $5, cpu_m = $6, memory_mb = $7, gpu = $8,
    desired = $9, idle_timeout_s = $10, started_at = $11, last_active_at = $12, deleted_at = $13,
    phase = $14, status_message = $15
WHERE id = $1;

-- name: DeleteWorkspace :exec
DELETE FROM workspaces WHERE id = $1;

-- name: WorkspaceUsage :one
SELECT count(*) AS workspaces,
       coalesce(sum(cpu_m) FILTER (WHERE desired = 'running'), 0)::bigint AS cpu_m,
       coalesce(sum(memory_mb) FILTER (WHERE desired = 'running'), 0)::bigint AS memory_mb,
       coalesce(sum(gpu) FILTER (WHERE desired = 'running'), 0)::bigint AS gpu
FROM workspaces
WHERE owner_id = $1 AND deleted_at IS NULL;

-- name: ListOwnedWorkspaces :many
SELECT id FROM workspaces WHERE owner_id = $1 AND deleted_at IS NULL;

-- name: RecordActivity :exec
UPDATE workspaces SET last_active_at = greatest(last_active_at, to_timestamp(@seen::bigint))
WHERE id = @id;

-- name: LockIdle :many
SELECT id FROM workspaces
WHERE desired = 'running' AND deleted_at IS NULL AND idle_timeout_s > 0
  AND last_active_at < now() - make_interval(secs => idle_timeout_s)
FOR UPDATE SKIP LOCKED;
