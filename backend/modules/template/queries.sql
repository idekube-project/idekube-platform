-- name: GetTemplate :one
SELECT t.*, coalesce(team.name, '')::text AS team_name
FROM templates t LEFT JOIN teams team ON team.id = t.team_id
WHERE t.id = $1;

-- name: LockTemplate :one
SELECT * FROM templates WHERE id = $1 FOR UPDATE;

-- name: ListTemplates :many
SELECT t.*, coalesce(team.name, '')::text AS team_name
FROM templates t LEFT JOIN teams team ON team.id = t.team_id
WHERE CASE @scope::text
        WHEN 'usable' THEN t.published IS NOT NULL AND t.enabled AND (t.visibility = 'public' OR t.team_id IS NULL
            OR t.team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = @actor))
        WHEN 'team' THEN t.team_id = @team_id
        WHEN 'global' THEN t.team_id IS NULL
        WHEN 'review' THEN EXISTS (
            SELECT 1 FROM template_revisions r WHERE r.template_id = t.id AND r.status = 'pending')
        ELSE true
      END
  AND (@q::text = '' OR t.name ILIKE '%' || @q || '%')
ORDER BY lower(t.name), t.id
LIMIT @lim OFFSET @off;

-- name: CountTemplates :one
SELECT count(*)
FROM templates t
WHERE CASE @scope::text
        WHEN 'usable' THEN t.published IS NOT NULL AND t.enabled AND (t.visibility = 'public' OR t.team_id IS NULL
            OR t.team_id IN (SELECT m.team_id FROM team_members m WHERE m.user_id = @actor))
        WHEN 'team' THEN t.team_id = @team_id
        WHEN 'global' THEN t.team_id IS NULL
        WHEN 'review' THEN EXISTS (
            SELECT 1 FROM template_revisions r WHERE r.template_id = t.id AND r.status = 'pending')
        ELSE true
      END
  AND (@q::text = '' OR t.name ILIKE '%' || @q || '%');

-- name: CreateTemplate :one
INSERT INTO templates (team_id, name, created_by, visibility)
VALUES ($1, $2, $3, CASE WHEN $1::uuid IS NULL THEN 'public' ELSE 'team' END)
RETURNING *;

-- name: UpdateTemplate :exec
UPDATE templates SET visibility = $2, enabled = $3 WHERE id = $1;

-- name: Publish :exec
UPDATE templates SET published = $2 WHERE id = $1;

-- A template is listed by the name of its published revision, or else of its latest one.
-- name: RefreshName :exec
UPDATE templates t SET name = r.name
FROM template_revisions r
WHERE t.id = $1 AND r.template_id = t.id
  AND r.number = coalesce(t.published, (SELECT max(number) FROM template_revisions WHERE template_id = t.id));

-- name: MoveTemplate :exec
UPDATE templates
SET team_id = $2,
    visibility = CASE
        WHEN $2::uuid IS NULL THEN 'public'
        WHEN team_id IS NULL THEN 'team'
        ELSE visibility
    END
WHERE id = $1;

-- name: DeleteTemplate :exec
DELETE FROM templates WHERE id = $1;

-- name: ListTeamTemplates :many
SELECT id FROM templates WHERE team_id = $1 ORDER BY id;

-- name: TemplatesByTeam :many
SELECT id FROM templates WHERE id = ANY(@ids::uuid[]) ORDER BY team_id NULLS FIRST, id;

-- name: GetRevision :one
SELECT r.*, a.username AS author_name, v.username AS reviewer_name
FROM template_revisions r
LEFT JOIN users a ON a.id = r.author_id
LEFT JOIN users v ON v.id = r.reviewer_id
WHERE r.template_id = $1 AND r.number = $2;

-- name: ListRevisions :many
SELECT r.*, a.username AS author_name, v.username AS reviewer_name
FROM template_revisions r
LEFT JOIN users a ON a.id = r.author_id
LEFT JOIN users v ON v.id = r.reviewer_id
WHERE r.template_id = $1
ORDER BY r.number DESC;

-- Published and open revisions of the given templates.
-- name: CurrentRevisions :many
SELECT r.*, a.username AS author_name, v.username AS reviewer_name
FROM template_revisions r
JOIN templates t ON t.id = r.template_id
LEFT JOIN users a ON a.id = r.author_id
LEFT JOIN users v ON v.id = r.reviewer_id
WHERE r.template_id = ANY(@ids::uuid[])
  AND (r.number = t.published OR r.status IN ('draft', 'pending'));

-- name: OpenRevision :one
SELECT * FROM template_revisions
WHERE template_id = $1 AND status IN ('draft', 'pending')
FOR UPDATE;

-- name: CreateRevision :one
INSERT INTO template_revisions (template_id, number, source, spec, name, author_id)
SELECT $1, coalesce(max(number), 0) + 1, $2, $3, $4, $5
FROM template_revisions WHERE template_id = $1
RETURNING *;

-- name: UpdateDraft :exec
UPDATE template_revisions SET source = $3, spec = $4, name = $5, author_id = $6
WHERE template_id = $1 AND number = $2 AND status = 'draft';

-- name: DeleteDraft :execrows
DELETE FROM template_revisions WHERE template_id = $1 AND number = $2 AND status = 'draft';

-- name: CountRevisions :one
SELECT count(*) FROM template_revisions WHERE template_id = $1;

-- name: SubmitRevision :execrows
UPDATE template_revisions SET status = 'pending', submitted_at = now()
WHERE template_id = $1 AND number = $2 AND status = 'draft';

-- name: WithdrawRevision :execrows
UPDATE template_revisions SET status = 'withdrawn'
WHERE template_id = $1 AND number = $2 AND status = 'pending';

-- name: ReviewRevision :execrows
UPDATE template_revisions
SET status = @status, reviewer_id = @reviewer_id, reviewed_at = now(), review_note = @note
WHERE template_id = @template_id AND number = @number AND status = 'pending';
