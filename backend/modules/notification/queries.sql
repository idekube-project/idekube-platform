-- name: Notify :execrows
-- Delivers a notification of a kind to people, with the email they are owed.
INSERT INTO notification_inbox (user_id, kind, source, params, title, body, link, email_due)
SELECT u.id, @kind, @source, @params, @title, @body, @link,
    u.email IS NOT NULL AND coalesce(p.email, @email_by_default::boolean)
FROM users u
LEFT JOIN notification_preferences p ON p.user_id = u.id AND p.kind = @kind
WHERE u.id = ANY(@users::uuid[]) AND u.status = 'active'
ON CONFLICT (user_id, source) DO NOTHING;

-- name: CreateAnnouncement :one
INSERT INTO notification_announcements (author_id, author_name, title, body, audience, email)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: Announce :execrows
-- Delivers an announcement to its audience: everyone active, or the members
-- of teams, the holders of roles, or people named.
INSERT INTO notification_inbox (user_id, kind, source, title, body, link, email_due)
SELECT u.id, 'announcement', 'announcement:' || a.id, a.title, a.body, '/notifications',
    a.email AND u.email IS NOT NULL AND coalesce(p.email, true)
FROM notification_announcements a
CROSS JOIN users u
LEFT JOIN notification_preferences p ON p.user_id = u.id AND p.kind = 'announcement'
WHERE a.id = @id AND u.status = 'active' AND (
    @everyone::boolean
    OR u.id = ANY(@users::uuid[])
    OR EXISTS (SELECT 1 FROM team_members m WHERE m.user_id = u.id AND m.team_id = ANY(@teams::uuid[]))
    OR EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id AND r.role = ANY(@roles::text[]))
)
ON CONFLICT (user_id, source) DO NOTHING;

-- name: SetRecipients :exec
UPDATE notification_announcements SET recipients = $2 WHERE id = $1;

-- name: ListAnnouncements :many
SELECT * FROM notification_announcements ORDER BY created_at DESC LIMIT @lim OFFSET @off;

-- name: CountAnnouncements :one
SELECT count(*) FROM notification_announcements;

-- name: ListInbox :many
SELECT * FROM notification_inbox
WHERE user_id = @user_id AND (NOT @unread::boolean OR read_at IS NULL)
ORDER BY id DESC LIMIT @lim OFFSET @off;

-- name: CountInbox :one
SELECT count(*) FROM notification_inbox
WHERE user_id = @user_id AND (NOT @unread::boolean OR read_at IS NULL);

-- name: MarkRead :execrows
UPDATE notification_inbox SET read_at = now()
WHERE user_id = @user_id AND read_at IS NULL AND (@every::boolean OR id = ANY(@ids::bigint[]));

-- name: ListPreferences :many
SELECT kind, email FROM notification_preferences WHERE user_id = $1;

-- name: SetPreference :exec
INSERT INTO notification_preferences (user_id, kind, email) VALUES ($1, $2, $3)
ON CONFLICT (user_id, kind) DO UPDATE SET email = excluded.email;

-- name: DueEmails :many
-- The emails owed, oldest first, with what writing them needs.
SELECT n.id, n.kind, n.params, n.title, n.body, n.link, n.created_at, n.email_attempts,
    u.email AS address, u.locale, u.username
FROM notification_inbox n
JOIN users u ON u.id = n.user_id
WHERE n.email_due AND u.email IS NOT NULL
ORDER BY n.id
LIMIT $1;

-- name: Emailed :exec
UPDATE notification_inbox SET email_due = false, emailed_at = now(), email_error = '' WHERE id = $1;

-- name: EmailFailed :exec
-- An email that keeps failing is given up on.
UPDATE notification_inbox
SET email_attempts = email_attempts + 1, email_error = @error, email_due = email_attempts + 1 < @attempts::integer
WHERE id = @id;

-- name: GiveUpOld :execrows
-- An email that could not be sent for so long is no longer news.
UPDATE notification_inbox SET email_due = false, email_error = 'no longer news when it could be sent'
WHERE email_due AND created_at < now() - make_interval(secs => @max_age_s::double precision);

-- name: PruneInbox :execrows
DELETE FROM notification_inbox WHERE created_at < now() - make_interval(days => @days);

-- name: EmailOwed :one
SELECT email_due FROM notification_inbox WHERE user_id = $1 AND source = $2;

-- name: Mail :exec
-- Owes an email to addresses of no account.
INSERT INTO notification_mail (kind, source, address, locale, params, link)
SELECT @kind, @source, address, @locale, @params, @link FROM unnest(@addresses::text[]) AS address
ON CONFLICT (address, source) DO NOTHING;

-- name: DueMail :many
SELECT * FROM notification_mail ORDER BY id LIMIT $1;

-- name: Mailed :exec
DELETE FROM notification_mail WHERE id = $1;

-- name: MailFailed :exec
-- What keeps failing, or is no longer news, is given up on.
UPDATE notification_mail SET attempts = attempts + 1, error = @error WHERE id = @id;

-- name: GiveUpMail :execrows
DELETE FROM notification_mail
WHERE attempts >= @attempts::integer OR created_at < now() - make_interval(secs => @max_age_s::double precision);
