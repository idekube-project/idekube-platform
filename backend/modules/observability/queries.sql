-- name: AcquireLease :one
-- Acquires or renews a transactional lease row (PgBouncer transaction-pool safe).
-- Returns no rows when another owner holds a non-expired lease.
INSERT INTO observability_leases (name, owner, lease_until)
VALUES (@name, @owner, now() + make_interval(secs => @ttl_s::double precision))
ON CONFLICT (name) DO UPDATE
    SET owner = excluded.owner, lease_until = excluded.lease_until
WHERE observability_leases.owner = excluded.owner
   OR observability_leases.lease_until <= now()
RETURNING owner;

-- name: ReleaseLease :exec
DELETE FROM observability_leases WHERE name = @name AND owner = @owner;

-- name: LockUsage :exec
-- Cap and replace samples from concurrent agent replicas together.
SELECT pg_advisory_xact_lock(hashtextextended('observability:usage:' || @worker_id::text, 0));

-- name: TrimNodes :exec
DELETE FROM observability_nodes t WHERE t.worker_id = @worker_id::uuid AND t.name IN (
    SELECT s.name FROM observability_nodes s WHERE s.worker_id = @worker_id
    ORDER BY s.at DESC, s.name OFFSET @keep_rows
);

-- name: TrimStorageClasses :exec
DELETE FROM observability_storage_classes t WHERE t.worker_id = @worker_id::uuid AND t.storage_class IN (
    SELECT s.storage_class FROM observability_storage_classes s WHERE s.worker_id = @worker_id
    ORDER BY s.at DESC, s.storage_class OFFSET @keep_rows
);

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
WHERE observability_workspaces.at <= excluded.at OR observability_workspaces.at > now() + interval '1 minute';

-- name: RecordVolumes :exec
-- Change-filtered upsert: skips writes when used_mb changed < 1% within 4m
-- (leaving a 1m safety margin below the 5m fresh window) and no metadata or
-- volume-full alert threshold crossing occurred.
INSERT INTO observability_volumes (volume_id, worker_id, at, used_mb, capacity_mb, storage_class, shared)
SELECT v.id, v.worker_id, @at, u.used_mb, u.capacity_mb,
    CASE WHEN u.storage_class <> '' THEN u.storage_class ELSE v.class END,
    (u.shared OR v.shared)
FROM jsonb_to_recordset(@rows::jsonb)
    AS u(id text, used_mb bigint, capacity_mb bigint, storage_class text, shared boolean)
JOIN volumes v ON v.id = u.id AND v.worker_id = @worker_id
ON CONFLICT (volume_id) DO UPDATE SET
    at = excluded.at,
    used_mb = excluded.used_mb,
    capacity_mb = excluded.capacity_mb,
    storage_class = excluded.storage_class,
    shared = excluded.shared
WHERE observability_volumes.at > now() + interval '1 minute'
   OR (observability_volumes.at <= excluded.at
  AND (
      observability_volumes.at < excluded.at - interval '4 minutes'
      OR observability_volumes.capacity_mb <> excluded.capacity_mb
      OR observability_volumes.storage_class <> excluded.storage_class
      OR observability_volumes.shared <> excluded.shared
      OR (
          observability_volumes.used_mb <> excluded.used_mb
          AND (
              abs(observability_volumes.used_mb::numeric - excluded.used_mb) * 100 >= observability_volumes.capacity_mb
          )
      )
      OR (
          @alert_percent::bigint > 0
          AND (
              (NOT observability_volumes.alerted AND excluded.capacity_mb > 0 AND excluded.used_mb::numeric * 100 >= excluded.capacity_mb::numeric * @alert_percent::bigint)
              OR (observability_volumes.alerted AND excluded.capacity_mb > 0 AND excluded.used_mb::numeric * 100 < excluded.capacity_mb::numeric * @alert_clear_percent::bigint)
          )
      )
  ));

-- name: RecordStorageClasses :exec
INSERT INTO observability_storage_classes (worker_id, storage_class, shared, at, physical_used_mb, physical_capacity_mb)
SELECT @worker_id, u.storage_class, u.shared, @at, u.physical_used_mb, u.physical_capacity_mb
FROM jsonb_to_recordset(@rows::jsonb)
    AS u(storage_class text, shared boolean, physical_used_mb bigint, physical_capacity_mb bigint)
WHERE u.storage_class <> ''
ON CONFLICT (worker_id, storage_class) DO UPDATE SET
    shared = excluded.shared,
    at = excluded.at,
    physical_used_mb = excluded.physical_used_mb,
    physical_capacity_mb = excluded.physical_capacity_mb
WHERE observability_storage_classes.at <= excluded.at OR observability_storage_classes.at > now() + interval '1 minute';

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
WHERE observability_nodes.at <= excluded.at OR observability_nodes.at > now() + interval '1 minute';

-- name: ForgetWorkspaces :exec
-- Once a sample is told whole, the workspaces it left out no longer run.
DELETE FROM observability_workspaces WHERE worker_id = @worker_id AND at < @at;

-- name: ForgetNodes :exec
DELETE FROM observability_nodes WHERE worker_id = @worker_id AND at < @at;

-- name: ForgetStorageClasses :exec
DELETE FROM observability_storage_classes WHERE worker_id = @worker_id AND at < @at;

-- name: Filling :many
-- The volumes of a worker at least this full whose people were not told.
SELECT o.volume_id, o.used_mb, o.capacity_mb, v.name, v.team_id, v.created_by
FROM observability_volumes o
JOIN volumes v ON v.id = o.volume_id
WHERE o.worker_id = @worker_id AND NOT o.alerted AND o.capacity_mb > 0
  AND o.used_mb::numeric * 100 >= o.capacity_mb::numeric * @percent::bigint;

-- name: SetAlerted :exec
UPDATE observability_volumes SET alerted = true WHERE volume_id = $1;

-- name: ClearAlerted :exec
-- A volume that was emptied enough may be told of again.
UPDATE observability_volumes SET alerted = false
WHERE worker_id = @worker_id AND alerted AND used_mb::numeric * 100 < capacity_mb::numeric * @below_percent::bigint;

-- name: Nodes :many
SELECT n.*, w.name AS worker_name, w.title AS worker_title
FROM observability_nodes n JOIN workers w ON w.id = n.worker_id
WHERE n.at > now() - make_interval(secs => @fresh_s::double precision)
ORDER BY w.name, n.name
LIMIT 10000;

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
WHERE o.capacity_mb > 0 AND o.used_mb::numeric * 100 >= o.capacity_mb::numeric * @percent::bigint
ORDER BY o.used_mb::double precision / o.capacity_mb DESC
LIMIT @lim;

-- name: WorkspaceUsage :one
SELECT o.*, w.team_id, w.created_by
FROM workspaces w LEFT JOIN observability_workspaces o ON o.workspace_id = w.id
WHERE w.id = $1;

-- name: VolumeUsages :many
SELECT * FROM observability_volumes WHERE volume_id = ANY(@ids::text[]);

-- name: WorkerWorkspaceAggregates :many
-- Worker-level workspace resource totals computed in PostgreSQL.
SELECT k.name AS worker,
    count(*)::bigint AS workspaces,
    least(coalesce(sum(o.cpu_m), 0), 9223372036854775807)::bigint AS cpu_m,
    least(coalesce(sum(o.memory_mb), 0), 9223372036854775807)::bigint AS memory_mb,
    least(coalesce(sum(o.rx_bps), 0), 9223372036854775807)::bigint AS rx_bps,
    least(coalesce(sum(o.tx_bps), 0), 9223372036854775807)::bigint AS tx_bps,
    least(coalesce(sum(o.gpu_memory_mb), 0), 9223372036854775807)::bigint AS gpu_memory_mb
FROM observability_workspaces o
JOIN workspaces w ON w.id = o.workspace_id
JOIN workers k ON k.id = o.worker_id
WHERE o.at > now() - make_interval(secs => @fresh_s::double precision)
GROUP BY k.name;

-- name: TeamWorkspaceAggregates :many
-- Personal teams collapse into __personal__ in SQL before crossing the wire.
SELECT k.name AS worker,
    (CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.id::text END)::text AS team_key,
    (CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.name::text END)::text AS team_name,
    (t.personal_user_id IS NOT NULL)::boolean AS personal,
    count(*)::bigint AS workspaces,
    least(coalesce(sum(o.cpu_m), 0), 9223372036854775807)::bigint AS cpu_m,
    least(coalesce(sum(o.memory_mb), 0), 9223372036854775807)::bigint AS memory_mb,
    least(coalesce(sum(o.rx_bps), 0), 9223372036854775807)::bigint AS rx_bps,
    least(coalesce(sum(o.tx_bps), 0), 9223372036854775807)::bigint AS tx_bps,
    least(coalesce(sum(o.gpu_memory_mb), 0), 9223372036854775807)::bigint AS gpu_memory_mb
FROM observability_workspaces o
JOIN workspaces w ON w.id = o.workspace_id
JOIN teams t ON t.id = w.team_id
JOIN workers k ON k.id = o.worker_id
WHERE o.at > now() - make_interval(secs => @fresh_s::double precision)
GROUP BY k.name,
    CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.id::text END,
    CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.name::text END,
    (t.personal_user_id IS NOT NULL);

-- name: TeamVolumeAggregates :many
-- Shared RWX/NFS volumes are deduplicated by max per (worker, team, storage_class)
-- while dedicated RWO volumes are summed, preventing N-times shared filesystem inflation.
WITH per_class AS (
    SELECT k.name AS worker,
        (CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.id::text END)::text AS team_key,
        (CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.name::text END)::text AS team_name,
        (t.personal_user_id IS NOT NULL)::boolean AS personal,
        coalesce(NULLIF(o.storage_class, ''), NULLIF(v.class, ''), 'default')::text AS storage_class,
        (o.shared OR v.shared) AS is_shared,
        least(CASE WHEN (o.shared OR v.shared) THEN max(o.used_mb) ELSE sum(o.used_mb) END, 9223372036854775807)::bigint AS used_mb,
        least(CASE WHEN (o.shared OR v.shared) THEN max(o.capacity_mb) ELSE sum(o.capacity_mb) END, 9223372036854775807)::bigint AS capacity_mb
    FROM observability_volumes o
    JOIN volumes v ON v.id = o.volume_id
    JOIN teams t ON t.id = v.team_id
    JOIN workers k ON k.id = o.worker_id
    WHERE o.at > now() - make_interval(secs => @fresh_s::double precision)
    GROUP BY k.name,
        CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.id::text END,
        CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.name::text END,
        (t.personal_user_id IS NOT NULL),
        coalesce(NULLIF(o.storage_class, ''), NULLIF(v.class, ''), 'default'),
        (o.shared OR v.shared)
)
SELECT worker, team_key::text AS team_key, team_name::text AS team_name, personal,
    least(coalesce(sum(used_mb), 0), 9223372036854775807)::bigint AS used_mb,
    least(coalesce(sum(capacity_mb), 0), 9223372036854775807)::bigint AS capacity_mb
FROM per_class
GROUP BY worker, team_key, team_name, personal;

-- name: StorageClassNominal :many
-- Nominal requested storage bytes split into mounted and unmounted PVCs per (worker, storage_class).
SELECT k.name AS worker,
    coalesce(NULLIF(v.class, ''), 'default')::text AS storage_class,
    coalesce(sum(v.size_mb), 0)::bigint AS nominal_mb,
    coalesce(sum(v.size_mb) FILTER (WHERE EXISTS (SELECT 1 FROM volume_mounts m WHERE m.volume_id = v.id)), 0)::bigint AS mounted_mb,
    coalesce(sum(v.size_mb) FILTER (WHERE NOT EXISTS (SELECT 1 FROM volume_mounts m WHERE m.volume_id = v.id)), 0)::bigint AS unmounted_mb
FROM volumes v
JOIN workers k ON k.id = v.worker_id
WHERE v.deleted_at IS NULL AND v.phase <> 'archived'
GROUP BY k.name, coalesce(NULLIF(v.class, ''), 'default');

-- name: StorageClassPhysical :many
-- Physical storage backend totals per (worker, storage_class), preferring direct
-- deduplicated agent reports and falling back to deduplicated volume samples.
WITH direct AS (
    SELECT k.name AS worker,
        coalesce(NULLIF(s.storage_class, ''), 'default')::text AS storage_class,
        s.shared,
        s.physical_used_mb,
        s.physical_capacity_mb
    FROM observability_storage_classes s
    JOIN workers k ON k.id = s.worker_id
    WHERE s.at > now() - make_interval(secs => @fresh_s::double precision)
),
fallback AS (
    SELECT k.name AS worker,
        coalesce(NULLIF(o.storage_class, ''), NULLIF(v.class, ''), 'default')::text AS storage_class,
        bool_or(o.shared OR v.shared)::boolean AS shared,
        least(CASE WHEN bool_or(o.shared OR v.shared) THEN max(o.used_mb) ELSE sum(o.used_mb) END, 9223372036854775807)::bigint AS physical_used_mb,
        least(CASE WHEN bool_or(o.shared OR v.shared) THEN max(o.capacity_mb) ELSE sum(o.capacity_mb) END, 9223372036854775807)::bigint AS physical_capacity_mb
    FROM observability_volumes o
    JOIN volumes v ON v.id = o.volume_id
    JOIN workers k ON k.id = o.worker_id
    WHERE o.at > now() - make_interval(secs => @fresh_s::double precision)
    GROUP BY k.name, coalesce(NULLIF(o.storage_class, ''), NULLIF(v.class, ''), 'default')
)
SELECT worker, storage_class::text AS storage_class, shared, physical_used_mb, physical_capacity_mb FROM direct
UNION ALL
SELECT f.worker, f.storage_class::text AS storage_class, f.shared, f.physical_used_mb, f.physical_capacity_mb
FROM fallback f
WHERE NOT EXISTS (
    SELECT 1 FROM direct d WHERE d.worker = f.worker AND d.storage_class = f.storage_class
);

-- name: WorkspaceActivityTiers :many
-- Classifies running workspaces by fusing gateway activity, pod network I/O, and CPU/GPU usage.
WITH classified AS (
    SELECT k.name AS worker,
        CASE
            WHEN w.last_active_at > now() - interval '5 minutes'
                AND (w.disconnected_at IS NULL OR w.disconnected_at < w.last_active_at)
                THEN 'interactive_active'
            WHEN coalesce(o.rx_bps, 0)::numeric + coalesce(o.tx_bps, 0) >= 1024
                THEN 'agent_outbound_active'
            WHEN coalesce(o.cpu_m, 0) >= 50 OR coalesce(o.gpu_busy_percent, 0) >= 5
                THEN 'compute_active'
            WHEN w.disconnected_at IS NULL
                THEN 'idle_connected'
            ELSE 'idle_zombie'
        END AS tier,
        coalesce(o.memory_mb, w.memory_mb)::bigint AS mem_mb
    FROM workspaces w
    JOIN workers k ON k.id = w.worker_id
    LEFT JOIN observability_workspaces o
        ON o.workspace_id = w.id
       AND o.at > now() - make_interval(secs => @fresh_s::double precision)
    WHERE w.deleted_at IS NULL AND w.phase = 'running'
)
SELECT worker, tier::text AS tier,
    count(*)::bigint AS workspaces,
    least(coalesce(sum(mem_mb), 0), 9223372036854775807)::bigint AS memory_mb
FROM classified
GROUP BY worker, tier;

-- name: StateDriftCounts :many
-- Control-plane vs worker-cluster state drift counts across tables below observability.
WITH workers_reporting AS (
    SELECT DISTINCT worker_id FROM observability_nodes
    WHERE at > now() - make_interval(secs => @fresh_s::double precision)
    UNION
    SELECT DISTINCT worker_id FROM observability_workspaces
    WHERE at > now() - make_interval(secs => @fresh_s::double precision)
)
SELECT k.name AS worker, 'db_running_k8s_missing'::text AS kind, count(*)::bigint AS n
FROM workspaces w
JOIN workers k ON k.id = w.worker_id
JOIN workers_reporting r ON r.worker_id = k.id
LEFT JOIN observability_workspaces o
    ON o.workspace_id = w.id
   AND o.at > now() - make_interval(secs => @fresh_s::double precision)
WHERE w.deleted_at IS NULL
  AND w.phase = 'running'
  AND w.started_at IS NOT NULL
  AND w.started_at < now() - interval '3 minutes'
  AND worker_online(k.seen_at)
  AND o.workspace_id IS NULL
GROUP BY k.name
UNION ALL
SELECT k.name AS worker, 'k8s_running_db_missing'::text AS kind,
    (coalesce((SELECT sum((e->>'objects')::bigint) FROM jsonb_array_elements(k.strangers) e), 0) + (
        SELECT count(*) FROM observability_workspaces o
        JOIN workspaces w ON w.id = o.workspace_id
        WHERE o.worker_id = k.id
          AND o.at > now() - make_interval(secs => @fresh_s::double precision)
          AND w.phase NOT IN ('running', 'starting', 'stopping')
    ))::bigint AS n
FROM workers k
UNION ALL
SELECT k.name AS worker, 'orphan_unmounted_pvc'::text AS kind, count(*)::bigint AS n
FROM volumes v
JOIN workers k ON k.id = v.worker_id
WHERE v.deleted_at IS NULL
  AND v.phase IN ('ready', 'lost')
  AND NOT EXISTS (SELECT 1 FROM volume_mounts m WHERE m.volume_id = v.id)
GROUP BY k.name
UNION ALL
SELECT k.name AS worker, 'soft_deleted_non_terminal'::text AS kind,
    ((
        SELECT count(*) FROM workspaces w
        WHERE w.worker_id = k.id AND w.deleted_at IS NOT NULL
          AND w.deleted_at < now() - interval '15 minutes'
    ) + (
        SELECT count(*) FROM volumes v
        WHERE v.worker_id = k.id AND v.deleted_at IS NOT NULL
          AND v.deleted_at < now() - interval '15 minutes'
    ))::bigint AS n
FROM workers k;

-- name: FreshNodesCapped :many
SELECT n.*, k.name AS worker_name
FROM workers k
JOIN LATERAL (
    SELECT * FROM observability_nodes
    WHERE worker_id = k.id AND at > now() - make_interval(secs => @fresh_s::double precision)
    ORDER BY name LIMIT @lim
) n ON true
ORDER BY k.name, n.name;

-- name: CountFreshNodes :one
SELECT count(*)::bigint
FROM observability_nodes
WHERE at > now() - make_interval(secs => @fresh_s::double precision);

-- name: FreshWorkspacesCapped :many
-- Opt-in high-cardinality per-workspace rows, strictly capped by LIMIT.
SELECT o.workspace_id, k.name AS worker,
    (CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.id::text END)::text AS team_key,
    (CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.name::text END)::text AS team_name,
    (t.personal_user_id IS NOT NULL)::boolean AS personal,
    o.cpu_m, o.memory_mb, o.rx_bps, o.tx_bps, o.gpu_busy_percent, o.gpu_memory_mb
FROM observability_workspaces o
JOIN workspaces w ON w.id = o.workspace_id
JOIN teams t ON t.id = w.team_id
JOIN workers k ON k.id = o.worker_id
WHERE o.at > now() - make_interval(secs => @fresh_s::double precision)
ORDER BY o.cpu_m DESC, o.memory_mb DESC, o.workspace_id
LIMIT @lim;

-- name: CountFreshWorkspaces :one
SELECT count(*)::bigint
FROM observability_workspaces
WHERE at > now() - make_interval(secs => @fresh_s::double precision);

-- name: FreshVolumesCapped :many
-- Opt-in high-cardinality per-volume rows, strictly capped by LIMIT.
SELECT o.volume_id, k.name AS worker,
    (CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.id::text END)::text AS team_key,
    (CASE WHEN t.personal_user_id IS NOT NULL THEN '__personal__' ELSE t.name::text END)::text AS team_name,
    (t.personal_user_id IS NOT NULL)::boolean AS personal,
    o.used_mb, o.capacity_mb
FROM observability_volumes o
JOIN volumes v ON v.id = o.volume_id
JOIN teams t ON t.id = v.team_id
JOIN workers k ON k.id = o.worker_id
WHERE o.at > now() - make_interval(secs => @fresh_s::double precision)
ORDER BY o.used_mb DESC, o.volume_id
LIMIT @lim;

-- name: CountFreshVolumes :one
SELECT count(*)::bigint
FROM observability_volumes
WHERE at > now() - make_interval(secs => @fresh_s::double precision);

-- name: WorkersOverview :many
SELECT name, state, worker_online(seen_at)::boolean AS online
FROM workers
ORDER BY name;

-- name: WorkspacePhaseCounts :many
SELECT phase, count(*)::bigint AS n
FROM workspaces
WHERE deleted_at IS NULL
GROUP BY phase;
