-- name: GetTeam :one
SELECT * FROM teams WHERE id = $1;

-- name: LockTeam :one
SELECT * FROM teams WHERE id = $1 FOR NO KEY UPDATE;

-- name: PersonalTeam :one
SELECT * FROM teams WHERE personal_user_id = $1;

-- name: CreateTeam :one
INSERT INTO teams (name, description, personal_user_id) VALUES ($1, $2, $3)
RETURNING *;

-- name: UpdateTeam :one
UPDATE teams SET name = $2, description = $3, quota = $4, credit_policy = $5, status = $6, member_quota = $7, max_owned_teams = $8
WHERE id = $1 AND status = 'active'
RETURNING *;

-- name: MarkTeamDeleting :exec
UPDATE teams SET status = 'deleting' WHERE id = $1 AND status = 'active';

-- name: DeleteTeam :exec
DELETE FROM teams WHERE id = $1;

-- name: ListDeletingTeams :many
SELECT id FROM teams WHERE status = 'deleting';

-- name: ListTeams :many
WITH page AS (
    SELECT t.*, m.role AS my_role
    FROM teams t LEFT JOIN team_members m ON m.team_id = t.id AND m.user_id = @actor
    WHERE t.status = 'active'
      AND (NOT @mine::boolean OR m.user_id IS NOT NULL)
      AND (@q::text = '' OR t.name ILIKE '%' || @q || '%')
      AND (@kind::text = '' OR (@kind = 'personal') = (t.personal_user_id IS NOT NULL))
    ORDER BY t.personal_user_id IS NULL, lower(t.name), t.id
    LIMIT @lim OFFSET @off
)
SELECT p.*, (SELECT count(*) FROM team_members c WHERE c.team_id = p.id) AS members
FROM page p
ORDER BY p.personal_user_id IS NULL, lower(p.name), p.id;

-- name: CountTeams :one
SELECT count(*)
FROM teams t LEFT JOIN team_members m ON m.team_id = t.id AND m.user_id = @actor
WHERE t.status = 'active'
  AND (NOT @mine::boolean OR m.user_id IS NOT NULL)
  AND (@q::text = '' OR t.name ILIKE '%' || @q || '%')
  AND (@kind::text = '' OR (@kind = 'personal') = (t.personal_user_id IS NOT NULL));

-- name: ListMembers :many
SELECT m.*, u.username, u.display_name, u.email
FROM team_members m JOIN users u ON u.id = m.user_id
WHERE m.team_id = $1
ORDER BY CASE m.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'member' THEN 2 ELSE 3 END, lower(u.username), m.user_id
LIMIT @lim OFFSET @off;

-- name: MemberRole :one
SELECT role FROM team_members WHERE team_id = $1 AND user_id = $2;

-- name: AddMember :exec
INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3);

-- name: SetMemberRole :exec
UPDATE team_members SET role = $3 WHERE team_id = $1 AND user_id = $2;

-- name: RemoveMember :exec
DELETE FROM team_members WHERE team_id = $1 AND user_id = $2;

-- name: ListOwners :many
SELECT user_id FROM team_members WHERE team_id = $1 AND role = 'owner' ORDER BY user_id;

-- name: CountOwners :one
SELECT count(*) FROM team_members WHERE team_id = $1 AND role = 'owner';

-- name: CountOwnedSharedTeams :one
SELECT count(*) FROM team_members m JOIN teams t ON t.id = m.team_id
WHERE m.user_id = $1 AND m.role = 'owner' AND t.personal_user_id IS NULL AND t.status = 'active';

-- name: SharedMembershipsOf :many
SELECT m.team_id, m.role FROM team_members m JOIN teams t ON t.id = m.team_id
WHERE m.user_id = $1 AND t.personal_user_id IS NULL AND t.status = 'active'
ORDER BY m.team_id;

-- name: Successors :many
SELECT m.user_id FROM team_members m
JOIN users u ON u.id = m.user_id
WHERE m.team_id = $1 AND m.user_id <> $2 AND u.status = 'active'
ORDER BY CASE m.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'member' THEN 2 ELSE 3 END, m.created_at, m.user_id;

-- name: CandidateMembersOfTeams :many
SELECT DISTINCT m.user_id FROM team_members m
WHERE m.team_id = ANY(@team_ids::uuid[]) AND m.user_id <> @user_id;

-- name: PersonalTeamsOf :many
SELECT id FROM teams
WHERE personal_user_id = ANY(@user_ids::uuid[]) AND status = 'active';

-- name: Balance :one
SELECT balance_millis FROM teams WHERE id = $1;

-- name: SpentSince :one
SELECT coalesce(-sum(amount), 0)::bigint FROM credit_ledger
WHERE team_id = $1 AND kind = 'usage' AND at >= @since;

-- name: AddCredit :execrows
INSERT INTO credit_ledger (team_id, at, kind, amount, key, note, actor_id, actor_name, expires_at, remaining)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (team_id, key) DO NOTHING;

-- name: ExpiringSummary :one
SELECT coalesce(sum(remaining), 0)::bigint AS expiring_millis,
       (SELECT l2.expires_at FROM credit_ledger l2
        WHERE l2.team_id = @team_id AND l2.expires_at IS NOT NULL AND l2.remaining > 0 AND l2.expires_at > @at::timestamptz
        ORDER BY l2.expires_at ASC, l2.id ASC LIMIT 1) AS next_expires_at
FROM credit_ledger
WHERE team_id = @team_id
  AND expires_at IS NOT NULL
  AND remaining > 0
  AND expires_at > @at::timestamptz;

-- name: ListExpiringLotsForUpdate :many
SELECT id, remaining FROM credit_ledger
WHERE team_id = $1 AND expires_at IS NOT NULL AND remaining > 0
ORDER BY expires_at ASC, id ASC
FOR UPDATE;

-- name: SetLotRemaining :exec
UPDATE credit_ledger SET remaining = $2 WHERE id = $1;

-- name: ExpireDueLots :one
WITH due AS (
    SELECT d.id, d.remaining FROM credit_ledger d
    WHERE d.team_id = @team_id
      AND d.expires_at IS NOT NULL
      AND d.remaining > 0
      AND d.expires_at <= @at::timestamptz
    ORDER BY d.expires_at ASC, d.id ASC
    FOR UPDATE
),
cleared AS (
    UPDATE credit_ledger l
    SET remaining = 0
    FROM due
    WHERE l.id = due.id
    RETURNING due.remaining
)
SELECT coalesce(sum(remaining), 0)::bigint AS expired_millis, count(*)::bigint AS lot_count
FROM cleared;

-- name: TeamsWithExpiredCredits :many
SELECT DISTINCT l.team_id
FROM credit_ledger l
JOIN teams t ON t.id = l.team_id
WHERE t.status = 'active'
  AND l.expires_at IS NOT NULL
  AND l.remaining > 0
  AND l.expires_at <= @at::timestamptz
  AND l.team_id > @after
ORDER BY l.team_id
LIMIT @lim;

-- name: ChargeUsage :exec
INSERT INTO credit_ledger (team_id, at, kind, amount, key, detail)
VALUES (@team_id, @day, 'usage', @amount, @key, @detail)
ON CONFLICT (team_id, key) DO UPDATE SET
    amount = credit_ledger.amount + excluded.amount,
    detail = (SELECT jsonb_object_agg(k, coalesce((credit_ledger.detail ->> k)::bigint, 0)
                                         + coalesce((excluded.detail ->> k)::bigint, 0))
              FROM (SELECT jsonb_object_keys(credit_ledger.detail)
                    UNION SELECT jsonb_object_keys(excluded.detail)) AS keys (k));

-- name: ListLedger :many
SELECT * FROM credit_ledger WHERE team_id = $1
ORDER BY at DESC, id DESC
LIMIT @lim OFFSET @off;

-- name: CountLedger :one
SELECT count(*) FROM credit_ledger WHERE team_id = $1;

-- name: ListDueMetering :many
(
    SELECT id, metered_at FROM teams
    WHERE NOT metered_idle AND metered_at <= @active_before::timestamptz
    ORDER BY metered_at
    LIMIT @lim
)
UNION ALL
(
    SELECT id, metered_at FROM teams
    WHERE metered_idle AND metered_at <= @idle_before::timestamptz
    ORDER BY metered_at
    LIMIT @lim
)
ORDER BY metered_at
LIMIT @lim;

-- name: LockTeamsForMetering :many
SELECT * FROM teams
WHERE id = ANY(@ids::uuid[])
  AND (
    (NOT metered_idle AND metered_at <= @active_before::timestamptz)
    OR (metered_idle AND metered_at <= @idle_before::timestamptz)
  )
ORDER BY id
FOR NO KEY UPDATE SKIP LOCKED;

-- name: LockActiveTeams :many
SELECT * FROM teams
WHERE id = ANY(@ids::uuid[]) AND status = 'active'
ORDER BY id
FOR NO KEY UPDATE;

-- name: SetMetered :exec
UPDATE teams SET metered_at = @metered_at, metered_idle = @idle, settled_at = @metered_at WHERE id = ANY(@ids::uuid[]);

-- name: OldestActiveMeterLag :one
SELECT coalesce(greatest(extract(epoch FROM ($1::timestamptz - min(metered_at))), 0), 0)::double precision
FROM teams
WHERE status = 'active' AND NOT metered_idle;

-- name: WakeTeamMetering :exec
UPDATE teams SET metered_idle = false, metered_at = @metered_at WHERE id = @id AND metered_idle;

-- name: ClearTeamMeterIdle :exec
UPDATE teams SET metered_idle = false WHERE id = @id AND metered_idle;

-- name: ActiveTeamsAfter :many
SELECT t.id, t.personal_user_id, t.credit_policy,
       coalesce(po.plan_id, t.plan_id) AS plan_id
FROM teams t
LEFT JOIN team_plan_overrides po
  ON po.team_id = t.id
 AND po.status = 'active'
 AND po.starts_at <= @at::timestamptz
 AND po.expires_at > @at::timestamptz
WHERE t.status = 'active' AND t.id > @after
ORDER BY t.id
LIMIT @lim FOR NO KEY UPDATE OF t;

-- name: JoinTeam :exec
-- Makes someone a member with a role; an owner stays one.
INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)
ON CONFLICT (team_id, user_id) DO UPDATE SET role = excluded.role WHERE team_members.role <> 'owner';

-- name: CountMembers :one
SELECT count(*) FROM team_members WHERE team_id = $1 AND role = $2;

-- name: CountAllMembers :one
SELECT count(*) FROM team_members WHERE team_id = $1;

-- name: SetTeamQuota :exec
UPDATE teams SET quota = $2 WHERE id = $1;

-- name: SetTeamMaxOwnedTeams :exec
UPDATE teams SET max_owned_teams = $2 WHERE id = $1;

-- name: SetCreditState :exec
UPDATE teams SET credit_state = @credit_state, exhausted_at = sqlc.narg('exhausted_at') WHERE id = @id;

-- name: TeamNames :many
SELECT t.id, t.name, (t.personal_user_id IS NOT NULL)::bool AS personal FROM teams t WHERE t.id = ANY(@ids::uuid[]);

-- name: Candidates :many
-- Accounts a team may invite: found by name, or by their whole email
-- address, which is not shown; neither members nor invited already.
SELECT u.id, u.username, u.display_name, u.avatar_version FROM users u
WHERE u.status = 'active'
  AND (u.username ILIKE @q::text || '%' OR u.display_name ILIKE '%' || @q::text || '%' OR lower(u.email) = lower(@q::text))
  AND NOT EXISTS (SELECT 1 FROM team_members m WHERE m.team_id = @team_id AND m.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM team_invitations i WHERE i.team_id = @team_id AND i.user_id = u.id AND i.expires_at > now())
ORDER BY lower(u.username)
LIMIT 10;

-- name: DropExpiredInvitations :exec
DELETE FROM team_invitations WHERE team_id = $1 AND expires_at <= now();

-- name: CreateInvitation :one
INSERT INTO team_invitations (team_id, user_id, email, token_hash, role, invited_by, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT DO NOTHING
RETURNING *;

-- name: TeamInvitations :many
SELECT i.*, coalesce(u.username, '')::text AS username, coalesce(b.username, '')::text AS inviter
FROM team_invitations i
LEFT JOIN users u ON u.id = i.user_id
LEFT JOIN users b ON b.id = i.invited_by
WHERE i.team_id = $1 AND i.expires_at > now()
ORDER BY i.created_at DESC;

-- name: MyInvitations :many
SELECT i.*, t.name AS team_name, coalesce(b.username, '')::text AS inviter
FROM team_invitations i
JOIN teams t ON t.id = i.team_id AND t.status = 'active'
LEFT JOIN users b ON b.id = i.invited_by
WHERE i.user_id = $1 AND i.expires_at > now()
ORDER BY i.created_at DESC;

-- name: Invitation :many
-- An invitation still open, by its id or by the digest of its token.
SELECT i.*, t.name AS team_name, coalesce(b.username, '')::text AS inviter
FROM team_invitations i
JOIN teams t ON t.id = i.team_id AND t.status = 'active'
LEFT JOIN users b ON b.id = i.invited_by
WHERE (i.id = sqlc.narg(id) OR i.token_hash = sqlc.narg(token_hash)) AND i.expires_at > now();

-- name: DeleteInvitation :execrows
DELETE FROM team_invitations WHERE id = $1;

-- name: PruneInvitations :execrows
DELETE FROM team_invitations
WHERE id IN (
    SELECT id FROM team_invitations
    WHERE expires_at < now()
    ORDER BY id
    LIMIT @lim
);

-- name: PruneQuotaOverrides :execrows
DELETE FROM team_quota_overrides
WHERE id IN (
    SELECT id FROM team_quota_overrides
    WHERE status <> 'active'
      AND coalesce(ended_at, expires_at) < @before::timestamptz
    ORDER BY id
    LIMIT @lim
);

-- name: PrunePlanOverrides :execrows
DELETE FROM team_plan_overrides
WHERE id IN (
    SELECT id FROM team_plan_overrides
    WHERE status <> 'active'
      AND coalesce(ended_at, expires_at) < @before::timestamptz
    ORDER BY id
    LIMIT @lim
);

-- name: PruneRequests :execrows
DELETE FROM team_requests
WHERE id IN (
    SELECT id FROM team_requests
    WHERE status <> 'pending'
      AND coalesce(decided_at, created_at) < @before::timestamptz
    ORDER BY id
    LIMIT @lim
);

-- name: SetMembersQuota :execrows
UPDATE team_members SET quota = $3 WHERE team_id = $1 AND user_id = $2;

-- name: MemberQuota :one
SELECT role, quota FROM team_members WHERE team_id = $1 AND user_id = $2;

-- name: ListPlans :many
WITH plan_teams AS (
    SELECT t.plan_id, t.id AS team_id
    FROM teams t
    WHERE t.status = 'active' AND t.plan_id IS NOT NULL
    UNION
    SELECT po.plan_id, po.team_id
    FROM team_plan_overrides po
    JOIN teams t ON t.id = po.team_id
    WHERE t.status = 'active'
      AND po.status = 'active'
      AND po.starts_at <= @at::timestamptz
      AND po.expires_at > @at::timestamptz
      AND po.plan_id IS NOT NULL
),
counts AS (
    SELECT plan_id, count(*)::bigint AS teams
    FROM plan_teams
    GROUP BY plan_id
)
SELECT p.*, coalesce(c.teams, 0)::bigint AS teams
FROM team_plans p
LEFT JOIN counts c ON c.plan_id = p.id
ORDER BY p.name;

-- name: GetPlan :one
SELECT * FROM team_plans WHERE id = $1;

-- name: LockPlanForUpdate :one
SELECT * FROM team_plans WHERE id = $1 FOR UPDATE;

-- name: LockPlanForShare :one
SELECT * FROM team_plans WHERE id = $1 FOR SHARE;

-- name: CountPlanTeams :one
SELECT count(*)::bigint
FROM (
    SELECT t.id AS team_id
    FROM teams t
    WHERE t.status = 'active' AND t.plan_id = @plan_id
    UNION
    SELECT po.team_id
    FROM team_plan_overrides po
    JOIN teams t ON t.id = po.team_id
    WHERE t.status = 'active'
      AND po.status = 'active'
      AND po.starts_at <= @at::timestamptz
      AND po.expires_at > @at::timestamptz
      AND po.plan_id = @plan_id
) matched;

-- name: CountActivePlanOverridesForPlan :one
SELECT count(*)
FROM team_plan_overrides po
JOIN teams t ON t.id = po.team_id
WHERE po.plan_id = @plan_id
  AND po.status = 'active'
  AND po.expires_at > @at::timestamptz
  AND t.status = 'active';

-- name: PlanByName :one
SELECT * FROM team_plans WHERE name = $1;

-- name: CreatePlan :one
INSERT INTO team_plans (name, description, quota, credit_policy, default_for, max_owned_teams) VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: UpdatePlan :one
UPDATE team_plans SET name = $2, description = $3, quota = $4, credit_policy = $5, default_for = $6, max_owned_teams = $7 WHERE id = $1 RETURNING *;

-- name: ClearDefault :exec
-- Another plan becomes the default of a kind of team.
UPDATE team_plans SET default_for = NULL WHERE default_for = @default_for::text AND id <> @id;

-- name: DeletePlan :execrows
DELETE FROM team_plans WHERE id = $1;

-- name: SetTeamPlan :exec
UPDATE teams SET plan_id = $2 WHERE id = $1;

-- name: CreateRequest :one
INSERT INTO team_requests (team_id, kind, plan_id, quota, credits, reason, requested_by, requested_by_name, max_owned_teams)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING *;

-- name: ListRequests :many
-- The requests of a team, or of every team, newest first.
SELECT r.*, t.name AS team_name, p.name AS plan_name
FROM team_requests r
JOIN teams t ON t.id = r.team_id
LEFT JOIN team_plans p ON p.id = r.plan_id
WHERE (sqlc.narg(team_id)::uuid IS NULL OR r.team_id = sqlc.narg(team_id))
  AND (@status::text = '' OR r.status = @status)
ORDER BY r.created_at DESC
LIMIT @lim OFFSET @off;

-- name: CountRequests :one
SELECT count(*) FROM team_requests
WHERE (sqlc.narg(team_id)::uuid IS NULL OR team_id = sqlc.narg(team_id))
  AND (@status::text = '' OR status = @status);

-- name: GetRequest :one
SELECT * FROM team_requests WHERE id = $1;

-- name: LockRequest :one
SELECT * FROM team_requests WHERE id = $1 FOR UPDATE;

-- name: DecideRequest :one
UPDATE team_requests
SET status = @status, decided_by = @decided_by, decided_by_name = @decided_by_name, note = @note, decided_at = now(),
    credit_expires_at = coalesce(sqlc.narg('credit_expires_at')::timestamptz, credit_expires_at),
    quota_expires_at = coalesce(sqlc.narg('quota_expires_at')::timestamptz, quota_expires_at),
    plan_expires_at = coalesce(sqlc.narg('plan_expires_at')::timestamptz, plan_expires_at)
WHERE id = @id AND status = 'pending'
RETURNING *;

-- name: AllPlans :many
SELECT * FROM team_plans;

-- name: ActiveQuotaOverride :one
SELECT * FROM team_quota_overrides
WHERE team_id = @team_id
  AND status = 'active'
  AND starts_at <= @at::timestamptz
  AND expires_at > @at::timestamptz
ORDER BY created_at DESC
LIMIT 1;

-- name: RevokeActiveQuotaOverride :many
UPDATE team_quota_overrides
SET status = 'revoked', ended_by = sqlc.narg('ended_by'), ended_name = @ended_name, ended_at = @at::timestamptz
WHERE team_id = @team_id AND status = 'active' AND expires_at > @at::timestamptz
RETURNING *;

-- name: CreateQuotaOverride :one
INSERT INTO team_quota_overrides (team_id, quota, max_owned_teams, note, starts_at, expires_at, created_by, created_name, request_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: TeamsWithExpiredQuotaOverrides :many
SELECT DISTINCT o.team_id
FROM team_quota_overrides o
JOIN teams t ON t.id = o.team_id
WHERE t.status = 'active'
  AND o.status = 'active'
  AND o.expires_at <= @at::timestamptz
  AND o.team_id > @after
ORDER BY o.team_id
LIMIT @lim;

-- name: ExpireDueQuotaOverrides :many
UPDATE team_quota_overrides
SET status = 'expired', ended_name = 'system', ended_at = @at::timestamptz
WHERE team_id = @team_id
  AND status = 'active'
  AND expires_at <= @at::timestamptz
RETURNING *;

-- name: ActivePlanOverride :one
SELECT * FROM team_plan_overrides
WHERE team_id = @team_id
  AND status = 'active'
  AND starts_at <= @at::timestamptz
  AND expires_at > @at::timestamptz
  AND plan_id IS NOT NULL
ORDER BY created_at DESC
LIMIT 1;

-- name: RevokeActivePlanOverride :many
UPDATE team_plan_overrides
SET status = 'revoked', ended_by = sqlc.narg('ended_by'), ended_name = @ended_name, ended_at = @at::timestamptz
WHERE team_id = @team_id AND status = 'active' AND expires_at > @at::timestamptz
RETURNING *;

-- name: CreatePlanOverride :one
INSERT INTO team_plan_overrides (team_id, plan_id, plan_name, note, starts_at, expires_at, created_by, created_name, request_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: TeamsWithExpiredPlanOverrides :many
SELECT DISTINCT o.team_id
FROM team_plan_overrides o
JOIN teams t ON t.id = o.team_id
WHERE t.status = 'active'
  AND o.status = 'active'
  AND o.expires_at <= @at::timestamptz
  AND o.team_id > @after
ORDER BY o.team_id
LIMIT @lim;

-- name: ExpireDuePlanOverrides :many
UPDATE team_plan_overrides
SET status = 'expired', ended_name = 'system', ended_at = @at::timestamptz
WHERE team_id = @team_id
  AND status = 'active'
  AND expires_at <= @at::timestamptz
RETURNING *;

-- name: ListAllPlanCreditSchedules :many
SELECT * FROM credit_schedules
WHERE target_kind = 'plan' AND target_plan_id IS NOT NULL
ORDER BY created_at ASC, id ASC;

-- name: ListPlanCreditSchedules :many
SELECT * FROM credit_schedules
WHERE target_kind = 'plan' AND target_plan_id = $1
ORDER BY created_at ASC, id ASC;

-- name: ListPlanCreditSchedulesForUpdate :many
SELECT * FROM credit_schedules
WHERE target_kind = 'plan' AND target_plan_id = $1
ORDER BY created_at ASC, id ASC
FOR UPDATE;

-- name: GetCreditSchedule :one
SELECT * FROM credit_schedules WHERE id = $1;

-- name: CreatePlanCreditSchedule :one
INSERT INTO credit_schedules (
    name, description, enabled, status, target_kind, target_team_id, target_plan_id,
    cron_expr, timezone, credits, validity_spec, note, next_run_at, created_by, created_name
)
VALUES (
    $1, $2, $3,
    CASE WHEN NOT $3 THEN 'disabled' ELSE 'active' END,
    'plan', NULL, $4, $5, $6, $7, $8, $9, $10, $11, $12
)
RETURNING *;

-- name: UpdatePlanCreditSchedule :one
UPDATE credit_schedules
SET name = $2, description = $3, enabled = $4,
    status = CASE WHEN NOT $4 THEN 'disabled' ELSE 'active' END,
    cron_expr = $5, timezone = $6, credits = $7, validity_spec = $8, note = $9,
    next_run_at = $10, last_error = ''
WHERE id = $1 AND target_kind = 'plan' AND target_plan_id = $11
RETURNING *;

-- name: DeletePlanCreditSchedulesExcept :exec
DELETE FROM credit_schedules
WHERE target_kind = 'plan'
  AND target_plan_id = @plan_id
  AND NOT (id = ANY(@keep_ids::uuid[]));

-- name: ClaimDueCreditSchedules :many
SELECT * FROM credit_schedules
WHERE enabled
  AND target_kind = 'plan'
  AND target_plan_id IS NOT NULL
  AND next_run_at IS NOT NULL
  AND next_run_at <= @at::timestamptz
ORDER BY next_run_at, id
LIMIT @lim
FOR UPDATE SKIP LOCKED;

-- name: AdvanceCreditSchedule :exec
UPDATE credit_schedules
SET next_run_at = sqlc.narg('next_run_at'),
    last_slot_at = sqlc.narg('last_slot_at'),
    last_error = @last_error,
    status = CASE
        WHEN NOT enabled THEN 'disabled'
        WHEN sqlc.narg('next_run_at')::timestamptz IS NULL AND @last_error::text <> '' THEN 'error'
        ELSE 'active'
    END
WHERE id = @id;

-- name: RecordCreditScheduleRun :exec
UPDATE credit_schedules
SET last_run_at = @last_run_at::timestamptz, last_granted_teams = @last_granted_teams, last_error = @last_error
WHERE id = @id;

-- name: RecordCreditScheduleError :exec
UPDATE credit_schedules
SET last_error = @last_error
WHERE id = @id;

-- name: ActivePlanOverridesForTeams :many
SELECT DISTINCT ON (team_id) team_id, plan_id
FROM team_plan_overrides
WHERE team_id = ANY(@ids::uuid[])
  AND status = 'active'
  AND starts_at <= @at::timestamptz
  AND expires_at > @at::timestamptz
  AND plan_id IS NOT NULL
ORDER BY team_id, created_at DESC;

-- name: ActiveTeamIDsByPlanAfter :many
SELECT id FROM (
    (
        SELECT t.id
        FROM teams t
        WHERE t.status = 'active'
          AND t.plan_id = @plan_id::uuid
          AND t.id > @after
          AND NOT EXISTS (
              SELECT 1 FROM team_plan_overrides po
              WHERE po.team_id = t.id
                AND po.status = 'active'
                AND po.starts_at <= @at::timestamptz
                AND po.expires_at > @at::timestamptz
                AND po.plan_id IS NOT NULL
                AND po.plan_id <> @plan_id::uuid
          )
        ORDER BY t.id
        LIMIT @lim
    )
    UNION
    (
        SELECT po.team_id AS id
        FROM team_plan_overrides po
        JOIN teams t ON t.id = po.team_id
        WHERE po.status = 'active'
          AND po.plan_id = @plan_id::uuid
          AND po.starts_at <= @at::timestamptz
          AND po.expires_at > @at::timestamptz
          AND po.team_id > @after
          AND t.status = 'active'
        ORDER BY po.team_id
        LIMIT @lim
    )
    UNION
    (
        SELECT t.id
        FROM teams t
        WHERE @default_for::text <> ''
          AND t.status = 'active'
          AND t.plan_id IS NULL
          AND t.id > @after
          AND (t.personal_user_id IS NOT NULL) = (@default_for::text = 'personal')
          AND NOT EXISTS (
              SELECT 1 FROM team_plan_overrides po
              WHERE po.team_id = t.id
                AND po.status = 'active'
                AND po.starts_at <= @at::timestamptz
                AND po.expires_at > @at::timestamptz
                AND po.plan_id IS NOT NULL
          )
        ORDER BY t.id
        LIMIT @lim
    )
) matched
ORDER BY id
LIMIT @lim;
