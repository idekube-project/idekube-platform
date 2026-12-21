-- name: Event :exec
INSERT INTO analysis_events (id, day, user_id, subject, kind) VALUES ($1, $2, (SELECT id FROM users WHERE id = sqlc.narg('user_id')::uuid FOR KEY SHARE), $3, $4)
ON CONFLICT (id) DO NOTHING;

-- name: EventBatch :exec
INSERT INTO analysis_events (id, day, user_id, subject, kind)
SELECT a.id, b.day, (SELECT u.id FROM users u WHERE u.id = NULLIF(c.user_id, '')::uuid FOR KEY SHARE), s.subject, d.kind
FROM unnest(@ids::text[]) WITH ORDINALITY AS a(id, ord)
JOIN unnest(@days::date[]) WITH ORDINALITY AS b(day, ord) USING (ord)
JOIN unnest(@user_ids::text[]) WITH ORDINALITY AS c(user_id, ord) USING (ord)
JOIN unnest(@subjects::text[]) WITH ORDINALITY AS s(subject, ord) USING (ord)
JOIN unnest(@kinds::text[]) WITH ORDINALITY AS d(kind, ord) USING (ord)
ON CONFLICT (id) DO NOTHING;

-- name: Sample :execrows
INSERT INTO analysis_samples (slot) VALUES ($1) ON CONFLICT (slot) DO NOTHING;

-- name: Count :exec
-- Adds a sample's minutes to the workspaces that run: used, when someone
-- reached them since the sample before.
INSERT INTO analysis_minutes (day, workspace_id, user_id, team_id, template_id, subject, running_minutes, active_minutes)
SELECT @day, w.id, w.created_by, w.team_id, w.template_id, w.end_user_subject, @step::integer,
    CASE WHEN w.last_active_at > @since THEN @step::integer ELSE 0 END
FROM workspaces w WHERE w.phase = 'running'
ON CONFLICT (day, workspace_id) DO UPDATE SET
    running_minutes = analysis_minutes.running_minutes + excluded.running_minutes,
    active_minutes = analysis_minutes.active_minutes + excluded.active_minutes,
    user_id = excluded.user_id, team_id = excluded.team_id, template_id = excluded.template_id,
    subject = excluded.subject;

-- name: Daily :many
WITH ev AS (
    SELECT day,
        count(*) FILTER (WHERE kind = 'login')::bigint AS logins,
        count(*) FILTER (WHERE kind = 'start')::bigint AS starts
    FROM analysis_events
    WHERE day BETWEEN @since::date AND @until::date
    GROUP BY day
),
mins AS (
    SELECT day,
        coalesce(sum(running_minutes), 0)::bigint AS running_minutes,
        coalesce(sum(active_minutes), 0)::bigint AS active_minutes
    FROM analysis_minutes
    WHERE day BETWEEN @since::date AND @until::date
    GROUP BY day
),
active AS (
    SELECT day, count(DISTINCT COALESCE(NULLIF(subject, ''), user_id::text))::bigint AS active_users
    FROM (
        SELECT day, user_id, subject FROM analysis_events
        WHERE day BETWEEN @since::date AND @until::date AND kind = 'login' AND (subject <> '' OR user_id IS NOT NULL)
        UNION
        SELECT day, user_id, subject FROM analysis_minutes
        WHERE day BETWEEN @since::date AND @until::date AND active_minutes > 0 AND (subject <> '' OR user_id IS NOT NULL)
    ) u
    GROUP BY day
)
SELECT d.day::date AS day,
    coalesce(a.active_users, 0)::bigint AS active_users,
    coalesce(e.logins, 0)::bigint AS logins,
    coalesce(e.starts, 0)::bigint AS starts,
    coalesce(m.running_minutes, 0)::bigint AS running_minutes,
    coalesce(m.active_minutes, 0)::bigint AS active_minutes
FROM generate_series(@since::date, @until::date, interval '1 day') AS d(day)
LEFT JOIN active a ON a.day = d.day::date
LEFT JOIN ev e ON e.day = d.day::date
LEFT JOIN mins m ON m.day = d.day::date
ORDER BY 1;

-- name: Totals :one
SELECT
    (SELECT count(DISTINCT COALESCE(NULLIF(x.subject, ''), x.user_id::text)) FROM (
        SELECT e.user_id, e.subject FROM analysis_events e WHERE e.day BETWEEN @since::date AND @until::date AND e.kind = 'login'
        UNION SELECT m.user_id, m.subject FROM analysis_minutes m WHERE m.day BETWEEN @since::date AND @until::date AND m.active_minutes > 0
    ) x WHERE x.subject <> '' OR x.user_id IS NOT NULL)::bigint AS active_users,
    (SELECT count(DISTINCT m.workspace_id) FROM analysis_minutes m WHERE m.day BETWEEN @since::date AND @until::date)::bigint AS workspaces;

-- name: ByTemplate :many
SELECT coalesce(t.name, '') AS name, m.template_id, sum(m.running_minutes)::bigint AS running_minutes,
    sum(m.active_minutes)::bigint AS active_minutes, count(DISTINCT COALESCE(NULLIF(m.subject, ''), m.user_id::text))::bigint AS users
FROM analysis_minutes m LEFT JOIN templates t ON t.id = m.template_id
WHERE m.day BETWEEN @since::date AND @until::date
GROUP BY 1, 2 ORDER BY 3 DESC LIMIT @lim;

-- name: ByTeam :many
SELECT coalesce(t.name, '') AS name, m.team_id, sum(m.running_minutes)::bigint AS running_minutes,
    sum(m.active_minutes)::bigint AS active_minutes, count(DISTINCT COALESCE(NULLIF(m.subject, ''), m.user_id::text))::bigint AS users
FROM analysis_minutes m LEFT JOIN teams t ON t.id = m.team_id
WHERE m.day BETWEEN @since::date AND @until::date
GROUP BY 1, 2 ORDER BY 3 DESC LIMIT @lim;

-- name: PerPerson :many
-- What each person did each day, a page at a time after a day and person.
WITH minutes AS (
    SELECT day, user_id, sum(running_minutes)::bigint AS running, sum(active_minutes)::bigint AS active,
        count(*)::bigint AS workspaces
    FROM analysis_minutes
    WHERE day BETWEEN greatest(@since::date, @after_day::date) AND @until::date
      AND user_id IS NOT NULL
    GROUP BY 1, 2
), events AS (
    SELECT day, user_id, count(*) FILTER (WHERE kind = 'login')::bigint AS logins,
        count(*) FILTER (WHERE kind = 'start')::bigint AS starts
    FROM analysis_events
    WHERE day BETWEEN greatest(@since::date, @after_day::date) AND @until::date
      AND user_id IS NOT NULL
    GROUP BY 1, 2
)
SELECT coalesce(m.day, e.day)::date AS day, coalesce(m.user_id, e.user_id)::uuid AS user_id, u.username,
    coalesce(m.running, 0)::bigint AS running_minutes, coalesce(m.active, 0)::bigint AS active_minutes,
    coalesce(m.workspaces, 0)::bigint AS workspaces, coalesce(e.logins, 0)::bigint AS logins,
    coalesce(e.starts, 0)::bigint AS starts
FROM minutes m FULL JOIN events e ON e.day = m.day AND e.user_id = m.user_id
JOIN users u ON u.id = coalesce(m.user_id, e.user_id)
WHERE (coalesce(m.day, e.day), coalesce(m.user_id, e.user_id)) > (@after_day::date, @after_user::uuid)
ORDER BY 1, 2
LIMIT @lim;

-- name: PruneEvents :execrows
DELETE FROM analysis_events WHERE id IN (
    SELECT id FROM analysis_events WHERE day < @before::date LIMIT @batch
);

-- name: PruneSamples :execrows
DELETE FROM analysis_samples WHERE slot IN (
    SELECT slot FROM analysis_samples WHERE slot < @before::date LIMIT @batch
);

-- name: PruneMinutes :execrows
DELETE FROM analysis_minutes WHERE (day, workspace_id) IN (
    SELECT day, workspace_id FROM analysis_minutes WHERE day < @before::date LIMIT @batch
);
