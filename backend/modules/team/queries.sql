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
UPDATE teams SET name = $2, description = $3, quota = $4, credit_policy = $5, status = $6
WHERE id = $1
RETURNING *;

-- name: DeleteTeam :exec
DELETE FROM teams WHERE id = $1;

-- name: ListDeletingTeams :many
SELECT id FROM teams WHERE status = 'deleting';

-- name: ListTeams :many
SELECT t.*, m.role AS my_role,
       (SELECT count(*) FROM team_members c WHERE c.team_id = t.id) AS members
FROM teams t LEFT JOIN team_members m ON m.team_id = t.id AND m.user_id = @actor
WHERE t.status = 'active'
  AND (NOT @mine::boolean OR m.user_id IS NOT NULL)
  AND (@q::text = '' OR t.name ILIKE '%' || @q || '%')
  AND (@kind::text = '' OR (@kind = 'personal') = (t.personal_user_id IS NOT NULL))
ORDER BY t.personal_user_id IS NULL, lower(t.name), t.id
LIMIT @lim OFFSET @off;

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
SELECT coalesce(sum(amount), 0)::bigint FROM credit_ledger WHERE team_id = $1;

-- name: SpentSince :one
SELECT coalesce(-sum(amount), 0)::bigint FROM credit_ledger
WHERE team_id = $1 AND kind = 'usage' AND at >= @since;

-- name: AddCredit :execrows
INSERT INTO credit_ledger (team_id, at, kind, amount, key, note, actor_id, actor_name)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (team_id, key) DO NOTHING;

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
UPDATE teams SET metered_at = $2 WHERE id = $1;

-- name: ActiveTeamsAfter :many
SELECT id, personal_user_id, credit_policy FROM teams
WHERE status = 'active' AND id > @after
ORDER BY id
LIMIT @lim;

-- name: JoinTeam :exec
-- Makes someone a member with a role; an owner stays one.
INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)
ON CONFLICT (team_id, user_id) DO UPDATE SET role = excluded.role WHERE team_members.role <> 'owner';

-- name: CountMembers :one
SELECT count(*) FROM team_members WHERE team_id = $1 AND role = $2;

-- name: SetTeamQuota :exec
UPDATE teams SET quota = $2 WHERE id = $1;

-- name: SetCreditState :exec
UPDATE teams SET credit_state = @credit_state, exhausted_at = sqlc.narg('exhausted_at') WHERE id = @id;

-- name: TeamNames :many
SELECT t.id, t.name, (t.personal_user_id IS NOT NULL)::bool AS personal FROM teams t WHERE t.id = ANY(@ids::uuid[]);
