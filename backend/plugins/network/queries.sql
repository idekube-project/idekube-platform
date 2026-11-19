-- name: ListRules :many
SELECT r.position, r.protocol, r.ports, r.peer_workspace_id, r.note, p.name AS peer_name
FROM network_rules r LEFT JOIN workspaces p ON p.id = r.peer_workspace_id
WHERE r.workspace_id = $1
ORDER BY r.position;

-- name: ClearRules :exec
DELETE FROM network_rules WHERE workspace_id = $1;

-- name: AddRule :exec
INSERT INTO network_rules (workspace_id, position, protocol, ports, peer_workspace_id, note)
VALUES ($1, $2, $3, $4, $5, $6);
