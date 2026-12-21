-- name: Notify :execrows
-- Delivers a notification of a kind to people, with the email they are owed.
INSERT INTO notification_inbox (user_id, kind, source, params, title, body, link, email_due, email_status)
SELECT u.id, @kind, @source, @params, @title, @body, @link,
    (@mailed::boolean AND u.email IS NOT NULL AND coalesce(p.email, @email_by_default::boolean)),
    CASE WHEN @mailed::boolean AND u.email IS NOT NULL AND coalesce(p.email, @email_by_default::boolean) THEN 'pending' ELSE 'none' END
FROM users u
LEFT JOIN notification_preferences p ON p.user_id = u.id AND p.kind = @kind
WHERE u.id = ANY(@users::uuid[]) AND u.status = 'active'
ON CONFLICT (user_id, source) DO NOTHING;

-- name: CreateAnnouncement :one
INSERT INTO notification_announcements (author_id, author_name, title, body, audience, email, status)
VALUES ($1, $2, $3, $4, $5, $6, 'pending')
RETURNING *;

-- name: GetAnnouncement :one
SELECT * FROM notification_announcements WHERE id = $1;

-- name: AnnounceAudienceBatch :many
-- Returns the next cursor batch of active user IDs in an announcement's audience.
SELECT u.id
FROM users u
WHERE u.status = 'active'
  AND u.id > @after_id::uuid
  AND (
    @everyone::boolean
    OR u.id = ANY(@users::uuid[])
    OR EXISTS (SELECT 1 FROM team_members m WHERE m.user_id = u.id AND m.team_id = ANY(@teams::uuid[]))
    OR EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id = u.id AND r.role = ANY(@roles::text[]))
    OR u.tags && @tags::text[]
)
ORDER BY u.id
LIMIT @lim;

-- name: AnnounceUsersBatch :execrows
-- Delivers an announcement to one bounded batch of active users.
INSERT INTO notification_inbox (user_id, kind, source, title, body, link, email_due, email_status)
SELECT u.id, 'announcement', 'announcement:' || a.id, a.title, a.body, '/notifications',
    (a.email AND u.email IS NOT NULL AND coalesce(p.email, true)),
    CASE WHEN a.email AND u.email IS NOT NULL AND coalesce(p.email, true) THEN 'pending' ELSE 'none' END
FROM notification_announcements a
JOIN users u ON u.id = ANY(@users::uuid[])
LEFT JOIN notification_preferences p ON p.user_id = u.id AND p.kind = 'announcement'
WHERE a.id = @id AND u.status = 'active'
ON CONFLICT (user_id, source) DO NOTHING;

-- name: CountInboxBySource :one
SELECT count(*) FROM notification_inbox WHERE source = $1;

-- name: SetAnnouncementDelivering :exec
UPDATE notification_announcements SET status = 'delivering'
WHERE id = $1 AND status = 'pending';

-- name: SetRecipients :exec
UPDATE notification_announcements SET recipients = $2, status = 'sent' WHERE id = $1;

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
SELECT kind, email, webhook FROM notification_preferences WHERE user_id = $1;

-- name: SetPreference :exec
INSERT INTO notification_preferences (user_id, kind, email, webhook) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, kind) DO UPDATE SET email = excluded.email, webhook = excluded.webhook;

-- name: DueTransactionalEmails :many
-- Non-announcement inbox emails owed, oldest first, skipping unknown kinds
-- with no pre-rendered text so older replicas leave them for newer ones.
SELECT n.id, n.kind, n.params, n.title, n.body, n.link, n.created_at, n.email_attempts,
    u.email AS address, u.locale, u.username
FROM notification_inbox n
JOIN users u ON u.id = n.user_id
WHERE n.email_due AND u.email IS NOT NULL
  AND n.kind <> 'announcement'
  AND (n.title <> '' OR n.body <> '' OR n.kind = ANY(@known::text[]))
ORDER BY n.id
LIMIT @lim;

-- name: DueBulkEmails :many
-- Bulk announcement emails owed, oldest first.
SELECT n.id, n.kind, n.params, n.title, n.body, n.link, n.created_at, n.email_attempts,
    u.email AS address, u.locale, u.username
FROM notification_inbox n
JOIN users u ON u.id = n.user_id
WHERE n.email_due AND u.email IS NOT NULL
  AND n.kind = 'announcement'
  AND (n.title <> '' OR n.body <> '' OR n.kind = ANY(@known::text[]))
ORDER BY n.id
LIMIT @lim;

-- name: Emailed :exec
UPDATE notification_inbox
SET email_due = false, email_status = 'sent', emailed_at = now(), email_error = ''
WHERE id = $1 AND email_due;

-- name: EmailFailed :exec
-- An email that keeps failing is given up on.
UPDATE notification_inbox
SET email_attempts = email_attempts + 1,
    email_error = @error,
    email_due = email_attempts + 1 < @attempts::integer,
    email_status = CASE WHEN email_attempts + 1 < @attempts::integer THEN 'pending' ELSE 'failed' END
WHERE id = @id AND email_due;

-- name: GiveUpOld :execrows
-- An email that could not be sent for so long is no longer news.
UPDATE notification_inbox
SET email_due = false, email_status = 'failed', email_error = 'no longer news when it could be sent'
WHERE email_due AND created_at < now() - make_interval(secs => @max_age_s::double precision);

-- name: PruneInbox :execrows
DELETE FROM notification_inbox WHERE id IN (
    SELECT id FROM notification_inbox
    WHERE created_at < now() - make_interval(days => @days::int)
    ORDER BY id
    LIMIT @batch
);

-- name: PruneAnnouncements :execrows
DELETE FROM notification_announcements WHERE id IN (
    SELECT id FROM notification_announcements
    WHERE created_at < now() - make_interval(days => @days::int)
    ORDER BY created_at, id
    LIMIT @batch
);

-- name: EmailOwed :one
SELECT email_due FROM notification_inbox WHERE user_id = $1 AND source = $2;

-- name: Mail :exec
-- Owes an email to addresses of no account.
INSERT INTO notification_mail (kind, source, address, locale, params, link)
SELECT @kind, @source, address, @locale, @params, @link FROM unnest(@addresses::text[]) AS address
ON CONFLICT (address, source) DO NOTHING;

-- name: DueMail :many
SELECT * FROM notification_mail
WHERE kind = ANY(@known::text[])
ORDER BY id
LIMIT @lim;

-- name: Mailed :exec
DELETE FROM notification_mail WHERE id = $1;

-- name: MailFailed :exec
-- What keeps failing, or is no longer news, is given up on.
UPDATE notification_mail SET attempts = attempts + 1, error = @error WHERE id = @id;

-- name: GiveUpMail :execrows
DELETE FROM notification_mail
WHERE attempts >= @attempts::integer OR created_at < now() - make_interval(secs => @max_age_s::double precision);

-- name: HookPlatform :exec
-- Owes a notification to one of the platform's webhooks.
INSERT INTO notification_hooks_due (webhook, kind, source, locale, params, title, body, link)
VALUES (@webhook, @kind, @source, @locale, @params, @title, @body, @link)
ON CONFLICT (webhook, source) WHERE webhook IS NOT NULL DO NOTHING;

-- name: HookInbox :execrows
-- Owes what reached inboxes from a source to the webhooks of their owners
-- who did not turn it off for its kind.
INSERT INTO notification_hooks_due (user_id, kind, source, locale, params, title, body, link)
SELECT n.user_id, n.kind, n.source, u.locale, n.params, n.title, n.body, n.link
FROM notification_inbox n
JOIN users u ON u.id = n.user_id
JOIN notification_user_webhooks w ON w.user_id = n.user_id
LEFT JOIN notification_preferences p ON p.user_id = n.user_id AND p.kind = n.kind
WHERE n.source = @source AND coalesce(p.webhook, true)
ON CONFLICT (user_id, source) WHERE user_id IS NOT NULL DO NOTHING;

-- name: HookInboxUsers :execrows
-- Owes what reached a bounded batch of users from a source to their webhooks.
INSERT INTO notification_hooks_due (user_id, kind, source, locale, params, title, body, link)
SELECT n.user_id, n.kind, n.source, u.locale, n.params, n.title, n.body, n.link
FROM notification_inbox n
JOIN users u ON u.id = n.user_id
JOIN notification_user_webhooks w ON w.user_id = n.user_id
LEFT JOIN notification_preferences p ON p.user_id = n.user_id AND p.kind = n.kind
WHERE n.source = @source AND n.user_id = ANY(@users::uuid[]) AND coalesce(p.webhook, true)
ON CONFLICT (user_id, source) WHERE user_id IS NOT NULL DO NOTHING;

-- name: DueHooks :many
SELECT * FROM notification_hooks_due
WHERE due_at <= now()
  AND (title <> '' OR body <> '' OR kind = ANY(@known::text[]))
ORDER BY id
LIMIT @lim;

-- name: Hooked :exec
DELETE FROM notification_hooks_due WHERE id = $1;

-- name: HookFailed :exec
-- Tried again later, the longer the more it failed.
UPDATE notification_hooks_due
SET attempts = attempts + 1, error = @error,
    due_at = now() + least(interval '30 seconds' * power(2, attempts), interval '1 hour')
WHERE id = @id;

-- name: GiveUpHooks :execrows
DELETE FROM notification_hooks_due
WHERE attempts >= @attempts::integer OR created_at < now() - make_interval(secs => @max_age_s::double precision);

-- name: CountHooksDue :one
SELECT count(*) FROM notification_hooks_due WHERE due_at <= now();

-- name: GetUserWebhook :one
SELECT * FROM notification_user_webhooks WHERE user_id = $1;

-- name: ListUserWebhooksForReseal :many
SELECT user_id, url_sealed FROM notification_user_webhooks ORDER BY user_id;

-- name: UpdateUserWebhookSealed :execrows
UPDATE notification_user_webhooks SET url_sealed = @new_sealed
WHERE user_id = @user_id AND url_sealed IS NOT DISTINCT FROM @old_sealed;

-- name: SetUserWebhook :one
INSERT INTO notification_user_webhooks (user_id, url_sealed, host, format) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE SET url_sealed = excluded.url_sealed, host = excluded.host,
    format = excluded.format, last_at = NULL, last_error = ''
RETURNING *;

-- name: DeleteUserWebhook :execrows
DELETE FROM notification_user_webhooks WHERE user_id = $1;

-- name: UserWebhookTried :exec
UPDATE notification_user_webhooks SET last_at = now(), last_error = @error WHERE user_id = @user_id;

-- name: SentLastMinute :one
-- What a channel sent within the last minute, after forgetting what is older.
WITH forgotten AS (
    DELETE FROM notification_sends WHERE at <= now() - interval '1 minute'
)
SELECT count(*)::int FROM notification_sends s WHERE s.channel = @channel::text AND s.at > now() - interval '1 minute';

-- name: Sending :exec
-- Counts n sends of a channel as of now, before they are made: one that
-- dies half-way counted them still.
INSERT INTO notification_sends (channel) SELECT @channel::text FROM generate_series(1, @n::int) AS g (i);
