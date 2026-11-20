-- name: GetVolume :one
SELECT * FROM volumes WHERE id = $1;

-- name: ListVolumes :many
SELECT * FROM volumes
WHERE (sqlc.narg('member')::uuid IS NULL
       OR team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member')))
  AND (sqlc.narg('team_id')::uuid IS NULL OR team_id = sqlc.narg('team_id'))
  AND (@workspace_id::text = '' OR workspace_id = @workspace_id)
  AND (@q::text = '' OR name ILIKE '%' || @q || '%' OR id ILIKE '%' || @q || '%')
ORDER BY created_at DESC, id
LIMIT @lim OFFSET @off;

-- name: CountVolumes :one
SELECT count(*) FROM volumes
WHERE (sqlc.narg('member')::uuid IS NULL
       OR team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member')))
  AND (sqlc.narg('team_id')::uuid IS NULL OR team_id = sqlc.narg('team_id'))
  AND (@workspace_id::text = '' OR workspace_id = @workspace_id)
  AND (@q::text = '' OR name ILIKE '%' || @q || '%' OR id ILIKE '%' || @q || '%');

-- name: CreateVolume :one
INSERT INTO volumes (id, team_id, created_by, name, size_mb, class, workspace_id, mount_path, auto_delete, worker_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;

-- name: UpdateVolume :one
UPDATE volumes SET name = $2, size_mb = $3, workspace_id = $4, mount_path = $5, auto_delete = $6
WHERE id = $1
RETURNING *;

-- name: MarkVolumeDeleted :exec
UPDATE volumes SET deleted_at = now(), phase = 'deleting', workspace_id = NULL WHERE id = $1;

-- name: DeleteVolume :exec
DELETE FROM volumes WHERE id = $1;

-- name: StorageUsage :one
SELECT coalesce(sum(size_mb), 0)::bigint FROM volumes WHERE team_id = $1 AND deleted_at IS NULL;

-- name: ListOwnedVolumes :many
SELECT id FROM volumes WHERE team_id = $1 AND deleted_at IS NULL;

-- name: ListMounts :many
SELECT * FROM volumes WHERE workspace_id = $1 AND deleted_at IS NULL ORDER BY mount_path;

-- name: ListAttached :many
SELECT * FROM volumes WHERE workspace_id = $1;

-- name: MountPathTaken :one
SELECT EXISTS (SELECT 1 FROM volumes WHERE workspace_id = $1 AND mount_path = $2 AND id <> $3);

-- A volume mounted by a running workspace is in use; recorded to the few minutes.
-- name: MarkUsed :exec
UPDATE volumes SET last_used_at = now()
WHERE workspace_id = ANY(@workspace_ids::text[]) AND deleted_at IS NULL
  AND last_used_at < now() - interval '5 minutes';

-- name: ForgetVolumes :exec
DELETE FROM volumes WHERE worker_id = @worker_id;

-- name: WorkerLoads :many
SELECT worker_id, count(*)::bigint AS volumes
FROM volumes
WHERE deleted_at IS NULL
GROUP BY worker_id;

-- name: HeldBy :many
-- The rows of a worker, as a snapshot of its cluster is compared with them.
SELECT id, generation, phase, (deleted_at IS NOT NULL)::boolean AS deleted
FROM volumes WHERE worker_id = @worker_id;

