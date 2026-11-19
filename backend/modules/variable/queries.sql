-- name: ListUserVariables :many
SELECT * FROM variables WHERE user_id = @user_id ORDER BY name;

-- name: ListWorkspaceVariables :many
SELECT * FROM variables WHERE workspace_id = @workspace_id ORDER BY name;

-- name: SetUserVariable :one
INSERT INTO variables (user_id, name, value) VALUES (@user_id, @name, @value)
ON CONFLICT (user_id, name) WHERE user_id IS NOT NULL DO UPDATE SET value = EXCLUDED.value
RETURNING *;

-- name: SetWorkspaceVariable :one
INSERT INTO variables (workspace_id, name, value) VALUES (@workspace_id, @name, @value)
ON CONFLICT (workspace_id, name) WHERE workspace_id IS NOT NULL DO UPDATE SET value = EXCLUDED.value
RETURNING *;

-- name: DeleteUserVariable :execrows
DELETE FROM variables WHERE user_id = @user_id AND name = @name;

-- name: DeleteWorkspaceVariable :execrows
DELETE FROM variables WHERE workspace_id = @workspace_id AND name = @name;

-- name: CountUserVariables :one
SELECT count(*) FROM variables WHERE user_id = @user_id;

-- name: CountWorkspaceVariables :one
SELECT count(*) FROM variables WHERE workspace_id = @workspace_id;

-- name: SidecarVariables :many
-- The workspace's own variables, and with creators its creator's.
SELECT v.name, v.value, (v.workspace_id IS NOT NULL)::boolean AS own
FROM variables v JOIN workspaces w ON w.id = @workspace_id
WHERE v.workspace_id = w.id OR @creators::boolean AND v.user_id = w.created_by;
