-- name: SigningKey :one
SELECT * FROM canvas_keys ORDER BY created_at DESC LIMIT 1;

-- name: ListKeys :many
SELECT * FROM canvas_keys ORDER BY created_at;

-- name: AddKey :exec
INSERT INTO canvas_keys (kid, private_key) VALUES ($1, $2);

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
UPDATE canvas_platforms SET title = $2, api_client_id = $3, api_client_secret = $4, learner_quota = $5
WHERE id = $1
RETURNING *;

-- name: DeletePlatform :execrows
DELETE FROM canvas_platforms WHERE id = $1;

-- name: GetCourse :one
SELECT * FROM canvas_courses WHERE platform_id = $1 AND context_id = $2;

-- name: CourseOfTeam :one
SELECT c.*, p.title AS platform_title FROM canvas_courses c JOIN canvas_platforms p ON p.id = c.platform_id
WHERE c.team_id = $1;

-- name: AddCourse :exec
INSERT INTO canvas_courses (platform_id, context_id, team_id, title, api_id) VALUES ($1, $2, $3, $4, $5);

-- name: UpdateCourse :exec
UPDATE canvas_courses SET title = $3, api_id = CASE WHEN @api_id::text = '' THEN api_id ELSE @api_id END
WHERE platform_id = $1 AND context_id = $2;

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
INSERT INTO canvas_activities (team_id, title, template_id, cpu_m, memory_mb, files, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetActivity :one
SELECT * FROM canvas_activities WHERE id = $1;

-- name: Bundled :exec
UPDATE canvas_activities SET bundle = $2, bundle_bytes = $3, state = 'ready', status_message = '', synced_at = now()
WHERE id = $1;

-- name: BundleFailed :exec
UPDATE canvas_activities SET state = CASE WHEN bundle = '' THEN 'failed' ELSE state END, status_message = $2
WHERE id = $1;

-- name: Resync :exec
UPDATE canvas_activities SET status_message = '' WHERE id = $1;

-- name: WorkspaceOf :one
SELECT workspace_id FROM canvas_workspaces WHERE activity_id = $1 AND user_id = $2;

-- name: AddWorkspace :exec
INSERT INTO canvas_workspaces (activity_id, user_id, workspace_id) VALUES ($1, $2, $3);

-- name: ActivityOfWorkspace :one
SELECT a.*, c.title AS course_title FROM canvas_workspaces w
JOIN canvas_activities a ON a.id = w.activity_id
JOIN canvas_courses c ON c.team_id = a.team_id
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

-- name: CountCourseLearners :one
SELECT count(*)::bigint FROM canvas_enrollments
WHERE platform_id = $1 AND context_id = $2 AND NOT teaches;
