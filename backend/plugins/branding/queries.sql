-- name: Versions :many
SELECT name, content_type, digest FROM branding_images;

-- name: Image :one
SELECT * FROM branding_images WHERE name = $1;

-- name: SetImage :exec
INSERT INTO branding_images (name, content_type, data, digest) VALUES ($1, $2, $3, $4)
ON CONFLICT (name) DO UPDATE SET content_type = excluded.content_type, data = excluded.data, digest = excluded.digest;

-- name: DeleteImage :execrows
DELETE FROM branding_images WHERE name = $1;
