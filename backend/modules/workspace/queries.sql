-- name: GetWorkspace :one
SELECT sqlc.embed(w), coalesce(u.username, '')::text AS creator_name, t.name AS team_name,
       (t.personal_user_id IS NOT NULL)::boolean AS personal,
       -- Only there is it the creator's alone: anyone else who may open it
       -- could read what is handed to it for the creator.
       coalesce(t.personal_user_id = w.created_by, false)::boolean AS creators_own, sqlc.embed(k),
       coalesce(k.seen_at > now() - interval '90 seconds', false)::boolean AS worker_online
FROM workspaces w JOIN teams t ON t.id = w.team_id LEFT JOIN users u ON u.id = w.created_by
     JOIN workers k ON k.id = w.worker_id
WHERE w.id = $1;

-- name: ListWorkspaces :many
SELECT sqlc.embed(w), coalesce(u.username, '')::text AS creator_name, t.name AS team_name,
       (t.personal_user_id IS NOT NULL)::boolean AS personal,
       coalesce(t.personal_user_id = w.created_by, false)::boolean AS creators_own, sqlc.embed(k),
       coalesce(k.seen_at > now() - interval '90 seconds', false)::boolean AS worker_online
FROM workspaces w JOIN teams t ON t.id = w.team_id LEFT JOIN users u ON u.id = w.created_by
     JOIN workers k ON k.id = w.worker_id
WHERE (sqlc.narg('member')::uuid IS NULL
       OR w.team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member')))
  AND (sqlc.narg('team_id')::uuid IS NULL OR w.team_id = sqlc.narg('team_id'))
  AND (@phase::text = '' OR w.phase = @phase)
  AND (@q::text = '' OR w.name ILIKE '%' || @q || '%' OR w.id ILIKE '%' || @q || '%'
       OR u.username ILIKE '%' || @q || '%')
ORDER BY w.created_at DESC, w.id
LIMIT @lim OFFSET @off;

-- name: CountWorkspaces :one
SELECT count(*)
FROM workspaces w LEFT JOIN users u ON u.id = w.created_by
WHERE (sqlc.narg('member')::uuid IS NULL
       OR w.team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member')))
  AND (sqlc.narg('team_id')::uuid IS NULL OR w.team_id = sqlc.narg('team_id'))
  AND (@phase::text = '' OR w.phase = @phase)
  AND (@q::text = '' OR w.name ILIKE '%' || @q || '%' OR w.id ILIKE '%' || @q || '%'
       OR u.username ILIKE '%' || @q || '%');

-- name: CreateWorkspace :exec
INSERT INTO workspaces (id, team_id, created_by, name, description, template_id, template_revision, spec, cpu_m,
                        memory_mb, gpu, accelerator, shm_mb, desired, idle_timeout_s, started_at, worker_id,
                        access_token, sidecar_image)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19);

-- name: UpdateWorkspace :exec
UPDATE workspaces
SET name = $2, description = $3, template_id = $4, template_revision = $5, spec = $6, cpu_m = $7, memory_mb = $8,
    gpu = $9, accelerator = $10, shm_mb = $11, desired = $12, idle_timeout_s = $13, started_at = $14,
    last_active_at = $15, deleted_at = $16, phase = $17, status_message = $18, access_token = $19,
    sidecar_image = $20
WHERE id = $1;

-- name: DeleteWorkspace :exec
DELETE FROM workspaces WHERE id = $1;

-- name: WorkspaceUsage :one
SELECT count(*) AS workspaces,
       coalesce(sum(cpu_m) FILTER (WHERE desired = 'running'), 0)::bigint AS cpu_m,
       coalesce(sum(memory_mb) FILTER (WHERE desired = 'running'), 0)::bigint AS memory_mb
FROM workspaces
WHERE team_id = $1 AND deleted_at IS NULL;

-- What runs and is charged: compute counts from ready on, not while it waits to be scheduled.
-- name: BillableUsage :one
SELECT coalesce(sum(cpu_m), 0)::bigint AS cpu_m, coalesce(sum(memory_mb), 0)::bigint AS memory_mb
FROM workspaces
WHERE team_id = $1 AND deleted_at IS NULL AND phase = 'running';

-- name: BillableDevices :many
SELECT accelerator, sum(gpu)::bigint AS devices
FROM workspaces
WHERE team_id = $1 AND deleted_at IS NULL AND phase = 'running' AND gpu > 0
GROUP BY accelerator;

-- name: DeviceUsage :many
SELECT accelerator, sum(gpu)::bigint AS devices
FROM workspaces
WHERE team_id = $1 AND deleted_at IS NULL AND desired = 'running' AND gpu > 0
GROUP BY accelerator;

-- name: RunningWorkspaces :many
SELECT id FROM workspaces WHERE desired = 'running' AND deleted_at IS NULL;

-- name: ListOwnedWorkspaces :many
SELECT id FROM workspaces WHERE team_id = $1 AND deleted_at IS NULL;

-- name: ListRunningWorkspaces :many
SELECT id FROM workspaces WHERE team_id = $1 AND deleted_at IS NULL AND desired = 'running';

-- name: RecordActivity :exec
UPDATE workspaces SET last_active_at = greatest(last_active_at, to_timestamp(@seen::bigint))
WHERE id = @id;

-- name: LockIdle :many
SELECT id FROM workspaces
WHERE desired = 'running' AND deleted_at IS NULL AND idle_timeout_s > 0
  AND last_active_at < now() - make_interval(secs => idle_timeout_s)
  -- Activity is only seen on workspaces a worker serves on a domain.
  AND worker_id IN (SELECT id FROM workers WHERE domain <> '')
FOR UPDATE SKIP LOCKED;

-- name: MarkUnreachable :execrows
UPDATE workspaces SET phase = 'unreachable', status_code = '', status_message = ''
WHERE phase IN ('running', 'starting') AND deleted_at IS NULL
  AND worker_id IN (SELECT id FROM workers WHERE seen_at IS NULL OR seen_at < now() - make_interval(secs => @after_s::float8));

-- name: ForgetWorkspaces :exec
DELETE FROM workspaces WHERE worker_id = @worker_id;

-- name: OnWorker :many
SELECT id FROM workspaces WHERE id = ANY(@ids::text[]) AND worker_id = @worker_id;

-- name: ListUserVariables :many
SELECT * FROM variables WHERE user_id = @user_id ORDER BY name;

-- name: ListWorkspaceVariables :many
SELECT * FROM variables WHERE workspace_id = @workspace_id ORDER BY name;

-- name: SetUserVariable :one
INSERT INTO variables (user_id, name, value) VALUES (@user_id, @name, @value)
ON CONFLICT (user_id, name) WHERE user_id IS NOT NULL DO UPDATE SET value = EXCLUDED.value
RETURNING *;

-- name: SetWorkspaceVariable :one
INSERT INTO variables (workspace_id, name, value) VALUES (@workspace_id, @name, @value)
ON CONFLICT (workspace_id, name) WHERE workspace_id IS NOT NULL DO UPDATE SET value = EXCLUDED.value
RETURNING *;

-- name: DeleteUserVariable :execrows
DELETE FROM variables WHERE user_id = @user_id AND name = @name;

-- name: DeleteWorkspaceVariable :execrows
DELETE FROM variables WHERE workspace_id = @workspace_id AND name = @name;

-- name: CountUserVariables :one
SELECT count(*) FROM variables WHERE user_id = @user_id;

-- name: CountWorkspaceVariables :one
SELECT count(*) FROM variables WHERE workspace_id = @workspace_id;

-- name: SidecarVariables :many
-- The workspace's own variables, and with creators its creator's.
SELECT v.name, v.value, (v.workspace_id IS NOT NULL)::boolean AS own
FROM variables v JOIN workspaces w ON w.id = @workspace_id
WHERE v.workspace_id = w.id OR @creators::boolean AND v.user_id = w.created_by;
