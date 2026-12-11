-- name: CreateWorker :one
INSERT INTO workers (name, title, token_digest, token_prefix, install_config)
VALUES (@name, @title, @token_digest, @token_prefix, @install_config)
RETURNING *;

-- name: GetWorker :one
SELECT * FROM workers WHERE id = @id;

-- name: FindWorker :one
SELECT sqlc.embed(w), worker_online(w.seen_at) AS online
FROM workers w
WHERE w.id = @id;

-- name: LockWorker :one
SELECT * FROM workers WHERE id = @id FOR UPDATE;

-- name: LockWorkerCapacity :exec
SELECT pg_advisory_xact_lock(hashtextextended('worker:capacity:' || @worker_id::text, 0));

-- name: TryLockWorkerCapacity :one
SELECT pg_try_advisory_xact_lock(hashtextextended('worker:capacity:' || @worker_id::text, 0));

-- name: GetWorkerByName :one
SELECT * FROM workers WHERE name = @name;

-- name: ListWorkers :many
SELECT sqlc.embed(w), worker_online(w.seen_at) AS online
FROM workers w
ORDER BY w.name;

-- name: UpdateWorker :one
UPDATE workers SET title = @title, state = @state, weight = @weight, overrides = @overrides, install_config = @install_config
WHERE id = @id
RETURNING *;

-- name: SetWorkerInstallConfig :one
UPDATE workers SET install_config = @install_config
WHERE id = @id
RETURNING *;

-- name: SetWorkerCA :one
UPDATE workers
SET ca_cert = @ca_cert, ca_key = @ca_key, prev_ca_cert = @prev_ca_cert
WHERE id = @id
RETURNING *;

-- name: SetWorkerToken :exec
-- The token it replaces keeps working until previous_until, if given.
UPDATE workers SET previous_token_digest = CASE WHEN @previous_until::timestamptz IS NULL THEN NULL ELSE token_digest END,
                   previous_token_until = @previous_until,
                   token_digest = @token_digest, token_prefix = @token_prefix
WHERE id = @id;

-- name: WorkerByToken :one
SELECT * FROM workers
WHERE token_digest = @token_digest
   OR previous_token_digest = @token_digest AND previous_token_until > now();

-- name: Greet :exec
UPDATE workers SET domain = @domain, scheme = @scheme, agent_version = @agent_version, seen_at = now()
WHERE id = @id;

-- name: Heartbeat :one
UPDATE workers SET seen_at = now() WHERE id = @id RETURNING *;

-- name: ReportStrangers :exec
-- By the worker each made them, named when it is one of this installation.
UPDATE workers w SET strangers = coalesce((
    SELECT jsonb_agg(jsonb_build_object('worker_id', s.key, 'name', coalesce(o.name, ''), 'objects', s.value::int)
                     ORDER BY s.key)
    FROM jsonb_each_text(@counts::jsonb) s LEFT JOIN workers o ON o.id::text = s.key), '[]')
WHERE w.id = @id;

-- name: ReportInventory :exec
UPDATE workers SET inventory = @inventory
WHERE id = @id
  AND coalesce((inventory ->> 'reported_at')::timestamptz, '-infinity') < (@inventory::jsonb ->> 'reported_at')::timestamptz;

-- name: DeleteWorker :exec
DELETE FROM workers WHERE id = @id;

-- name: Candidates :many
SELECT sqlc.embed(w), worker_online(w.seen_at) AS online
FROM workers w
WHERE w.state = 'active'
ORDER BY w.name;

-- name: AttachAgent :one
-- A link of the instance is accepted: it is the current one from now on.
-- Reset per-session health/maintenance fields so a reconnected agent never
-- inherits stale state from an earlier session.
INSERT INTO worker_agents (worker_id, instance, session, replica, version, protocol, features, boot, connected_at, seen_at)
VALUES (@worker_id, @instance, @session, @replica, @version, @protocol, @features, @boot, now(), now())
ON CONFLICT (worker_id, instance) DO UPDATE
SET session = EXCLUDED.session, replica = EXCLUDED.replica, version = EXCLUDED.version,
    protocol = EXCLUDED.protocol, features = EXCLUDED.features, boot = EXCLUDED.boot, connected_at = now(), seen_at = now(),
    disconnected_at = NULL, maintenance = '', unready = '', leads = false, leaving = false
RETURNING connected_at;

-- name: BeatAgent :execrows
-- Zero rows: a newer link of the instance replaced this one.
UPDATE worker_agents SET seen_at = now()
WHERE worker_id = @worker_id AND instance = @instance AND session = @session;

-- name: DetachAgent :exec
UPDATE worker_agents SET disconnected_at = now()
WHERE worker_id = @worker_id AND instance = @instance AND session = @session;

-- name: RefuseAgent :exec
INSERT INTO worker_agents (worker_id, instance, session, version, protocol, last_error, last_error_at)
VALUES (@worker_id, @instance, '00000000-0000-0000-0000-000000000000', @version, @protocol, @last_error, now())
ON CONFLICT (worker_id, instance) DO UPDATE
SET last_error = EXCLUDED.last_error, last_error_at = now(), version = EXCLUDED.version, protocol = EXCLUDED.protocol;

-- name: PruneAgents :exec
-- Instances gone for a day, e.g. pods of an earlier rollout, are forgotten.
DELETE FROM worker_agents
WHERE worker_id = @worker_id AND coalesce(seen_at, last_error_at) < now() - interval '1 day';

-- name: AgentFeatures :many
-- What the agents connected to each worker do, any of them: a worker with
-- none connected has no row.
SELECT a.worker_id, coalesce(array_agg(DISTINCT f.feature) FILTER (WHERE f.feature IS NOT NULL), '{}')::text[] AS features
FROM worker_agents a LEFT JOIN LATERAL unnest(a.features) AS f (feature) ON true
WHERE a.disconnected_at IS NULL AND worker_online(a.seen_at)
GROUP BY a.worker_id;

-- name: WorkerAgentFeatures :one
SELECT coalesce(array_agg(DISTINCT f.feature) FILTER (WHERE f.feature IS NOT NULL), '{}')::text[] AS features,
       (count(a.instance) > 0)::boolean AS connected
FROM worker_agents a LEFT JOIN LATERAL unnest(a.features) AS f (feature) ON true
WHERE a.worker_id = @worker_id AND a.disconnected_at IS NULL AND worker_online(a.seen_at);

-- name: ListAgents :many
SELECT sqlc.embed(a), (a.disconnected_at IS NULL AND worker_online(a.seen_at))::boolean AS connected
FROM worker_agents a
-- An agent replaced by a rollout is of no interest for long.
WHERE worker_online(a.seen_at) OR greatest(a.seen_at, a.last_error_at) > now() - interval '1 hour'
ORDER BY a.worker_id, a.instance;

-- name: ListWorkerAgents :many
SELECT sqlc.embed(a), (a.disconnected_at IS NULL AND worker_online(a.seen_at))::boolean AS connected
FROM worker_agents a
WHERE a.worker_id = @worker_id
  AND (worker_online(a.seen_at) OR greatest(a.seen_at, a.last_error_at) > now() - interval '1 hour')
ORDER BY a.instance;

-- name: State :one
SELECT installation_id, epoch, restore_id FROM worker_state;

-- name: AdvanceEpoch :one
UPDATE worker_state SET epoch = epoch + 1 RETURNING epoch;

-- name: ObserveWorkerAgentEpoch :exec
UPDATE workers
SET max_agent_epoch = GREATEST(max_agent_epoch, @epoch::bigint)
WHERE id = @id AND @epoch::bigint > 0 AND @epoch::bigint <= @max_allowed::bigint;

-- name: AdvanceEpochPastWorkerAgent :one
UPDATE worker_state
SET epoch = GREATEST(
    epoch,
    LEAST(
        coalesce((SELECT max_agent_epoch FROM workers WHERE id = @worker_id), 0),
        @max_epoch::bigint,
        epoch + @max_lead::bigint
    )
) + 1
RETURNING epoch, restore_id;

-- name: RotateRestoreFence :one
UPDATE worker_state SET restore_id = gen_random_uuid() RETURNING restore_id;

-- name: FenceWorkersForRestore :exec
UPDATE workers
SET state = 'maintenance',
    maintenance_reason = CASE WHEN maintenance_reason = '' THEN @reason ELSE maintenance_reason END,
    drain_status = CASE
        WHEN state = 'draining' THEN jsonb_set(
            jsonb_set(coalesce(drain_status, '{}'::jsonb), '{phase}', '"failed"', true),
            '{error}', to_jsonb(@reason::text), true
        )
        ELSE drain_status
    END,
    resumed_restore_id = NULL;

-- name: ListWorkerCAKeys :many
SELECT id, ca_key FROM workers WHERE ca_key IS NOT NULL;

-- name: GetWorkerCAKey :one
SELECT ca_key FROM workers WHERE id = @id;

-- name: UpdateWorkerCAKey :execrows
UPDATE workers SET ca_key = @ca_key
WHERE id = @id AND ca_key IS NOT DISTINCT FROM @old_ca_key;

-- name: EnterMaintenance :exec
-- The control plane found its own state behind the cluster's.
-- Also upgrades manual maintenance (maintenance_reason = '') to a safety hold
-- and finalizes any in-flight drain.
UPDATE workers
SET state = 'maintenance',
    maintenance_reason = @reason,
    drain_status = CASE
        WHEN state = 'draining' THEN jsonb_set(
            jsonb_set(coalesce(drain_status, '{}'::jsonb), '{phase}', '"failed"', true),
            '{error}', to_jsonb(@reason::text), true
        )
        ELSE drain_status
    END
WHERE id = @id AND (state <> 'maintenance' OR maintenance_reason = '');

-- name: Resume :one
UPDATE workers
SET state = @state,
    maintenance_reason = '',
    drain_status = '{}',
    resumed_at = now(),
    resumed_restore_id = @restore_id,
    max_agent_epoch = 0
WHERE id = @id
RETURNING *;

-- name: StartDrain :one
UPDATE workers SET state = 'draining', drain_status = @drain_status
WHERE id = @id AND state = 'maintenance' AND maintenance_reason = ''
RETURNING *;

-- name: SetDrainStatus :exec
UPDATE workers SET drain_status = @drain_status WHERE id = @id;

-- name: FinishDrain :exec
UPDATE workers SET state = 'maintenance', drain_status = @drain_status
WHERE id = @id AND state = 'draining';

-- name: ReportMaintenance :exec
UPDATE worker_agents SET maintenance = @maintenance
WHERE worker_id = @worker_id AND instance = @instance AND session = @session;

-- name: ReportHealth :exec
UPDATE worker_agents SET unready = @unready, synced_at = @synced_at, leads = @leads, leaving = @leaving
WHERE worker_id = @worker_id AND instance = @instance AND session = @session;

-- name: KeepLogs :exec
INSERT INTO worker_agent_logs (worker_id, instance, at, level, message)
SELECT @worker_id, @instance, unnest(@at::timestamptz[]), unnest(@level::text[]), unnest(@message::text[]);

-- name: ListLogs :many
SELECT instance, at, level, message FROM worker_agent_logs
WHERE worker_id = @worker_id AND (@instance::text = '' OR instance = @instance)
ORDER BY at DESC, id DESC
LIMIT @lim;

-- name: TrimOldLogs :exec
DELETE FROM worker_agent_logs WHERE at < now() - interval '7 days';

-- name: TrimAgentLogCutoffs :many
-- Finds the 1001st newest log entry per agent via ix_worker_agent_logs_worker_instance_at.
SELECT a.worker_id, a.instance, cutoff.at AS cutoff_at, cutoff.id AS cutoff_id
FROM worker_agents a
CROSS JOIN LATERAL (
    SELECT l.at, l.id
    FROM worker_agent_logs l
    WHERE l.worker_id = a.worker_id AND l.instance = a.instance
    ORDER BY l.at DESC, l.id DESC
    OFFSET 1000 LIMIT 1
) cutoff;

-- name: TrimAgentLogsBefore :exec
DELETE FROM worker_agent_logs
WHERE worker_id = @worker_id AND instance = @instance
  AND (at, id) <= (@cutoff_at::timestamptz, @cutoff_id::bigint);

-- name: MarkOffline :many
-- Workers silent for a while that nobody was told of since they were last
-- heard from.
UPDATE workers SET offline_told_at = now()
WHERE seen_at < now() - make_interval(secs => @after_s::float8)
  AND (offline_told_at IS NULL OR offline_told_at < seen_at)
RETURNING id, name, title, seen_at;

-- name: SetShortfall :many
-- Returns the worker only when what it lacks changed.
UPDATE workers SET shortfall = @shortfall WHERE id = @id AND shortfall <> @shortfall
RETURNING name;

-- name: PruneAllAgents :execrows
-- As PruneAgents, of every worker, those that never connect again too.
DELETE FROM worker_agents WHERE coalesce(seen_at, last_error_at) < now() - interval '1 day';
