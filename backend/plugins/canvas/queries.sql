-- name: SigningKey :one
SELECT * FROM canvas_keys ORDER BY created_at DESC LIMIT 1;

-- name: ListKeys :many
SELECT * FROM canvas_keys ORDER BY created_at;

-- name: AddKey :exec
INSERT INTO canvas_keys (kid, private_key) VALUES ($1, $2);

-- name: GetKeyForReseal :one
SELECT kid, private_key FROM canvas_keys WHERE kid = $1;

-- name: UpdateKeyPrivateKey :execrows
UPDATE canvas_keys SET private_key = @private_key
WHERE kid = @kid AND private_key = @old_private_key;

-- name: ListPlatformsForReseal :many
SELECT id, api_client_secret FROM canvas_platforms WHERE api_client_secret IS NOT NULL ORDER BY id;

-- name: GetPlatformForReseal :one
SELECT id, api_client_secret FROM canvas_platforms WHERE id = $1;

-- name: UpdatePlatformSecret :execrows
UPDATE canvas_platforms SET api_client_secret = @api_client_secret
WHERE id = @id AND api_client_secret IS NOT DISTINCT FROM @old_api_client_secret;

-- name: ListTokensForReseal :many
SELECT user_id, platform_id, access_token, refresh_token FROM canvas_tokens ORDER BY user_id, platform_id;

-- name: GetTokenForReseal :one
SELECT user_id, platform_id, access_token, refresh_token FROM canvas_tokens WHERE user_id = $1 AND platform_id = $2;

-- name: UpdateTokenSealed :execrows
UPDATE canvas_tokens SET access_token = @access_token, refresh_token = @refresh_token
WHERE user_id = @user_id AND platform_id = @platform_id
  AND access_token = @old_access_token
  AND refresh_token IS NOT DISTINCT FROM @old_refresh_token;

-- name: ListPlatformActivityIDs :many
SELECT id FROM canvas_activities WHERE platform_id = $1;

-- name: ListActiveBundles :many
SELECT bundle FROM canvas_activities WHERE bundle <> '';

-- name: ListPlatforms :many
SELECT * FROM canvas_platforms ORDER BY title;

-- name: GetPlatform :one
SELECT * FROM canvas_platforms WHERE id = $1;

-- name: PlatformOf :many
-- The platforms an issuer sent a launch from: one, unless the issuer is
-- shared, as all of Canvas's is, when the client tells them apart.
SELECT * FROM canvas_platforms WHERE issuer = @issuer AND (@client_id::text = '' OR client_id = @client_id);

-- name: SavePlatform :one
INSERT INTO canvas_platforms (title, issuer, client_id, base_url, auth_url, token_url, jwks_url)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (issuer, client_id) DO UPDATE SET
    base_url = excluded.base_url, auth_url = excluded.auth_url, token_url = excluded.token_url, jwks_url = excluded.jwks_url
RETURNING *;

-- name: UpdatePlatform :one
UPDATE canvas_platforms SET title = $2, api_client_id = $3, api_client_secret = $4
WHERE id = $1
RETURNING *;

-- name: DeletePlatform :execrows
DELETE FROM canvas_platforms WHERE id = $1;

-- name: GetCourse :one
SELECT c.platform_id, c.context_id, c.title, c.api_id,
       t.id AS active_team_id, coalesce(t.name, '')::varchar AS team_name
FROM canvas_courses c
LEFT JOIN teams t ON t.id = c.team_id AND t.status = 'active' AND t.personal_user_id IS NULL
WHERE c.platform_id = $1 AND c.context_id = $2;

-- name: SaveCourse :one
INSERT INTO canvas_courses (platform_id, context_id, title, api_id)
VALUES ($1, $2, $3, $4)
ON CONFLICT (platform_id, context_id) DO UPDATE SET
    title = excluded.title,
    api_id = CASE WHEN excluded.api_id = '' THEN canvas_courses.api_id ELSE excluded.api_id END
RETURNING *;

-- name: UpdateCourse :exec
UPDATE canvas_courses SET title = $3, api_id = CASE WHEN @api_id::text = '' THEN api_id ELSE @api_id END
WHERE platform_id = $1 AND context_id = $2;

-- name: BindCourseTeam :exec
UPDATE canvas_courses SET team_id = $3
WHERE platform_id = $1 AND context_id = $2;

-- name: CourseTeachers :many
SELECT DISTINCT e.user_id
FROM canvas_enrollments e
JOIN users u ON u.id = e.user_id
WHERE e.platform_id = $1 AND e.context_id = $2 AND e.teaches AND u.status = 'active';

-- name: ManageableTeams :many
SELECT t.id, t.name
FROM teams t
LEFT JOIN team_members m ON m.team_id = t.id AND m.user_id = @actor
WHERE t.status = 'active'
  AND t.personal_user_id IS NULL
  AND (@every::boolean OR m.role IN ('owner', 'admin'))
ORDER BY lower(t.name), t.id
LIMIT 200;

-- name: CreatableTeams :many
SELECT t.id, t.name, (t.personal_user_id IS NOT NULL)::bool AS personal
FROM teams t
JOIN team_members m ON m.team_id = t.id AND m.user_id = @actor
WHERE t.status = 'active'
  AND m.role IN ('owner', 'admin', 'member')
ORDER BY t.personal_user_id IS NULL, lower(t.name), t.id
LIMIT 200;

-- name: GetToken :one
SELECT * FROM canvas_tokens WHERE user_id = $1 AND platform_id = $2;

-- name: LockToken :one
SELECT * FROM canvas_tokens WHERE user_id = $1 AND platform_id = $2 FOR UPDATE;

-- name: SaveToken :exec
INSERT INTO canvas_tokens (user_id, platform_id, access_token, refresh_token, expires_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id, platform_id) DO UPDATE SET
    access_token = excluded.access_token, refresh_token = coalesce(excluded.refresh_token, canvas_tokens.refresh_token),
    expires_at = excluded.expires_at;

-- name: CreateActivity :one
INSERT INTO canvas_activities (platform_id, context_id, title, template_id, cpu_m, memory_mb, files, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: GetActivity :one
SELECT * FROM canvas_activities WHERE id = $1;

-- name: BeginSync :one
UPDATE canvas_activities
SET sync_state = 'syncing'
WHERE id = $1
RETURNING requested_generation;

-- name: Bundled :execrows
UPDATE canvas_activities
SET bundle = @bundle,
    bundle_bytes = @bundle_bytes,
    state = 'ready',
    sync_state = 'ready',
    synced_generation = @generation,
    status_message = '',
    synced_at = now()
WHERE id = @id AND requested_generation = @generation;

-- name: BundleFailed :exec
UPDATE canvas_activities
SET state = CASE WHEN bundle = '' THEN 'failed' ELSE state END,
    sync_state = 'failed',
    status_message = @status_message
WHERE id = @id AND requested_generation = @generation;

-- name: Resync :exec
UPDATE canvas_activities
SET requested_generation = requested_generation + 1,
    sync_state = 'pending',
    status_message = ''
WHERE id = $1;

-- name: WorkspaceOf :one
SELECT workspace_id FROM canvas_workspaces WHERE activity_id = $1 AND user_id = $2;

-- name: AddWorkspace :exec
INSERT INTO canvas_workspaces (activity_id, user_id, workspace_id) VALUES ($1, $2, $3);

-- name: ActivityOfWorkspace :one
SELECT a.*, c.title AS course_title FROM canvas_workspaces w
JOIN canvas_activities a ON a.id = w.activity_id
JOIN canvas_courses c ON c.platform_id = a.platform_id AND c.context_id = a.context_id
WHERE w.workspace_id = $1;

-- name: ActivitiesOfWorkspaces :many
SELECT w.workspace_id, a.id, a.title FROM canvas_workspaces w JOIN canvas_activities a ON a.id = w.activity_id
WHERE w.workspace_id = ANY(@ids::varchar[]);

-- name: PersonOf :one
SELECT * FROM canvas_people WHERE platform_id = $1 AND subject = $2;

-- name: Connect :one
-- Connects a person to an account, unless another holds them; it returns
-- the account that does.
INSERT INTO canvas_people (platform_id, subject, user_id, name, email) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (platform_id, subject) DO UPDATE SET name = excluded.name, email = excluded.email
    WHERE canvas_people.user_id = excluded.user_id
RETURNING user_id;

-- name: ConnectionsOf :many
SELECT c.*, p.title AS platform_title, p.base_url FROM canvas_people c JOIN canvas_platforms p ON p.id = c.platform_id
WHERE c.user_id = $1 ORDER BY c.connected_at;

-- name: Disconnect :execrows
DELETE FROM canvas_people WHERE user_id = $1 AND platform_id = $2 AND subject = $3;

-- name: ForgetToken :exec
-- The token of the files of an LMS goes with the last person of it.
DELETE FROM canvas_tokens t WHERE t.user_id = $1 AND t.platform_id = $2
    AND NOT EXISTS (SELECT 1 FROM canvas_people c WHERE c.user_id = $1 AND c.platform_id = $2);

-- name: EnrollInCourse :one
INSERT INTO canvas_enrollments (platform_id, context_id, subject, user_id, teaches)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (platform_id, context_id, subject) DO UPDATE
    SET teaches = excluded.teaches
    WHERE canvas_enrollments.user_id = excluded.user_id
RETURNING user_id;

-- name: EnrollmentOf :one
SELECT bool_or(teaches)::bool AS teaches
FROM canvas_enrollments
WHERE platform_id = $1 AND context_id = $2 AND user_id = $3
GROUP BY platform_id, context_id, user_id;
