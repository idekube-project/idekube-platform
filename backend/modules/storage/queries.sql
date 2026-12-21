-- name: GetVolume :one
SELECT * FROM volumes WHERE id = $1;

-- name: LockVolume :one
SELECT * FROM volumes WHERE id = $1 FOR UPDATE;

-- name: ListVolumes :many
SELECT * FROM volumes
WHERE (sqlc.narg('member')::uuid IS NULL
       OR (@overseer::boolean AND team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member')))
       OR team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member') AND m.role IN ('owner', 'admin'))
       OR (team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member'))
           AND (created_by IS NULL OR created_by = sqlc.narg('member')))
       OR id IN (SELECT s.volume_id FROM volume_shares s JOIN team_members m ON m.team_id = s.team_id
                 WHERE m.user_id = sqlc.narg('member'))
       OR (@workspace_id::text <> '' AND id IN (
           SELECT m.volume_id FROM volume_mounts m JOIN workspaces w ON w.id = m.workspace_id
           JOIN team_members tm ON tm.team_id = w.team_id AND tm.user_id = sqlc.narg('member')
           WHERE m.workspace_id = @workspace_id
             AND (w.created_by = tm.user_id OR tm.role IN ('owner', 'admin')))))
  AND (sqlc.narg('team_id')::uuid IS NULL OR team_id = sqlc.narg('team_id'))
  AND (sqlc.narg('shared_with')::uuid IS NULL
       OR id IN (SELECT s.volume_id FROM volume_shares s WHERE s.team_id = sqlc.narg('shared_with')))
  AND (@workspace_id::text = '' OR id IN (SELECT m.volume_id FROM volume_mounts m WHERE m.workspace_id = @workspace_id))
  AND (@archived::text = 'all'
       OR (@archived::text = 'only' AND archive = 'archived' AND phase = 'archived')
       OR (@archived::text = 'exclude' AND (archive IS DISTINCT FROM 'archived' OR phase <> 'archived')))
  AND (@q::text = '' OR name ILIKE '%' || @q || '%' OR id ILIKE '%' || @q || '%')
ORDER BY created_at DESC, id
LIMIT @lim OFFSET @off;

-- name: CountVolumes :one
SELECT count(*) FROM volumes
WHERE (sqlc.narg('member')::uuid IS NULL
       OR (@overseer::boolean AND team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member')))
       OR team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member') AND m.role IN ('owner', 'admin'))
       OR (team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = sqlc.narg('member'))
           AND (created_by IS NULL OR created_by = sqlc.narg('member')))
       OR id IN (SELECT s.volume_id FROM volume_shares s JOIN team_members m ON m.team_id = s.team_id
                 WHERE m.user_id = sqlc.narg('member'))
       OR (@workspace_id::text <> '' AND id IN (
           SELECT m.volume_id FROM volume_mounts m JOIN workspaces w ON w.id = m.workspace_id
           JOIN team_members tm ON tm.team_id = w.team_id AND tm.user_id = sqlc.narg('member')
           WHERE m.workspace_id = @workspace_id
             AND (w.created_by = tm.user_id OR tm.role IN ('owner', 'admin')))))
  AND (sqlc.narg('team_id')::uuid IS NULL OR team_id = sqlc.narg('team_id'))
  AND (sqlc.narg('shared_with')::uuid IS NULL
       OR id IN (SELECT s.volume_id FROM volume_shares s WHERE s.team_id = sqlc.narg('shared_with')))
  AND (@workspace_id::text = '' OR id IN (SELECT m.volume_id FROM volume_mounts m WHERE m.workspace_id = @workspace_id))
  AND (@archived::text = 'all'
       OR (@archived::text = 'only' AND archive = 'archived' AND phase = 'archived')
       OR (@archived::text = 'exclude' AND (archive IS DISTINCT FROM 'archived' OR phase <> 'archived')))
  AND (@q::text = '' OR name ILIKE '%' || @q || '%' OR id ILIKE '%' || @q || '%');

-- name: CreateVolume :one
INSERT INTO volumes (id, team_id, created_by, name, size_mb, class, shared, auto_delete, worker_id, phase, clone_of, clone_pending, external_claim)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, sqlc.narg('worker_id'),
        CASE WHEN sqlc.narg('worker_id')::uuid IS NULL THEN 'unbound' ELSE 'pending' END,
        sqlc.narg('clone_of')::varchar(16), sqlc.narg('clone_of')::varchar(16) IS NOT NULL, $9)
RETURNING *;

-- name: BindVolume :one
-- A volume goes to the worker of the first workspace that mounts it.
UPDATE volumes SET worker_id = $2, phase = 'pending'
WHERE id = $1 AND phase = 'unbound' AND worker_id IS NULL AND archive IS NULL AND deleted_at IS NULL
RETURNING *;

-- name: DeleteUnbound :many
-- Fully archived volumes no longer have a PVC to remove.
DELETE FROM volumes WHERE id = $1
  AND (worker_id IS NULL OR external_claim <> '' OR (archive = 'archived' AND phase = 'archived'))
RETURNING transfer_id, external_claim;

-- name: UpdateVolume :one
UPDATE volumes SET name = $2, size_mb = $3, auto_delete = $4
WHERE id = $1
RETURNING *;

-- name: MarkVolumeDeleted :many
UPDATE volumes SET deleted_at = now(), phase = 'deleting' WHERE id = $1
RETURNING transfer_id;

-- name: DeleteVolume :many
DELETE FROM volumes WHERE id = $1
RETURNING external_claim;

-- name: StorageUsage :one
-- An upload reserves the volume size. Keep counting the compressed archive
-- through PVC release and restore until the transfer finishes.
SELECT coalesce(sum(size_mb) FILTER (WHERE archive IS DISTINCT FROM 'archived' OR phase <> 'archived'), 0)::bigint AS storage_mb,
    coalesce(sum(coalesce(archived_mb, size_mb)) FILTER (WHERE archive IS NOT NULL), 0)::bigint AS archive_mb
FROM volumes
WHERE team_id = @team_id AND deleted_at IS NULL AND external_claim = ''
  AND (sqlc.narg(creator)::uuid IS NULL OR created_by = sqlc.narg(creator));

-- name: BillableStorage :one
-- A volume is charged for once it has a worker, which holds its storage,
-- and for no more than its claim holds while it grows; a fully archived one for
-- what its archive holds (even if its original worker was removed).
-- Adopted external volumes are excluded.
SELECT coalesce(sum(LEAST(size_mb, coalesce(capacity_mb, size_mb))) FILTER (WHERE archive IS DISTINCT FROM 'archived' OR phase <> 'archived'), 0)::bigint AS storage_mb,
    coalesce(sum(coalesce(archived_mb, size_mb)) FILTER (WHERE archive = 'archived' AND phase = 'archived'), 0)::bigint AS archive_mb
FROM volumes
WHERE team_id = $1 AND deleted_at IS NULL AND external_claim = '' AND (worker_id IS NOT NULL OR (archive = 'archived' AND phase = 'archived'));

-- name: StorageBreakdown :one
-- Distinguishes mounted vs unmounted requested storage for a team.
SELECT coalesce(sum(v.size_mb) FILTER (WHERE v.archive IS DISTINCT FROM 'archived' OR v.phase <> 'archived'), 0)::bigint AS nominal_mb,
    coalesce(sum(v.size_mb) FILTER (
        WHERE (v.archive IS DISTINCT FROM 'archived' OR v.phase <> 'archived')
          AND EXISTS (SELECT 1 FROM volume_mounts m WHERE m.volume_id = v.id)
    ), 0)::bigint AS mounted_mb,
    coalesce(sum(v.size_mb) FILTER (
        WHERE (v.archive IS DISTINCT FROM 'archived' OR v.phase <> 'archived')
          AND NOT EXISTS (SELECT 1 FROM volume_mounts m WHERE m.volume_id = v.id)
    ), 0)::bigint AS unmounted_mb,
    coalesce(sum(coalesce(v.archived_mb, v.size_mb)) FILTER (WHERE v.archive = 'archived' AND v.phase = 'archived'), 0)::bigint AS archived_mb
FROM volumes v
WHERE v.team_id = @team_id AND v.deleted_at IS NULL AND v.external_claim = '';

-- name: WorkerStorageBreakdown :many
-- Nominal, mounted, and unmounted requested storage per worker and volume class.
SELECT v.worker_id, v.class,
    count(*)::bigint AS total_volumes,
    count(*) FILTER (WHERE EXISTS (SELECT 1 FROM volume_mounts m WHERE m.volume_id = v.id))::bigint AS mounted_volumes,
    count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM volume_mounts m WHERE m.volume_id = v.id))::bigint AS unmounted_volumes,
    coalesce(sum(v.size_mb), 0)::bigint AS nominal_mb,
    coalesce(sum(v.size_mb) FILTER (WHERE EXISTS (SELECT 1 FROM volume_mounts m WHERE m.volume_id = v.id)), 0)::bigint AS mounted_mb,
    coalesce(sum(v.size_mb) FILTER (WHERE NOT EXISTS (SELECT 1 FROM volume_mounts m WHERE m.volume_id = v.id)), 0)::bigint AS unmounted_mb
FROM volumes v
WHERE v.deleted_at IS NULL AND v.external_claim = '' AND v.worker_id IS NOT NULL
  AND (v.archive IS DISTINCT FROM 'archived' OR v.phase <> 'archived')
GROUP BY v.worker_id, v.class
ORDER BY v.worker_id, v.class;

-- name: ListOwnedVolumes :many
SELECT * FROM volumes WHERE team_id = $1 AND deleted_at IS NULL ORDER BY id FOR UPDATE;

-- name: OtherMountTeams :many
SELECT DISTINCT w.team_id FROM volume_mounts m JOIN workspaces w ON w.id = m.workspace_id
WHERE m.volume_id = $1 AND w.team_id <> $2
ORDER BY w.team_id;

-- name: ListMounts :many
-- What a workspace mounts, by path; a volume being deleted is no longer.
SELECT m.volume_id, m.mount_path, m.sub_path, m.read_only, v.external_claim
FROM volume_mounts m JOIN volumes v ON v.id = m.volume_id
WHERE m.workspace_id = $1 AND v.deleted_at IS NULL
ORDER BY m.mount_path;

-- name: MountsOf :many
-- Where volumes are mounted, as they are shown.
SELECT m.volume_id, m.workspace_id, w.name AS workspace_name, m.mount_path, m.sub_path, m.read_only
FROM volume_mounts m JOIN workspaces w ON w.id = m.workspace_id
WHERE m.volume_id = ANY(@volume_ids::text[])
ORDER BY m.created_at, m.workspace_id, m.mount_path;

-- name: LockVolumes :many
-- The volumes a workspace mounts or is to mount, locked in one order so that
-- two workspaces changing theirs never wait on each other in a cycle.
SELECT * FROM volumes
WHERE id = ANY(@ids::text[]) OR id IN (SELECT m.volume_id FROM volume_mounts m WHERE m.workspace_id = @workspace_id)
ORDER BY id
FOR UPDATE;

-- name: DeleteMountByPath :exec
DELETE FROM volume_mounts WHERE workspace_id = $1 AND mount_path = $2;

-- name: DeleteVolumeWorkspaceMounts :exec
DELETE FROM volume_mounts WHERE volume_id = $1 AND workspace_id = $2;

-- name: CreateMount :exec
INSERT INTO volume_mounts (volume_id, shared, workspace_id, mount_path, sub_path, read_only)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: Release :exec
-- Even a shared volume cannot be archived until its last pod settles.
INSERT INTO volume_releases (volume_id, workspace_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: Unrelease :exec
DELETE FROM volume_releases WHERE volume_id = $1 AND workspace_id = $2;

-- name: ReleasingFrom :one
-- Whether another workspace's pod may still use the volume.
SELECT EXISTS (SELECT 1 FROM volume_releases WHERE volume_id = $1 AND workspace_id <> $2)::boolean;

-- name: Settle :exec
-- The workspace was seen running or stopped without what it let go of.
DELETE FROM volume_releases r USING workspaces w
WHERE r.workspace_id = @workspace_id AND w.id = r.workspace_id
  AND (NOT r.awaiting_unshare OR w.phase = 'stopped');

-- name: AcknowledgeUnshare :exec
UPDATE volume_releases SET awaiting_unshare = false
WHERE volume_id = $1 AND workspace_id = $2 AND awaiting_unshare;

-- name: BusyCloneSources :one
SELECT EXISTS (
    SELECT 1 FROM volumes WHERE clone_of = ANY(@ids::text[])
      AND clone_pending AND deleted_at IS NULL
)::boolean;

-- name: BatchTeams :many
SELECT DISTINCT team_id FROM volumes WHERE id = ANY(@ids::text[]);

-- name: BatchOrder :many
SELECT id FROM volumes WHERE id = ANY(@ids::text[])
ORDER BY CASE WHEN @capacity::boolean THEN worker_id END, team_id, id;

-- name: VolumeMounted :one
SELECT EXISTS (SELECT 1 FROM volume_mounts WHERE volume_id = $1);

-- A volume mounted by a running workspace is in use; recorded to the few minutes.
-- name: MarkUsed :exec
UPDATE volumes SET last_used_at = now()
WHERE id IN (SELECT m.volume_id FROM volume_mounts m WHERE m.workspace_id = ANY(@workspace_ids::text[]))
  AND deleted_at IS NULL AND last_used_at < now() - interval '5 minutes';

-- name: DetachArchives :exec
-- Preserve the source archive even during a restore or pending PVC release.
WITH kept AS (
    UPDATE volumes SET worker_id = NULL, phase = 'archived', archive = 'archived',
        auto_delete = false, status_code = '', status_message = '', claims = claims + 1,
        lease_until = NULL, reconcile_at = NULL
    WHERE worker_id = @worker_id::uuid AND archive IN ('archived', 'in') AND deleted_at IS NULL
    RETURNING id
), unmounted AS (
    DELETE FROM volume_mounts WHERE volume_id IN (SELECT id FROM kept)
)
DELETE FROM volume_releases WHERE volume_id IN (SELECT id FROM kept);

-- name: RowsOn :many
SELECT id, name, (deleted_at IS NOT NULL)::boolean AS deleting FROM volumes
WHERE worker_id = @worker_id::uuid ORDER BY deleted_at NULLS LAST, name, id;

-- name: WorkerLoads :many
SELECT worker_id,
    count(*)::bigint AS volumes,
    coalesce(sum(size_mb) FILTER (WHERE external_claim = ''), 0)::bigint AS storage_mb
FROM volumes
WHERE deleted_at IS NULL AND worker_id IS NOT NULL AND phase <> 'archived'
GROUP BY worker_id;

-- name: WorkerLoad :one
SELECT count(*)::bigint AS volumes,
    coalesce(sum(size_mb) FILTER (WHERE external_claim = ''), 0)::bigint AS storage_mb
FROM volumes
WHERE deleted_at IS NULL AND worker_id = $1 AND phase <> 'archived';

-- name: HeldBy :many
-- The rows of a worker, as a snapshot of its cluster is compared with them.
-- Adopted external volumes are included only when the reporting agent
-- advertises volume.external_watch.v1.
SELECT id, generation, phase, (deleted_at IS NOT NULL)::boolean AS deleted,
    (bound_at IS NOT NULL)::boolean AS kept, archive,
    (external_claim <> '')::boolean AS external, capacity_mb
FROM volumes
WHERE worker_id = @worker_id::uuid AND (@include_external::boolean OR external_claim = '');

-- name: MarkBound :exec
-- The first time a volume is ready, it may hold data from then on and any initial clone is finished.
UPDATE volumes SET bound_at = now(), clone_pending = false WHERE id = $1 AND (bound_at IS NULL OR clone_pending);

-- name: Recreate :one
-- A lost volume is claimed again, holding nothing, as someone asked (never re-triggering cloning).
UPDATE volumes SET bound_at = NULL, clone_pending = false, phase = 'pending', status_message = ''
WHERE id = $1 AND phase = 'lost' AND deleted_at IS NULL AND external_claim = ''
RETURNING *;

-- name: LostMounts :many
-- The volumes a workspace mounts that are lost.
SELECT DISTINCT v.id, v.name FROM volumes v JOIN volume_mounts m ON m.volume_id = v.id
WHERE m.workspace_id = $1 AND v.phase = 'lost' AND v.deleted_at IS NULL
ORDER BY v.name;

-- name: MountedBy :many
-- The workspaces that mount a volume.
SELECT DISTINCT workspace_id FROM volume_mounts WHERE volume_id = $1 ORDER BY workspace_id;


-- name: SetCapacity :exec
UPDATE volumes SET capacity_mb = @capacity_mb WHERE id = @id AND capacity_mb IS DISTINCT FROM @capacity_mb;

-- name: Ungrow :one
-- A volume whose storage refused to grow it to asked MiB goes back to what
-- its claim holds, unless it was asked otherwise meanwhile.
UPDATE volumes SET size_mb = @capacity_mb
WHERE id = @id AND size_mb = @asked AND size_mb > @capacity_mb
RETURNING *;

-- name: VersionOn :one
-- What of a worker's rows a snapshot of its cluster is compared with, in brief.
-- Uses order-independent 128-bit XOR hash aggregation for O(1) PG memory.
SELECT CASE
           WHEN count(*) = 0 THEN ''
           ELSE count(*)::text
                || ':' || coalesce(bit_xor(hashtextextended(
                    id || ':' || generation || ':' || phase || ':' || coalesce(archive, '') || ':' || (deleted_at IS NOT NULL) || ':' || (bound_at IS NOT NULL)
                       || CASE WHEN external_claim <> '' THEN ':' || coalesce(capacity_mb, 0) ELSE '' END, 0)), 0)::text
                || ':' || coalesce(bit_xor(hashtextextended(
                    id || ':' || generation || ':' || phase || ':' || coalesce(archive, '') || ':' || (deleted_at IS NOT NULL) || ':' || (bound_at IS NOT NULL)
                       || CASE WHEN external_claim <> '' THEN ':' || coalesce(capacity_mb, 0) ELSE '' END, 1)), 0)::text
       END::text
FROM volumes
WHERE worker_id = @worker_id::uuid AND (@include_external::boolean OR external_claim = '');

-- name: ExternalVolumesVersionOn :one
-- Opaque digest of a worker's registered external volumes, empty when none exist.
SELECT CASE
           WHEN count(*) = 0 THEN ''
           ELSE count(*)::text
                || ':' || coalesce(bit_xor(hashtextextended(id || ':' || external_claim || ':' || shared, 0)), 0)::text
                || ':' || coalesce(bit_xor(hashtextextended(id || ':' || external_claim || ':' || shared, 1)), 0)::text
       END::text
FROM volumes
WHERE worker_id = @worker_id::uuid AND external_claim <> '' AND deleted_at IS NULL;

-- name: ListExternalVolumesPage :many
-- A keyset page of a worker's registered external volumes, ordered by id.
SELECT id, external_claim, shared
FROM volumes
WHERE worker_id = @worker_id::uuid AND external_claim <> '' AND deleted_at IS NULL
  AND (@cursor::text = '' OR id > @cursor::text)
ORDER BY id
LIMIT @lim;

-- name: HomesOf :many
-- The workspaces that volumes were made with and only they mount.
SELECT DISTINCT m.volume_id, m.workspace_id
FROM volumes v JOIN volume_mounts m ON m.volume_id = v.id
WHERE v.id = ANY(@volume_ids::text[]) AND v.auto_delete AND v.clone_of IS NULL
  AND NOT EXISTS (SELECT 1 FROM volume_mounts o WHERE o.volume_id = v.id AND o.workspace_id <> m.workspace_id);

-- name: HomeOf :one
SELECT v.* FROM volumes v JOIN volume_mounts m ON m.volume_id = v.id
WHERE m.workspace_id = $1 AND v.auto_delete AND v.clone_of IS NULL AND v.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM volume_mounts o WHERE o.volume_id = v.id AND o.workspace_id <> m.workspace_id)
ORDER BY v.created_at, v.id
LIMIT 1;

-- name: SharesOf :many
SELECT s.*, t.name AS team_name FROM volume_shares s JOIN teams t ON t.id = s.team_id
WHERE s.volume_id = ANY(@ids::text[])
ORDER BY lower(t.name);

-- name: Share :exec
INSERT INTO volume_shares (volume_id, team_id, access, shared_by) VALUES ($1, $2, $3, $4)
ON CONFLICT (volume_id, team_id) DO UPDATE SET access = EXCLUDED.access, shared_by = EXCLUDED.shared_by;

-- name: Unshare :execrows
DELETE FROM volume_shares WHERE volume_id = $1 AND team_id = $2;

-- name: SharedWith :many
-- How the volumes among ids are shared with a team.
SELECT volume_id, access FROM volume_shares WHERE team_id = @team_id AND volume_id = ANY(@ids::text[]);

-- name: UnmountFrom :many
-- Takes a volume away from the workspaces of a team; read_only keeps them
-- mounting it, read-only. When exempt_owner is true (same-team share),
-- workspaces belonging to the volume's creator or a team admin/owner are
-- spared.
WITH affected AS (
    SELECT m.workspace_id, m.read_only
    FROM volume_mounts m JOIN workspaces w ON w.id = m.workspace_id
    WHERE m.volume_id = @volume_id AND w.team_id = @team_id
      AND (NOT @exempt_owner::boolean
           OR ((sqlc.narg('creator')::uuid IS NULL OR w.created_by IS DISTINCT FROM sqlc.narg('creator'))
               AND (w.created_by IS NULL OR w.created_by NOT IN (
                   SELECT tm.user_id FROM team_members tm
                   WHERE tm.team_id = @team_id AND tm.role IN ('owner', 'admin')))))
), gone AS (
    DELETE FROM volume_mounts m USING affected a
    WHERE m.volume_id = @volume_id AND m.workspace_id = a.workspace_id AND NOT @read_only::boolean
    RETURNING m.workspace_id
), releasing AS (
    INSERT INTO volume_releases (volume_id, workspace_id, awaiting_unshare)
    SELECT @volume_id, w.id, true FROM workspaces w
    WHERE w.id IN (SELECT workspace_id FROM gone)
      AND (w.desired = 'running' OR w.phase <> 'stopped')
    ON CONFLICT (volume_id, workspace_id) DO UPDATE SET awaiting_unshare = true
), limited AS (
    UPDATE volume_mounts m SET read_only = true FROM affected a
    WHERE m.volume_id = @volume_id AND m.workspace_id = a.workspace_id AND @read_only::boolean
      AND NOT m.read_only
    RETURNING m.workspace_id
)
SELECT DISTINCT workspace_id FROM (SELECT workspace_id FROM gone UNION ALL SELECT workspace_id FROM limited) u;

-- name: DetachAllMounts :execrows
-- Detaches a volume from every workspace, e.g. when restored to another worker.
DELETE FROM volume_mounts WHERE volume_id = $1;

-- name: ClearReleases :exec
DELETE FROM volume_releases WHERE volume_id = $1;

-- name: CloningMounts :many
-- The volumes a workspace mounts that are still being cloned from another.
SELECT DISTINCT v.id, v.name, v.phase, v.status_message
FROM volumes v JOIN volume_mounts m ON m.volume_id = v.id
WHERE m.workspace_id = $1 AND v.clone_pending AND v.deleted_at IS NULL
ORDER BY v.name;

-- name: SharedToMember :one
-- Whether a volume is shared with a team the user is in.
SELECT EXISTS (
    SELECT 1 FROM volume_shares s JOIN team_members m ON m.team_id = s.team_id
    WHERE s.volume_id = $1 AND m.user_id = $2
)::bool;

-- name: MayCloneShared :one
SELECT EXISTS (
    SELECT 1 FROM volume_shares s JOIN team_members m ON m.team_id = s.team_id
    JOIN teams t ON t.id = m.team_id AND t.status = 'active'
    WHERE s.volume_id = $1 AND m.user_id = $2 AND m.role IN ('member', 'admin', 'owner')
    FOR SHARE OF m
)::bool;

-- name: Archive :one
-- Asks for a ready volume to be archived under a new transfer.
UPDATE volumes SET archive = 'out', transfer_id = @transfer_id, phase = 'archiving', generation = generation + 1,
    status_code = '', status_message = ''
WHERE id = @id AND archive IS NULL AND phase = 'ready' AND deleted_at IS NULL AND external_claim = ''
RETURNING *;

-- name: Archived :execrows
-- Its archive is made: its claim goes, and what it holds is kept.
UPDATE volumes SET archive = 'archived', archived_mb = @archived_mb, archived_at = now(), generation = generation + 1
WHERE id = @id AND archive = 'out' AND transfer_id = @transfer_id
  AND generation = @generation AND claims = @claims AND deleted_at IS NULL;

-- name: Restore :one
UPDATE volumes
SET archive = 'in',
    phase = 'restoring',
    worker_id = @worker_id::uuid,
    capacity_mb = CASE WHEN worker_id IS DISTINCT FROM @worker_id::uuid THEN NULL ELSE capacity_mb END,
    auto_delete = CASE WHEN @clear_auto_delete::boolean THEN false ELSE auto_delete END,
    generation = generation + 1,
    status_code = '',
    status_message = ''
WHERE id = @id AND archive = 'archived' AND phase = 'archived' AND deleted_at IS NULL
RETURNING *;

-- name: Restored :execrows
-- It holds what its archive did again: a plain volume.
UPDATE volumes SET archive = NULL, transfer_id = NULL, archived_mb = NULL, archived_at = NULL, last_used_at = now()
WHERE id = @id AND archive = 'in' AND transfer_id = @transfer_id
  AND generation = @generation AND claims = @claims AND deleted_at IS NULL;

-- name: CancelArchive :one
-- A failed restore keeps its complete archive and releases its partial PVC.
UPDATE volumes
SET archive = CASE WHEN archive = 'in' THEN 'archived' END,
    transfer_id = CASE WHEN archive = 'in' THEN transfer_id END,
    phase = CASE WHEN archive = 'in' THEN 'archiving' ELSE 'pending' END,
    status_code = '', status_message = '', generation = generation + 1
WHERE id = @id AND (archive = 'out' OR (archive = 'in' AND phase = 'failed'))
  AND deleted_at IS NULL
RETURNING *;

-- name: InUse :one
-- Whether a workspace that runs, or is asked to, mounts the volume.
SELECT (EXISTS (
    SELECT 1 FROM volume_mounts m JOIN workspaces w ON w.id = m.workspace_id
    WHERE m.volume_id = $1 AND (w.desired = 'running' OR w.phase <> 'stopped')
) OR EXISTS (SELECT 1 FROM volume_releases r WHERE r.volume_id = $1))::boolean;

-- name: ArchivedMounts :many
-- The volumes a workspace mounts that are archived, or on their way.
SELECT DISTINCT v.name FROM volumes v JOIN volume_mounts m ON m.volume_id = v.id
WHERE m.workspace_id = $1 AND v.archive IS NOT NULL AND v.deleted_at IS NULL
ORDER BY v.name;

-- name: IdleVolumes :many
-- Ready volumes unused for long, which no running workspace mounts.
SELECT v.id FROM volumes v
WHERE v.archive IS NULL AND v.phase = 'ready' AND v.deleted_at IS NULL AND v.external_claim = ''
  AND coalesce(v.last_used_at, v.created_at) < now() - make_interval(days => @days)
  AND NOT EXISTS (
    SELECT 1 FROM volume_mounts m JOIN workspaces w ON w.id = m.workspace_id
    WHERE m.volume_id = v.id AND (w.desired = 'running' OR w.phase <> 'stopped'))
ORDER BY v.last_used_at NULLS FIRST
LIMIT @lim;

-- name: Transferring :one
SELECT id, worker_id, archive, transfer_id FROM volumes WHERE id = $1;

-- name: ActiveArchiveTransfers :many
SELECT transfer_id FROM volumes WHERE transfer_id = ANY(@transfer_ids::uuid[]);

-- name: DrainableOnWorker :many
SELECT id FROM volumes
WHERE worker_id = @worker_id AND deleted_at IS NULL AND external_claim = '' AND archive IS NULL AND phase = 'ready'
ORDER BY team_id, id
LIMIT @lim;

-- name: InFlightArchivesOnWorker :one
SELECT count(*)::bigint FROM volumes
WHERE worker_id = @worker_id AND deleted_at IS NULL
  AND (archive = 'out' AND phase <> 'failed' OR archive = 'archived' AND phase <> 'archived');

-- name: ArchivingOnWorker :one
SELECT count(*)::bigint FROM volumes
WHERE worker_id = @worker_id AND deleted_at IS NULL AND external_claim = ''
  AND (archive = 'out' OR (archive = 'archived' AND phase <> 'archived') OR (archive IS NULL AND phase = 'ready'));

-- name: FailedArchiveOnWorker :one
SELECT count(*)::bigint FROM volumes
WHERE worker_id = @worker_id AND deleted_at IS NULL AND archive = 'out' AND phase = 'failed';
