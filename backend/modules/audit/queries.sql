-- name: InsertAuditLog :exec
INSERT INTO audit_logs (actor_id, actor_name, action, target, ip, detail)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListAuditLogs :many
SELECT * FROM audit_logs
WHERE (@q::text = '' OR actor_name ILIKE '%' || @q || '%' OR target ILIKE '%' || @q || '%')
  AND (@action::text = '' OR action LIKE @action || '%')
  AND (sqlc.narg('since')::timestamptz IS NULL OR at >= sqlc.narg('since'))
  AND (sqlc.narg('until')::timestamptz IS NULL OR at < sqlc.narg('until'))
ORDER BY id DESC
LIMIT @lim OFFSET @off;

-- name: CountAuditLogs :one
SELECT count(*) FROM audit_logs
WHERE (@q::text = '' OR actor_name ILIKE '%' || @q || '%' OR target ILIKE '%' || @q || '%')
  AND (@action::text = '' OR action LIKE @action || '%')
  AND (sqlc.narg('since')::timestamptz IS NULL OR at >= sqlc.narg('since'))
  AND (sqlc.narg('until')::timestamptz IS NULL OR at < sqlc.narg('until'));

-- name: PruneAuditLogs :execrows
DELETE FROM audit_logs WHERE at < now() - make_interval(days => @retention_days::int);
