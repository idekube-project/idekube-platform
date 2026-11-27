-- name: RecordWorkspaces :exec
-- What a worker's agent said its running workspaces use; a workspace of
-- another worker, or gone, is left out.
INSERT INTO observability_workspaces (workspace_id, worker_id, at, cpu_m, memory_mb, rx_bps, tx_bps, gpu_busy_percent, gpu_memory_mb)
SELECT w.id, w.worker_id, @at, u.cpu_m, u.memory_mb, u.rx_bps, u.tx_bps, u.gpu_busy_percent, u.gpu_memory_mb
FROM jsonb_to_recordset(@rows::jsonb)
    AS u(id text, cpu_m bigint, memory_mb bigint, rx_bps bigint, tx_bps bigint, gpu_busy_percent integer, gpu_memory_mb bigint)
JOIN workspaces w ON w.id = u.id AND w.worker_id = @worker_id
ON CONFLICT (workspace_id) DO UPDATE SET worker_id = excluded.worker_id, at = excluded.at, cpu_m = excluded.cpu_m,
    memory_mb = excluded.memory_mb, rx_bps = excluded.rx_bps, tx_bps = excluded.tx_bps,
    gpu_busy_percent = excluded.gpu_busy_percent, gpu_memory_mb = excluded.gpu_memory_mb
WHERE observability_workspaces.at <= excluded.at;

-- name: RecordVolumes :exec
INSERT INTO observability_volumes (volume_id, worker_id, at, used_mb, capacity_mb)
SELECT v.id, v.worker_id, @at, u.used_mb, u.capacity_mb
FROM jsonb_to_recordset(@rows::jsonb) AS u(id text, used_mb bigint, capacity_mb bigint)
JOIN volumes v ON v.id = u.id AND v.worker_id = @worker_id
ON CONFLICT (volume_id) DO UPDATE SET at = excluded.at, used_mb = excluded.used_mb, capacity_mb = excluded.capacity_mb
WHERE observability_volumes.at <= excluded.at;

-- name: RecordNodes :exec
INSERT INTO observability_nodes (worker_id, name, at, cpu_m, memory_mb, allocatable_cpu_m, allocatable_memory_mb,
    fs_used_mb, fs_capacity_mb, gpu_count, gpu_used, gpu_busy_percent, gpu_memory_used_mb, gpu_memory_total_mb)
SELECT @worker_id, u.name, @at, u.cpu_m, u.memory_mb, u.allocatable_cpu_m, u.allocatable_memory_mb,
    u.fs_used_mb, u.fs_capacity_mb, u.gpu_count, u.gpu_used, u.gpu_busy_percent, u.gpu_memory_used_mb, u.gpu_memory_total_mb
FROM jsonb_to_recordset(@rows::jsonb)
    AS u(name text, cpu_m bigint, memory_mb bigint, allocatable_cpu_m bigint, allocatable_memory_mb bigint,
         fs_used_mb bigint, fs_capacity_mb bigint, gpu_count integer, gpu_used integer, gpu_busy_percent integer,
         gpu_memory_used_mb bigint, gpu_memory_total_mb bigint)
ON CONFLICT (worker_id, name) DO UPDATE SET at = excluded.at, cpu_m = excluded.cpu_m, memory_mb = excluded.memory_mb,
    allocatable_cpu_m = excluded.allocatable_cpu_m, allocatable_memory_mb = excluded.allocatable_memory_mb,
    fs_used_mb = excluded.fs_used_mb, fs_capacity_mb = excluded.fs_capacity_mb,
    gpu_count = excluded.gpu_count, gpu_used = excluded.gpu_used, gpu_busy_percent = excluded.gpu_busy_percent,
    gpu_memory_used_mb = excluded.gpu_memory_used_mb, gpu_memory_total_mb = excluded.gpu_memory_total_mb
WHERE observability_nodes.at <= excluded.at;

-- name: ForgetWorkspaces :exec
-- Once a sample is told whole, the workspaces it left out no longer run.
DELETE FROM observability_workspaces WHERE worker_id = @worker_id AND at < @at;

-- name: ForgetNodes :exec
DELETE FROM observability_nodes WHERE worker_id = @worker_id AND at < @at;

-- name: Filling :many
-- The volumes of a worker at least this full whose people were not told.
SELECT o.volume_id, o.used_mb, o.capacity_mb, v.name, v.team_id, v.created_by
FROM observability_volumes o
JOIN volumes v ON v.id = o.volume_id
WHERE o.worker_id = @worker_id AND NOT o.alerted AND o.capacity_mb > 0
  AND o.used_mb * 100 >= o.capacity_mb * @percent::bigint;

-- name: SetAlerted :exec
UPDATE observability_volumes SET alerted = true WHERE volume_id = $1;

-- name: ClearAlerted :exec
-- A volume that was emptied enough may be told of again.
UPDATE observability_volumes SET alerted = false
WHERE worker_id = @worker_id AND alerted AND used_mb * 100 < capacity_mb * @below_percent::bigint;

-- name: Nodes :many
SELECT n.*, w.name AS worker_name, w.title AS worker_title
FROM observability_nodes n JOIN workers w ON w.id = n.worker_id
WHERE n.at > now() - make_interval(secs => @fresh_s::double precision)
ORDER BY w.name, n.name;

-- name: TopWorkspaces :many
SELECT o.*, w.name, w.team_id, t.name AS team_name, k.name AS worker_name,
    w.cpu_m AS limit_cpu_m, w.memory_mb AS limit_memory_mb
FROM observability_workspaces o
JOIN workspaces w ON w.id = o.workspace_id
JOIN teams t ON t.id = w.team_id
JOIN workers k ON k.id = o.worker_id
WHERE o.at > now() - make_interval(secs => @fresh_s::double precision)
  AND (sqlc.narg(worker_id)::uuid IS NULL OR o.worker_id = sqlc.narg(worker_id))
ORDER BY CASE WHEN @by::text = 'memory' THEN o.memory_mb WHEN @by::text = 'gpu' THEN o.gpu_busy_percent::bigint ELSE o.cpu_m END DESC
LIMIT @lim;

-- name: FullVolumes :many
SELECT o.*, v.name, v.team_id, t.name AS team_name, k.name AS worker_name
FROM observability_volumes o
JOIN volumes v ON v.id = o.volume_id
JOIN teams t ON t.id = v.team_id
JOIN workers k ON k.id = o.worker_id
WHERE o.capacity_mb > 0 AND o.used_mb * 100 >= o.capacity_mb * @percent::bigint
ORDER BY o.used_mb::double precision / o.capacity_mb DESC
LIMIT @lim;

-- name: WorkspaceUsage :one
SELECT o.*, w.team_id, w.created_by
FROM workspaces w LEFT JOIN observability_workspaces o ON o.workspace_id = w.id
WHERE w.id = $1;

-- name: VolumeUsages :many
SELECT * FROM observability_volumes WHERE volume_id = ANY(@ids::text[]);

-- name: Fresh :many
-- Everything measured lately, for the metrics.
SELECT 'workspace'::text AS kind, o.workspace_id AS id, k.name AS worker, w.team_id::text AS team,
    o.cpu_m AS a, o.memory_mb AS b, o.rx_bps AS c, o.tx_bps AS d,
    o.gpu_busy_percent::bigint AS e, o.gpu_memory_mb AS f, 0::bigint AS g, 0::bigint AS h,
    0::bigint AS i, 0::bigint AS j, 0::bigint AS k
FROM observability_workspaces o JOIN workspaces w ON w.id = o.workspace_id JOIN workers k ON k.id = o.worker_id
WHERE o.at > now() - make_interval(secs => @fresh_s::double precision)
UNION ALL
SELECT 'volume', o.volume_id, k.name, v.team_id::text, o.used_mb, o.capacity_mb, 0, 0, 0, 0, 0, 0, 0, 0, 0
FROM observability_volumes o JOIN volumes v ON v.id = o.volume_id JOIN workers k ON k.id = o.worker_id
WHERE o.at > now() - make_interval(secs => @fresh_s::double precision)
UNION ALL
SELECT 'node', n.name, k.name, '', n.cpu_m, n.memory_mb, n.allocatable_cpu_m, n.allocatable_memory_mb,
    n.fs_used_mb, n.fs_capacity_mb, n.gpu_count::bigint, n.gpu_used::bigint, n.gpu_busy_percent::bigint,
    n.gpu_memory_used_mb, n.gpu_memory_total_mb
FROM observability_nodes n JOIN workers k ON k.id = n.worker_id
WHERE n.at > now() - make_interval(secs => @fresh_s::double precision);

-- name: TeamTraffic :one
-- What a team's workspaces send and receive a second, by their fresh samples.
SELECT coalesce(sum(o.rx_bps + o.tx_bps), 0)::bigint
FROM observability_workspaces o JOIN workspaces w ON w.id = o.workspace_id
WHERE w.team_id = @team_id AND o.at > now() - make_interval(secs => @within::double precision);
