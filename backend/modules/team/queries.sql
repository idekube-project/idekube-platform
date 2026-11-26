-- name: GetTeam :one
SELECT * FROM teams WHERE id = $1;

-- name: LockTeam :one
SELECT * FROM teams WHERE id = $1 FOR UPDATE;

-- name: PersonalTeam :one
SELECT * FROM teams WHERE personal_user_id = $1;

-- name: CreateTeam :one
INSERT INTO teams (name, description, personal_user_id) VALUES ($1, $2, $3)
RETURNING *;

-- name: UpdateTeam :one
UPDATE teams SET name = $2, description = $3, quota = $4, credit_policy = $5, status = $6, member_quota = $7, max_owned_teams = $8
WHERE id = $1
RETURNING *;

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
ORDER BY CASE m.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'member' THEN 2 ELSE 3 END, lower(u.username);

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
WHERE m.user_id = $1 AND t.personal_user_id IS NULL AND t.status = 'active';

-- name: Successor :one
SELECT user_id FROM team_members
WHERE team_id = $1 AND user_id <> $2
ORDER BY CASE role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'member' THEN 2 ELSE 3 END, created_at
LIMIT 1;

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

-- name: ClaimMetering :many
SELECT * FROM teams
WHERE metered_at <= now() - make_interval(secs => @every::float8)
ORDER BY metered_at
LIMIT @lim
FOR UPDATE SKIP LOCKED;

-- name: SetMetered :exec
UPDATE teams SET metered_at = @metered_at WHERE id = ANY(@ids::uuid[]);

-- name: ActiveTeamsAfter :many
SELECT id, personal_user_id, credit_policy, plan_id FROM teams
WHERE status = 'active' AND id > @after
ORDER BY id
LIMIT @lim;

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
DELETE FROM team_invitations WHERE expires_at < now();

-- name: SetMembersQuota :execrows
UPDATE team_members SET quota = $3 WHERE team_id = $1 AND user_id = $2;

-- name: MemberQuota :one
SELECT role, quota FROM team_members WHERE team_id = $1 AND user_id = $2;

-- name: ListPlans :many
SELECT p.*, (SELECT count(*) FROM teams t WHERE t.plan_id = p.id AND t.status = 'active') AS teams
FROM team_plans p ORDER BY p.name;

-- name: GetPlan :one
SELECT * FROM team_plans WHERE id = $1;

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
INSERT INTO team_requests (team_id, kind, plan_id, quota, credits, reason, requested_by, requested_by_name, max_owned_teams, credit_validity)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *;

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

-- name: LockRequest :one
SELECT * FROM team_requests WHERE id = $1 FOR UPDATE;

-- name: DecideRequest :one
UPDATE team_requests
SET status = @status, decided_by = @decided_by, decided_by_name = @decided_by_name, note = @note, decided_at = now(),
    credit_validity = coalesce(sqlc.narg('credit_validity')::varchar(16), credit_validity),
    credit_expires_at = coalesce(sqlc.narg('credit_expires_at')::timestamptz, credit_expires_at)
WHERE id = @id AND status = 'pending'
RETURNING *;

-- name: AllPlans :many
SELECT * FROM team_plans;
