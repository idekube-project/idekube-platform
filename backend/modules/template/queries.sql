-- name: GetTemplate :one
SELECT * FROM templates WHERE id = $1;

-- name: ListTemplates :many
SELECT * FROM templates
WHERE (enabled OR @include_disabled::boolean)
  AND (@q::text = '' OR name ILIKE '%' || @q || '%' OR description ILIKE '%' || @q || '%')
ORDER BY name
LIMIT @lim OFFSET @off;

-- name: CountTemplates :one
SELECT count(*) FROM templates
WHERE (enabled OR @include_disabled::boolean)
  AND (@q::text = '' OR name ILIKE '%' || @q || '%' OR description ILIKE '%' || @q || '%');

-- name: CreateTemplate :one
INSERT INTO templates (name, description, spec, enabled, created_by)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: UpdateTemplate :one
UPDATE templates SET name = $2, description = $3, spec = $4, enabled = $5
WHERE id = $1
RETURNING *;

-- name: DeleteTemplate :exec
DELETE FROM templates WHERE id = $1;
