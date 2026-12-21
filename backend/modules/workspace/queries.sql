-- name: GetWorkspace :one
SELECT sqlc.embed(w), coalesce(u.username, '')::text AS creator_name, t.name AS team_name,
       (t.personal_user_id IS NOT NULL)::boolean AS personal,
       -- Only there is it the creator's alone: anyone else who may open it
       -- could read what is handed to it for the creator. A disabled
       -- creator hands it nothing.
       coalesce(t.personal_user_id = w.created_by AND u.status = 'active', false)::boolean AS creators_own,
       coalesce(u.status = 'active', false)::boolean AS creator_active, sqlc.embed(k),
       worker_online(k.seen_at) AS worker_online, p.published AS latest_revision
FROM workspaces w JOIN teams t ON t.id = w.team_id LEFT JOIN users u ON u.id = w.created_by
     JOIN workers k ON k.id = w.worker_id LEFT JOIN templates p ON p.id = w.template_id AND p.enabled
WHERE w.id = $1;

-- name: LockWorkspace :one
SELECT sqlc.embed(w), coalesce(u.username, '')::text AS creator_name, t.name AS team_name,
       (t.personal_user_id IS NOT NULL)::boolean AS personal,
       coalesce(t.personal_user_id = w.created_by AND u.status = 'active', false)::boolean AS creators_own,
       coalesce(u.status = 'active', false)::boolean AS creator_active, sqlc.embed(k),
       worker_online(k.seen_at) AS worker_online, p.published AS latest_revision
FROM workspaces w JOIN teams t ON t.id = w.team_id LEFT JOIN users u ON u.id = w.created_by
     JOIN workers k ON k.id = w.worker_id LEFT JOIN templates p ON p.id = w.template_id AND p.enabled
WHERE w.id = $1
FOR NO KEY UPDATE OF w;

-- name: GetWorkspacesByIDs :many
SELECT sqlc.embed(w), coalesce(u.username, '')::text AS creator_name, t.name AS team_name,
       (t.personal_user_id IS NOT NULL)::boolean AS personal,
       coalesce(t.personal_user_id = w.created_by AND u.status = 'active', false)::boolean AS creators_own,
       coalesce(u.status = 'active', false)::boolean AS creator_active, sqlc.embed(k),
       worker_online(k.seen_at) AS worker_online, p.published AS latest_revision
FROM workspaces w JOIN teams t ON t.id = w.team_id LEFT JOIN users u ON u.id = w.created_by
     JOIN workers k ON k.id = w.worker_id LEFT JOIN templates p ON p.id = w.template_id AND p.enabled
WHERE w.id = ANY(@ids::text[])
ORDER BY w.id;

-- name: ListWorkspaces :many
SELECT sqlc.embed(w), coalesce(u.username, '')::text AS creator_name, t.name AS team_name,
       (t.personal_user_id IS NOT NULL)::boolean AS personal,
       coalesce(t.personal_user_id = w.created_by AND u.status = 'active', false)::boolean AS creators_own,
       coalesce(u.status = 'active', false)::boolean AS creator_active, sqlc.embed(k),
       worker_online(k.seen_at) AS worker_online, p.published AS latest_revision
FROM workspaces w JOIN teams t ON t.id = w.team_id LEFT JOIN users u ON u.id = w.created_by
     JOIN workers k ON k.id = w.worker_id LEFT JOIN templates p ON p.id = w.template_id AND p.enabled
WHERE (sqlc.narg('member')::uuid IS NULL
       OR w.team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member')))
  AND (sqlc.narg('team_id')::uuid IS NULL OR w.team_id = sqlc.narg('team_id'))
  AND (sqlc.narg('template_id')::uuid IS NULL OR w.template_id = sqlc.narg('template_id'))
  AND (@phase::text = '' OR w.phase = @phase)
  AND (@q::text = '' OR w.name ILIKE '%' || @q || '%' OR w.id ILIKE '%' || @q || '%'
       OR u.username ILIKE '%' || @q || '%')
  AND (NOT @sidecar_outdated::boolean OR (
       w.desired = 'running' AND w.deleted_at IS NULL
       AND EXISTS (
           SELECT 1 FROM (
               SELECT unnest(@expected_worker_ids::uuid[]) AS worker_id,
                      unnest(@expected_sidecar_images::text[]) AS image
           ) AS e
           WHERE e.worker_id = w.worker_id AND w.sidecar_image <> e.image
       )
  ))
ORDER BY w.created_at DESC, w.id
LIMIT @lim OFFSET @off;

-- name: CountWorkspaces :one
SELECT count(*)
FROM workspaces w LEFT JOIN users u ON u.id = w.created_by
WHERE (sqlc.narg('member')::uuid IS NULL
       OR w.team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member')))
  AND (sqlc.narg('team_id')::uuid IS NULL OR w.team_id = sqlc.narg('team_id'))
  AND (sqlc.narg('template_id')::uuid IS NULL OR w.template_id = sqlc.narg('template_id'))
  AND (@phase::text = '' OR w.phase = @phase)
  AND (@q::text = '' OR w.name ILIKE '%' || @q || '%' OR w.id ILIKE '%' || @q || '%'
       OR u.username ILIKE '%' || @q || '%')
  AND (NOT @sidecar_outdated::boolean OR (
       w.desired = 'running' AND w.deleted_at IS NULL
       AND EXISTS (
           SELECT 1 FROM (
               SELECT unnest(@expected_worker_ids::uuid[]) AS worker_id,
                      unnest(@expected_sidecar_images::text[]) AS image
           ) AS e
           WHERE e.worker_id = w.worker_id AND w.sidecar_image <> e.image
       )
  ));

-- name: CreateWorkspace :exec
INSERT INTO workspaces (id, team_id, created_by, name, description, template_id, template_revision, spec, cpu_m,
                        memory_mb, gpu, accelerator, accelerators, shm_mb, desired, phase, idle_timeout_s, started_at,
                        worker_id, sealed_tokens, sidecar_image, auto_upgrade, bandwidth_mbps, ssh_keys,
                        end_user_subject, group_slug)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26);

-- name: UpdateWorkspace :exec
UPDATE workspaces
SET name = $2, description = $3, template_id = $4, template_revision = $5, spec = $6, cpu_m = $7, memory_mb = $8,
    gpu = $9, accelerator = $10, accelerators = $11, shm_mb = $12, desired = $13, idle_timeout_s = $14,
    started_at = $15, last_active_at = $16, deleted_at = $17, phase = $18, status_message = $19, access_token = $20,
    sidecar_image = $21, sidecar_token = $22, auto_upgrade = $23, required_revision = $24, bandwidth_mbps = $25,
    disconnected_at = $26, ssh_keys = $27, stop_reason = $28
WHERE id = $1;

-- name: ConvergeWorkspace :exec
UPDATE workspaces
SET name = $2, description = $3, template_id = $4, template_revision = $5, spec = $6, cpu_m = $7, memory_mb = $8,
    gpu = $9, accelerator = $10, accelerators = $11, shm_mb = $12, desired = $13, idle_timeout_s = $14,
    started_at = $15, last_active_at = $16, deleted_at = $17, phase = $18, status_message = $19, access_token = $20,
    sidecar_image = $21, sidecar_token = $22, auto_upgrade = $23, required_revision = $24, bandwidth_mbps = $25,
    disconnected_at = $26, ssh_keys = $27, stop_reason = $28, generation = generation + 1,
    startup_diagnostic = $29, sealed_tokens = $30
WHERE id = $1;

-- name: ListWorkspaceTokens :many
SELECT id, access_token, sidecar_token, sealed_tokens FROM workspaces
WHERE id > @after_id AND (sealed_tokens IS NOT NULL OR access_token <> '' OR sidecar_token <> '')
ORDER BY id LIMIT 500;

-- name: ResealWorkspaceTokens :execrows
UPDATE workspaces SET access_token = '', sidecar_token = '', sealed_tokens = @sealed_tokens
WHERE id = @id AND access_token = @access_token AND sidecar_token = @sidecar_token
  AND sealed_tokens IS NOT DISTINCT FROM @previous;

-- name: RecordStartupDiagnostic :exec
UPDATE workspaces SET startup_diagnostic = $2
WHERE id = $1 AND desired = 'running' AND startup_diagnostic <> $2;

-- name: DeleteWorkspace :exec
DELETE FROM workspaces WHERE id = $1;

-- name: WorkspaceUsage :one
SELECT count(*) AS workspaces,
       coalesce(sum(cpu_m) FILTER (WHERE desired = 'running'), 0)::bigint AS cpu_m,
       coalesce(sum(memory_mb) FILTER (WHERE desired = 'running'), 0)::bigint AS memory_mb,
       coalesce(sum(gpu) FILTER (WHERE desired = 'running'), 0)::bigint AS gpu,
       coalesce(sum(bandwidth_mbps) FILTER (WHERE desired = 'running'), 0)::bigint AS bandwidth_mbps
FROM workspaces
WHERE team_id = @team_id AND deleted_at IS NULL
  AND (sqlc.narg(creator)::uuid IS NULL OR created_by = sqlc.narg(creator));

-- What runs and is charged: compute counts from ready on, not while it waits to be scheduled.
-- name: BillableUsage :one
SELECT coalesce(sum(cpu_m), 0)::bigint AS cpu_m,
       coalesce(sum(memory_mb), 0)::bigint AS memory_mb,
       coalesce(sum(gpu), 0)::bigint AS gpu
FROM workspaces
WHERE team_id = $1 AND deleted_at IS NULL AND phase = 'running';

-- name: BillableDevices :many
SELECT d.class::text AS accelerator, sum(d.count)::bigint AS devices
FROM workspaces w,
     LATERAL (
         SELECT elem->>'class' AS class, (elem->>'count')::bigint AS count
         FROM jsonb_array_elements(w.accelerators) AS elem
         WHERE jsonb_array_length(w.accelerators) > 0
         UNION ALL
         SELECT w.accelerator AS class, w.gpu::bigint AS count
         WHERE jsonb_array_length(w.accelerators) = 0 AND w.gpu > 0 AND w.accelerator <> ''
     ) d
WHERE w.team_id = $1 AND w.deleted_at IS NULL AND w.phase = 'running' AND d.count > 0
GROUP BY d.class;

-- name: DeviceUsage :many
SELECT d.class::text AS accelerator, sum(d.count)::bigint AS devices
FROM workspaces w,
     LATERAL (
         SELECT elem->>'class' AS class, (elem->>'count')::bigint AS count
         FROM jsonb_array_elements(w.accelerators) AS elem
         WHERE jsonb_array_length(w.accelerators) > 0
         UNION ALL
         SELECT w.accelerator AS class, w.gpu::bigint AS count
         WHERE jsonb_array_length(w.accelerators) = 0 AND w.gpu > 0 AND w.accelerator <> ''
     ) d
WHERE w.team_id = @team_id AND w.deleted_at IS NULL AND w.desired = 'running' AND d.count > 0
  AND (sqlc.narg(creator)::uuid IS NULL OR w.created_by = sqlc.narg(creator))
GROUP BY d.class;

-- name: RunningWorkspaces :many
SELECT id FROM workspaces WHERE desired = 'running' AND deleted_at IS NULL;

-- name: ListOwnedWorkspaces :many
SELECT id FROM workspaces WHERE team_id = $1 AND deleted_at IS NULL;

-- name: ListRunningWorkspaces :many
SELECT id FROM workspaces WHERE team_id = $1 AND deleted_at IS NULL AND desired = 'running';

-- name: RecordActivities :exec
UPDATE workspaces w
SET last_active_at = greatest(w.last_active_at, to_timestamp(a.seen))
FROM (SELECT unnest(@ids::text[]) AS id, unnest(@seen::bigint[]) AS seen) AS a
WHERE w.id = a.id AND w.last_active_at < to_timestamp(a.seen);

-- name: RecordTotalActivities :exec
-- Records total gateway traffic (workspace + sidecar) only for teams without strict idle.
UPDATE workspaces w
SET last_active_at = greatest(w.last_active_at, to_timestamp(a.seen))
FROM (SELECT unnest(@ids::text[]) AS id, unnest(@seen::bigint[]) AS seen) AS a
WHERE w.id = a.id
  AND w.last_active_at < to_timestamp(a.seen)
  AND NOT EXISTS (
      SELECT 1 FROM workspace_idle_limits l
      WHERE l.team_id = w.team_id AND l.strict_idle
  );

-- name: ClearDisconnected :exec
UPDATE workspaces
SET disconnected_at = NULL
WHERE id = ANY(@ids::text[]) AND disconnected_at IS NOT NULL;

-- name: ClearTeamDisconnected :exec
UPDATE workspaces
SET disconnected_at = NULL
WHERE team_id = $1 AND disconnected_at IS NOT NULL;

-- name: MarkDisconnected :exec
UPDATE workspaces w
SET disconnected_at = coalesce(w.disconnected_at, to_timestamp(a.seen))
FROM (SELECT unnest(@ids::text[]) AS id, unnest(@seen::bigint[]) AS seen) AS a
WHERE w.id = a.id
  AND w.desired = 'running'
  AND w.phase = 'running'
  AND w.deleted_at IS NULL
  AND w.disconnected_at IS NULL
  AND EXISTS (
      SELECT 1 FROM workspace_idle_limits l
      WHERE l.team_id = w.team_id AND l.strict_idle
  );

-- name: LockIdle :many
-- A workspace is stopped after its own idle timeout or its team's most,
-- whichever is shorter: the team's own within the ceiling, else the
-- platform's. 0 is never, which LEAST passes over as NULL.
SELECT w.id FROM workspaces w
LEFT JOIN workspace_idle_limits l ON l.team_id = w.team_id
WHERE w.desired = 'running' AND w.deleted_at IS NULL
  AND w.last_active_at < now() - make_interval(secs => LEAST(
    NULLIF(w.idle_timeout_s, 0),
    CASE WHEN l.idle_timeout_max_s IS NULL THEN NULLIF(@platform_max_s::int, 0)
    ELSE LEAST(NULLIF(l.idle_timeout_max_s, 0), NULLIF(@ceiling_s::int, 0)) END))
  -- Activity is only seen on workspaces a worker serves on a domain.
  AND w.worker_id IN (SELECT id FROM workers WHERE domain <> '')
ORDER BY w.last_active_at
LIMIT @lim
FOR UPDATE OF w SKIP LOCKED;

-- name: LockDisconnected :many
-- Workspaces whose team enables strict idle with a disconnect timeout and
-- that have had zero active user connections for longer than that timeout.
SELECT w.id FROM workspaces w
JOIN workspace_idle_limits l ON l.team_id = w.team_id
WHERE w.desired = 'running' AND w.deleted_at IS NULL
  AND l.strict_idle AND l.disconnect_timeout_s > 0
  AND w.disconnected_at IS NOT NULL
  AND w.disconnected_at < now() - make_interval(secs => l.disconnect_timeout_s)
  AND w.worker_id IN (SELECT id FROM workers WHERE domain <> '')
ORDER BY w.disconnected_at
LIMIT @lim
FOR UPDATE OF w SKIP LOCKED;

-- name: LockMaxRuntime :many
-- Workspaces that have been running continuously past their team's hard cap.
SELECT w.id FROM workspaces w
JOIN workspace_idle_limits l ON l.team_id = w.team_id
WHERE w.desired = 'running' AND w.deleted_at IS NULL
  AND l.max_runtime_s > 0
  AND w.started_at IS NOT NULL
  AND w.started_at < now() - make_interval(secs => l.max_runtime_s)
ORDER BY w.started_at
LIMIT @lim
FOR UPDATE OF w SKIP LOCKED;

-- name: IdleLimits :many
SELECT * FROM workspace_idle_limits WHERE team_id = $1;

-- name: IdleLimitsByTeams :many
SELECT * FROM workspace_idle_limits WHERE team_id = ANY(@team_ids::uuid[]);

-- name: SetIdleLimits :exec
INSERT INTO workspace_idle_limits (team_id, idle_timeout_s, idle_timeout_max_s, strict_idle, disconnect_timeout_s, max_runtime_s)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (team_id) DO UPDATE SET
    idle_timeout_s = EXCLUDED.idle_timeout_s,
    idle_timeout_max_s = EXCLUDED.idle_timeout_max_s,
    strict_idle = EXCLUDED.strict_idle,
    disconnect_timeout_s = EXCLUDED.disconnect_timeout_s,
    max_runtime_s = EXCLUDED.max_runtime_s;

-- name: MarkUnreachable :many
UPDATE workspaces w SET phase = 'unreachable', status_code = '', status_message = ''
FROM workers k
WHERE w.worker_id = k.id AND w.phase IN ('running', 'starting') AND w.deleted_at IS NULL
  AND (k.seen_at IS NULL OR k.seen_at < now() - make_interval(secs => @after_s::float8))
RETURNING w.id, w.name, w.started_at, k.name AS worker;

-- name: RowsOn :many
SELECT id, name, (deleted_at IS NOT NULL)::boolean AS deleting FROM workspaces
WHERE worker_id = @worker_id ORDER BY deleted_at NULLS LAST, name, id;

-- name: OnWorker :many
SELECT id FROM workspaces WHERE id = ANY(@ids::text[]) AND worker_id = @worker_id;

-- name: WorkerLoads :many
-- Group equal pod limits so the current worker config can round each request.
SELECT worker_id, cpu_m, memory_mb, count(*)::bigint AS workspaces,
    count(*) FILTER (WHERE desired = 'running')::bigint AS running
FROM workspaces
WHERE deleted_at IS NULL
GROUP BY worker_id, cpu_m, memory_mb;

-- name: WorkerDevices :many
SELECT w.worker_id, d.class::text AS accelerator, sum(d.count)::bigint AS devices
FROM workspaces w,
     LATERAL (
         SELECT elem->>'class' AS class, (elem->>'count')::bigint AS count
         FROM jsonb_array_elements(w.accelerators) AS elem
         WHERE jsonb_array_length(w.accelerators) > 0
         UNION ALL
         SELECT w.accelerator AS class, w.gpu::bigint AS count
         WHERE jsonb_array_length(w.accelerators) = 0 AND w.gpu > 0 AND w.accelerator <> ''
     ) d
WHERE w.deleted_at IS NULL AND w.desired = 'running' AND d.count > 0
GROUP BY w.worker_id, d.class;

-- name: WorkerLoad :many
SELECT cpu_m, memory_mb, count(*)::bigint AS workspaces,
    count(*) FILTER (WHERE desired = 'running')::bigint AS running
FROM workspaces
WHERE worker_id = @worker_id AND deleted_at IS NULL
GROUP BY cpu_m, memory_mb;

-- name: WorkerDevicesOn :many
SELECT d.class::text AS accelerator, sum(d.count)::bigint AS devices
FROM workspaces w,
     LATERAL (
         SELECT elem->>'class' AS class, (elem->>'count')::bigint AS count
         FROM jsonb_array_elements(w.accelerators) AS elem
         WHERE jsonb_array_length(w.accelerators) > 0
         UNION ALL
         SELECT w.accelerator AS class, w.gpu::bigint AS count
         WHERE jsonb_array_length(w.accelerators) = 0 AND w.gpu > 0 AND w.accelerator <> ''
     ) d
WHERE w.worker_id = @worker_id AND w.deleted_at IS NULL AND w.desired = 'running' AND d.count > 0
GROUP BY d.class;

-- name: HeldBy :many
-- The rows of a worker, as a snapshot of its cluster is compared with them.
SELECT id, generation, phase, desired, (deleted_at IS NOT NULL)::boolean AS deleted
FROM workspaces WHERE worker_id = @worker_id;

-- name: Revisions :many
SELECT id, config_revision FROM workspaces
WHERE worker_id = @worker_id AND desired = 'running' AND deleted_at IS NULL;

-- name: RevisionsDigest :one
-- Changes whenever a revision does, as revisions only grow, or a workspace
-- starts or stops: a new revision is a value no other workspace has.
SELECT count(*), coalesce(sum(config_revision), 0)::bigint AS sum
FROM workspaces WHERE worker_id = @worker_id AND desired = 'running' AND deleted_at IS NULL;


-- name: StartingTooLong :many
-- Workspaces that were started before since and still do not run, e.g. for
-- want of room on their worker; locked, as each is stopped. Includes rows
-- marked unreachable before ever reaching running in this start cycle.
SELECT id FROM workspaces
WHERE desired = 'running' AND deleted_at IS NULL AND starting_at < @since::timestamptz
  AND (phase = 'starting'
       OR (phase = 'unreachable' AND NOT EXISTS (
           SELECT 1 FROM workspace_usage_sessions u
           WHERE u.workspace_id = workspaces.id AND u.started_at >= workspaces.starting_at
       )))
ORDER BY starting_at
LIMIT @lim
FOR UPDATE SKIP LOCKED;

-- name: RequireRevision :many
-- Has every workspace of a template take a revision of it when it next
-- starts, whatever its people chose.
UPDATE workspaces SET required_revision = @revision
WHERE template_id = @template_id AND deleted_at IS NULL
  AND (template_revision IS NULL OR template_revision < @revision)
RETURNING id, team_id, name, desired;

-- name: NudgeWorkspacesAt :exec
UPDATE workspaces SET reconcile_at = @at::timestamptz
WHERE id = ANY(@ids::text[]) AND worker_id = @worker_id;

-- name: VersionOn :one
-- What of a worker's rows a snapshot of its cluster is compared with, in brief.
-- Uses order-independent 128-bit XOR hash aggregation so PostgreSQL uses O(1)
-- memory regardless of how many workspaces belong to the worker.
SELECT CASE
           WHEN count(*) = 0 THEN ''
           ELSE count(*)::text
                || ':' || coalesce(bit_xor(hashtextextended(id || ':' || generation || ':' || phase || ':' || desired || ':' || (deleted_at IS NOT NULL), 0)), 0)::text
                || ':' || coalesce(bit_xor(hashtextextended(id || ':' || generation || ':' || phase || ':' || desired || ':' || (deleted_at IS NOT NULL), 1)), 0)::text
       END::text
FROM workspaces WHERE worker_id = @worker_id;

-- name: BatchTeams :many
SELECT DISTINCT team_id FROM workspaces WHERE id = ANY(@ids::text[]);

-- name: BatchOrder :many
SELECT id FROM workspaces WHERE id = ANY(@ids::text[])
ORDER BY CASE WHEN @capacity::boolean THEN worker_id END, team_id, id;

-- name: DrainableOnWorker :many
SELECT id FROM workspaces
WHERE worker_id = @worker_id AND deleted_at IS NULL AND desired = 'running'
ORDER BY team_id, id
LIMIT @lim
FOR UPDATE SKIP LOCKED;

-- name: StopDrainingWorkspace :one
UPDATE workspaces
SET desired = 'stopped',
    stop_reason = @stop_reason,
    disconnected_at = NULL,
    phase = CASE WHEN phase <> 'stopped' THEN 'stopping' ELSE phase END,
    generation = generation + 1
WHERE id = @id AND deleted_at IS NULL AND desired = 'running'
RETURNING id, team_id, name, status_message;

-- name: ActiveOnWorker :one
SELECT count(*)::bigint FROM workspaces
WHERE worker_id = @worker_id AND deleted_at IS NULL AND (desired = 'running' OR phase <> 'stopped');

-- name: FailedOnWorker :one
SELECT count(*)::bigint FROM workspaces
WHERE worker_id = @worker_id AND deleted_at IS NULL AND desired = 'stopped'
  AND (phase = 'failed'
       OR (phase = 'stopping' AND status_code <> '' AND reconcile_at IS NULL AND lease_until IS NULL));

-- name: StartQueueDepthByWorker :many
SELECT k.name AS worker_name, count(w.id)::bigint AS queued
FROM workers k
LEFT JOIN workspaces w
  ON w.worker_id = k.id AND w.desired = 'running' AND w.phase IN ('pending', 'starting') AND w.deleted_at IS NULL
GROUP BY k.name;

-- name: OpenUsageSession :exec
INSERT INTO workspace_usage_sessions (
    workspace_id, team_id, started_at, checkpoint_at,
    cpu_m, memory_mb, gpu_count, accelerators, end_user_subject, idempotency_key
)
VALUES (
    @workspace_id, @team_id, @started_at, @started_at,
    @cpu_m, @memory_mb, @gpu_count, @accelerators, @end_user_subject, @idempotency_key
)
ON CONFLICT DO NOTHING;

-- name: CloseUsageSession :exec
UPDATE workspace_usage_sessions
SET stopped_at = greatest(started_at, @stopped_at::timestamptz),
    close_reason = @reason
WHERE workspace_id = @workspace_id AND stopped_at IS NULL;

-- name: CloseUsageSessions :exec
UPDATE workspace_usage_sessions
SET stopped_at = greatest(started_at, @stopped_at::timestamptz),
    close_reason = @reason
WHERE workspace_id = ANY(@workspace_ids::text[]) AND stopped_at IS NULL;

-- name: SettleUsageSessions :many
WITH unsettled AS (
    SELECT q.id, q.cpu_m, q.memory_mb, q.gpu_count, q.accelerators, q.checkpoint_at, q.stopped_at
    FROM workspace_usage_sessions q
    WHERE q.team_id = @team_id
      AND (q.stopped_at IS NULL OR q.checkpoint_at < q.stopped_at)
    ORDER BY q.id
    FOR UPDATE
),
advanced AS (
    UPDATE workspace_usage_sessions s
    SET checkpoint_at = CASE
            WHEN u.stopped_at IS NOT NULL THEN u.stopped_at
            ELSE greatest(u.checkpoint_at, @now::timestamptz)
        END
    FROM unsettled u
    WHERE s.id = u.id
    RETURNING u.cpu_m, u.memory_mb, u.gpu_count, u.accelerators,
        u.checkpoint_at AS prev_checkpoint,
        s.checkpoint_at AS next_checkpoint
)
SELECT cpu_m, memory_mb, gpu_count, accelerators,
    greatest(extract(epoch FROM (next_checkpoint - prev_checkpoint)), 0)::double precision AS settled_seconds
FROM advanced;

-- name: UpsertTrafficMeters :exec
INSERT INTO workspace_traffic_meters (
    workspace_id, pod_uid, team_id, worker_id,
    rx_bytes_total, tx_bytes_total, cpu_usage_ms_total, last_boot, last_sequence
)
SELECT w.id, u.pod_uid, w.team_id, w.worker_id,
    u.rx_bytes_total, u.tx_bytes_total, u.cpu_usage_ms_total, @boot, @sequence
FROM jsonb_to_recordset(@rows::jsonb)
    AS u(id text, pod_uid text, rx_bytes_total bigint, tx_bytes_total bigint, cpu_usage_ms_total bigint)
JOIN workspaces w ON w.id = u.id AND w.worker_id = @worker_id
ON CONFLICT (workspace_id, pod_uid) DO UPDATE SET
    rx_bytes_total = greatest(workspace_traffic_meters.rx_bytes_total, excluded.rx_bytes_total),
    tx_bytes_total = greatest(workspace_traffic_meters.tx_bytes_total, excluded.tx_bytes_total),
    cpu_usage_ms_total = greatest(workspace_traffic_meters.cpu_usage_ms_total, excluded.cpu_usage_ms_total),
    last_boot = excluded.last_boot,
    last_sequence = greatest(workspace_traffic_meters.last_sequence, excluded.last_sequence);

-- name: AccumulateLegacyTraffic :exec
INSERT INTO workspace_traffic_meters (
    workspace_id, pod_uid, team_id, worker_id,
    rx_bytes_total, tx_bytes_total, last_boot, last_sequence
)
SELECT w.id, 'usage-fallback', w.team_id, w.worker_id,
    u.rx_bytes, u.tx_bytes, 'usage-fallback', @at
FROM jsonb_to_recordset(@rows::jsonb)
    AS u(id text, rx_bytes bigint, tx_bytes bigint)
JOIN workspaces w ON w.id = u.id AND w.worker_id = @worker_id
ON CONFLICT (workspace_id, pod_uid) DO UPDATE SET
    rx_bytes_total = least(workspace_traffic_meters.rx_bytes_total::numeric + excluded.rx_bytes_total, 9223372036854775807)::bigint,
    tx_bytes_total = least(workspace_traffic_meters.tx_bytes_total::numeric + excluded.tx_bytes_total, 9223372036854775807)::bigint,
    last_sequence = excluded.last_sequence
WHERE workspace_traffic_meters.last_sequence < excluded.last_sequence;

-- name: SettleTrafficMeters :one
WITH unsettled AS (
    SELECT q.workspace_id, q.pod_uid, q.rx_bytes_total, q.tx_bytes_total, q.settled_rx_bytes, q.settled_tx_bytes
    FROM workspace_traffic_meters q
    WHERE q.team_id = @team_id
      AND (q.rx_bytes_total > q.settled_rx_bytes OR q.tx_bytes_total > q.settled_tx_bytes)
    ORDER BY q.workspace_id, q.pod_uid
    FOR UPDATE
),
advanced AS (
    UPDATE workspace_traffic_meters m
    SET settled_rx_bytes = greatest(m.settled_rx_bytes, u.rx_bytes_total),
        settled_tx_bytes = greatest(m.settled_tx_bytes, u.tx_bytes_total)
    FROM unsettled u
    WHERE m.workspace_id = u.workspace_id AND m.pod_uid = u.pod_uid
    RETURNING greatest(u.rx_bytes_total - u.settled_rx_bytes, 0)::bigint AS delta_rx,
              greatest(u.tx_bytes_total - u.settled_tx_bytes, 0)::bigint AS delta_tx
)
SELECT coalesce(sum(delta_rx::numeric + delta_tx), 0)::double precision AS delta_bytes
FROM advanced;

-- name: ListWorkspaceUsageSessions :many
SELECT * FROM workspace_usage_sessions
WHERE workspace_id = $1
ORDER BY started_at DESC, id DESC;

-- name: OrphanUsageSessionCounts :many
SELECT coalesce(k.name, 'unknown')::text AS worker, count(*)::bigint AS n
FROM workspace_usage_sessions s
LEFT JOIN workspaces w ON w.id = s.workspace_id
LEFT JOIN workers k ON k.id = w.worker_id
WHERE s.stopped_at IS NULL
  AND (w.id IS NULL OR w.deleted_at IS NOT NULL OR w.phase <> 'running')
GROUP BY coalesce(k.name, 'unknown');
