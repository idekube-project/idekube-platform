-- name: ListAuditLogs :many
SELECT * FROM audit_logs
WHERE (sqlc.narg('team_id')::uuid IS NULL OR team_id = sqlc.narg('team_id'))
  AND (@target::text = '' OR target = @target)
  AND (@subject::text = '' OR end_user_subject = @subject)
  AND (@action::text = '' OR action LIKE @action || '%')
  AND (@q::text = '' OR actor_name ILIKE '%' || @q || '%' OR impersonator_name ILIKE '%' || @q || '%' OR target ILIKE '%' || @q || '%')
  AND (sqlc.narg('since')::timestamptz IS NULL OR at >= sqlc.narg('since'))
  AND (sqlc.narg('until')::timestamptz IS NULL OR at < sqlc.narg('until'))
ORDER BY at DESC, id DESC
LIMIT @lim OFFSET @off;

-- name: CountAuditLogs :one
SELECT count(*) FROM audit_logs
WHERE (sqlc.narg('team_id')::uuid IS NULL OR team_id = sqlc.narg('team_id'))
  AND (@target::text = '' OR target = @target)
  AND (@subject::text = '' OR end_user_subject = @subject)
  AND (@action::text = '' OR action LIKE @action || '%')
  AND (@q::text = '' OR actor_name ILIKE '%' || @q || '%' OR impersonator_name ILIKE '%' || @q || '%' OR target ILIKE '%' || @q || '%')
  AND (sqlc.narg('since')::timestamptz IS NULL OR at >= sqlc.narg('since'))
  AND (sqlc.narg('until')::timestamptz IS NULL OR at < sqlc.narg('until'));

-- name: ListTeamAuditLogs :many
SELECT * FROM audit_logs
WHERE team_id = @team_id::uuid
  AND (@target::text = '' OR target = @target)
  AND (@subject::text = '' OR end_user_subject = @subject)
  AND (@action::text = '' OR action LIKE @action || '%')
  AND (@q::text = '' OR actor_name ILIKE '%' || @q || '%' OR impersonator_name ILIKE '%' || @q || '%' OR target ILIKE '%' || @q || '%')
  AND (sqlc.narg('since')::timestamptz IS NULL OR at >= sqlc.narg('since'))
  AND (sqlc.narg('until')::timestamptz IS NULL OR at < sqlc.narg('until'))
ORDER BY at DESC, id DESC
LIMIT @lim OFFSET @off;

-- name: CountTeamAuditLogs :one
SELECT count(*) FROM audit_logs
WHERE team_id = @team_id::uuid
  AND (@target::text = '' OR target = @target)
  AND (@subject::text = '' OR end_user_subject = @subject)
  AND (@action::text = '' OR action LIKE @action || '%')
  AND (@q::text = '' OR actor_name ILIKE '%' || @q || '%' OR impersonator_name ILIKE '%' || @q || '%' OR target ILIKE '%' || @q || '%')
  AND (sqlc.narg('since')::timestamptz IS NULL OR at >= sqlc.narg('since'))
  AND (sqlc.narg('until')::timestamptz IS NULL OR at < sqlc.narg('until'));

-- In batches, so that years of records go without one long transaction.
-- name: PruneAuditLogs :execrows
DELETE FROM audit_logs WHERE id IN (
    SELECT id FROM audit_logs
    WHERE at < now() - make_interval(days => @retention_days::int)
    ORDER BY id
    LIMIT @batch
);

-- name: ExportAuditLogs :many
SELECT * FROM audit_logs
WHERE id > @after
  AND (sqlc.narg('team_id')::uuid IS NULL OR team_id = sqlc.narg('team_id'))
  AND (@target::text = '' OR target = @target)
  AND (@subject::text = '' OR end_user_subject = @subject)
  AND (@action::text = '' OR action LIKE @action || '%')
  AND (@q::text = '' OR actor_name ILIKE '%' || @q || '%' OR impersonator_name ILIKE '%' || @q || '%' OR target ILIKE '%' || @q || '%')
  AND (sqlc.narg('since')::timestamptz IS NULL OR at >= sqlc.narg('since'))
  AND (sqlc.narg('until')::timestamptz IS NULL OR at < sqlc.narg('until'))
ORDER BY id
LIMIT @lim;
