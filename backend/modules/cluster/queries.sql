-- name: CreateCluster :one
INSERT INTO cluster_clusters (id, team_id, created_by, name, size, worker_id, desired, idle_timeout_s, started_at, ssh_key,
                              ssh_public, shared_volume_id, shared_path, shared_read_only, description, extensions)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
RETURNING *;

-- name: SetCluster :exec
UPDATE cluster_clusters SET name = $2, description = $3, idle_timeout_s = $4 WHERE id = $1;

-- name: AddMember :exec
INSERT INTO cluster_members (cluster_id, workspace_id, rank) VALUES ($1, $2, $3);

-- name: GetCluster :one
SELECT * FROM cluster_clusters
WHERE id = $1
  AND (deleted_at IS NULL OR EXISTS (SELECT 1 FROM cluster_members m WHERE m.cluster_id = cluster_clusters.id));

-- name: LockCluster :one
SELECT * FROM cluster_clusters WHERE id = $1 FOR UPDATE;

-- name: ListClusters :many
SELECT * FROM cluster_clusters
WHERE (deleted_at IS NULL OR EXISTS (SELECT 1 FROM cluster_members m WHERE m.cluster_id = cluster_clusters.id))
  AND (sqlc.narg('member')::uuid IS NULL
       OR team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member')))
  AND (sqlc.narg('team_id')::uuid IS NULL OR team_id = sqlc.narg('team_id'))
  AND (@q::text = '' OR name ILIKE '%' || @q || '%' OR id ILIKE '%' || @q || '%'
       OR description ILIKE '%' || @q || '%')
ORDER BY created_at DESC, id
LIMIT @lim OFFSET @off;

-- name: CountClusters :one
SELECT count(*) FROM cluster_clusters
WHERE (deleted_at IS NULL OR EXISTS (SELECT 1 FROM cluster_members m WHERE m.cluster_id = cluster_clusters.id))
  AND (sqlc.narg('member')::uuid IS NULL
       OR team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member')))
  AND (sqlc.narg('team_id')::uuid IS NULL OR team_id = sqlc.narg('team_id'))
  AND (@q::text = '' OR name ILIKE '%' || @q || '%' OR id ILIKE '%' || @q || '%'
       OR description ILIKE '%' || @q || '%');

-- name: SetDesired :exec
UPDATE cluster_clusters SET desired = $2, stop_reason = $3, started_at = $4 WHERE id = $1;

-- name: MarkClusterDeleting :exec
UPDATE cluster_clusters SET deleted_at = @deleted_at, desired = 'stopped'
WHERE id = @id AND deleted_at IS NULL;

-- name: DeleteCluster :exec
DELETE FROM cluster_clusters WHERE id = $1;

-- name: ClusterOfWorkspace :one
SELECT m.cluster_id, c.team_id
FROM cluster_members m
JOIN cluster_clusters c ON c.id = m.cluster_id
WHERE m.workspace_id = @workspace_id AND c.desired = 'running' AND c.deleted_at IS NULL;

-- name: Nodes :many
-- The nodes of clusters, by rank, as their workspaces are.
SELECT m.cluster_id, m.rank, w.id AS workspace_id, w.name, w.phase, w.desired, w.last_active_at,
       w.status_message, w.cpu_m, w.memory_mb, w.gpu, w.accelerator, w.accelerators, w.shm_mb, w.auto_upgrade
FROM cluster_members m JOIN workspaces w ON w.id = m.workspace_id
WHERE m.cluster_id = ANY(@cluster_ids::text[]) AND w.deleted_at IS NULL
ORDER BY m.cluster_id, m.rank;

-- name: MembershipOf :many
-- The clusters of workspaces, with their size and every node's workspace.
SELECT m.workspace_id, m.rank, c.id AS cluster_id, c.name AS cluster_name, c.size, c.ssh_key, c.ssh_public,
       (SELECT array_agg(o.workspace_id ORDER BY o.rank) FROM cluster_members o WHERE o.cluster_id = c.id)::text[] AS nodes
FROM cluster_members m JOIN cluster_clusters c ON c.id = m.cluster_id
WHERE m.workspace_id = ANY(@workspace_ids::text[]);

-- name: Watched :many
-- Clusters that may need the platform to stop them, all or the one named:
-- meant to run, with how their nodes fare. A node is overdue that was
-- started longer than timeout_s ago and does not run yet, each by its own
-- start: a node added to a running cluster has the time its first ones had.
SELECT c.id, c.team_id, c.idle_timeout_s, c.started_at,
       count(*) FILTER (WHERE w.desired = 'stopped' OR w.deleted_at IS NOT NULL)::bigint AS stopped,
       coalesce(bool_or(w.phase <> 'running' AND w.desired = 'running' AND w.deleted_at IS NULL
                        AND w.started_at < now() - make_interval(secs => @timeout_s::double precision)), false)::boolean AS overdue,
       max(w.last_active_at)::timestamptz AS last_active_at
FROM cluster_clusters c
JOIN cluster_members m ON m.cluster_id = c.id
JOIN workspaces w ON w.id = m.workspace_id
WHERE c.desired = 'running' AND c.deleted_at IS NULL AND (sqlc.narg(id)::text IS NULL OR c.id = sqlc.narg(id)::text)
GROUP BY c.id;

-- name: Orphans :many
-- Clusters that lost every node, or finished deleting all member workspaces.
SELECT c.id FROM cluster_clusters c
WHERE (c.deleted_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM cluster_members m WHERE m.cluster_id = c.id))
   OR (c.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM cluster_members m JOIN workspaces w ON w.id = m.workspace_id
                                            WHERE m.cluster_id = c.id AND w.deleted_at IS NULL));

-- name: DeleteMember :exec
DELETE FROM cluster_members WHERE cluster_id = $1 AND rank = $2;

-- name: SetSize :exec
UPDATE cluster_clusters SET size = $2 WHERE id = $1;

-- name: Mounts :many
-- The volumes the clusters' nodes mount besides their homes, as their first
-- one does.
SELECT m.cluster_id, v.volume_id, v.mount_path, v.sub_path, v.read_only
FROM cluster_members m
JOIN volume_mounts v ON v.workspace_id = m.workspace_id
JOIN volumes o ON o.id = v.volume_id
WHERE m.cluster_id = ANY(@cluster_ids::text[]) AND m.rank = 0 AND NOT o.auto_delete
ORDER BY m.cluster_id, v.mount_path;

-- name: ListClustersForReseal :many
SELECT id, ssh_key FROM cluster_clusters ORDER BY id;

-- name: GetClusterSSHKey :one
SELECT ssh_key FROM cluster_clusters WHERE id = @id;

-- name: UpdateClusterSSHKey :execrows
UPDATE cluster_clusters SET ssh_key = @ssh_key WHERE id = @id AND ssh_key IS NOT DISTINCT FROM @old_ssh_key;
