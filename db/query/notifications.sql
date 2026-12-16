-- Notifications (IMM-3436, docs/design/notifications.md section 5). A row is
-- one person's; every statement that changes one is scoped by user_id, so an
-- id that is not the caller's finds nothing. Open means not dismissed.
-- Unread means not read, not dismissed and not resolved.

-- name: InsertNotification :one
-- No rows: the person already has this dedupe_key, which is left as it is.
INSERT INTO notifications (user_id, kind, organization_id, project_id, session_id, actor_id, dedupe_key, data)
VALUES (sqlc.arg(user_id), sqlc.arg(kind), sqlc.arg(organization_id), sqlc.narg(project_id), sqlc.narg(session_id),
        sqlc.arg(actor_id), sqlc.arg(dedupe_key), sqlc.arg(data))
ON CONFLICT (user_id, dedupe_key) DO NOTHING
RETURNING *;

-- name: ListNotifications :many
-- The person's notifications across all their organizations, newest first.
-- include_dismissed false leaves out dismissed rows. The cursor is the
-- created_at and id of the last row of the previous page (both NULL for the
-- first page). Names are joined here, never stored.
SELECT n.id, n.user_id, n.kind, n.organization_id, n.project_id, n.session_id, n.actor_id, n.dedupe_key, n.data,
       n.created_at, n.read_at, n.dismissed_at, n.resolved_at, n.resolution,
       o.slug AS organization_slug, o.name AS organization_name,
       p.slug AS project_slug, p.name AS project_name,
       s.title AS session_title
FROM notifications n
JOIN organizations o ON o.id = n.organization_id
LEFT JOIN projects p ON p.id = n.project_id
LEFT JOIN sessions s ON s.id = n.session_id
WHERE n.user_id = sqlc.arg(user_id)
  AND (sqlc.arg(include_dismissed)::boolean OR n.dismissed_at IS NULL)
  AND (sqlc.narg(before_created_at)::timestamptz IS NULL
       OR (n.created_at, n.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.arg(row_limit);

-- name: CountUnreadNotifications :one
-- The badge: unread rows across every organization the person has rows in.
SELECT count(*) FROM notifications
WHERE user_id = sqlc.arg(user_id) AND read_at IS NULL AND dismissed_at IS NULL AND resolved_at IS NULL;

-- name: MarkNotificationRead :one
-- Idempotent: an already read row keeps its read_at. No rows: not the caller's.
UPDATE notifications SET read_at = COALESCE(read_at, now())
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id)
RETURNING *;

-- name: DismissNotification :one
-- Idempotent. Dismissing also reads it. No rows: not the caller's.
UPDATE notifications SET dismissed_at = COALESCE(dismissed_at, now()), read_at = COALESCE(read_at, now())
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id)
RETURNING *;

-- name: MarkAllNotificationsRead :execrows
-- Marks the caller's open unread rows read; returns how many changed.
UPDATE notifications SET read_at = now()
WHERE user_id = sqlc.arg(user_id) AND read_at IS NULL AND dismissed_at IS NULL;

-- name: ResolveNotification :execrows
-- The thing a row asked for is over for this person (acted or withdrawn). Only
-- an unresolved row of that kind in that session changes. Resolved rows are
-- kept, not deleted.
UPDATE notifications SET resolved_at = now(), resolution = sqlc.arg(resolution)
WHERE user_id = sqlc.arg(user_id) AND session_id = sqlc.arg(session_id) AND kind = sqlc.arg(kind)
  AND resolved_at IS NULL;

-- name: ExpireSessionNotifications :execrows
-- The person lost access to the session: resolve everything of theirs in it
-- as expired.
UPDATE notifications SET resolved_at = now(), resolution = 'expired'
WHERE user_id = sqlc.arg(user_id) AND session_id = sqlc.arg(session_id) AND resolved_at IS NULL;

-- name: UpsertMentionNotification :exec
-- IMM-3437: a mention of a joined or invited person. One row per session
-- while it is unread: a second mention updates that row (newest message,
-- excerpt and sender, and it sorts as new) instead of adding one. Once the
-- row is read, dismissed or resolved, the next mention adds a fresh row.
WITH upd AS (
    UPDATE notifications SET actor_id = sqlc.arg(actor_id), created_at = now(),
           data = jsonb_build_object('message_n', sqlc.arg(message_n)::int, 'excerpt', sqlc.arg(excerpt)::text)
    WHERE user_id = sqlc.arg(user_id) AND session_id = sqlc.arg(session_id) AND kind = 'session_mention'
      AND read_at IS NULL AND dismissed_at IS NULL AND resolved_at IS NULL
    RETURNING id
)
INSERT INTO notifications (user_id, kind, organization_id, project_id, session_id, actor_id, dedupe_key, data)
SELECT sqlc.arg(user_id), 'session_mention', pr.organization_id, pr.id, sqlc.arg(session_id), sqlc.arg(actor_id),
       'mention:' || sqlc.arg(session_id)::text || ':' || sqlc.arg(message_n)::int::text,
       jsonb_build_object('message_n', sqlc.arg(message_n)::int, 'excerpt', sqlc.arg(excerpt)::text)
FROM projects pr
WHERE pr.id = sqlc.arg(project_id)::uuid AND NOT EXISTS (SELECT 1 FROM upd)
ON CONFLICT (user_id, dedupe_key) DO NOTHING;

-- Retention (IMM-3440, docs/design/notifications.md section 5). The hourly
-- sweep runs each rule in batches: every statement deletes at most row_limit
-- rows and returns the user of each one, so the sweep wakes the owners. A rule
-- whose retention is 0 is not run. Each statement is one DELETE by id, so
-- several replicas may run the sweep at once: a row another one deleted first
-- simply is not matched.

-- name: DeleteClosedNotifications :many
-- Rule 1: dismissed or resolved more than closed_retention_seconds ago.
DELETE FROM notifications
WHERE id IN (
    SELECT id FROM notifications
    WHERE dismissed_at < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8)
       OR resolved_at < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8)
    ORDER BY created_at, id
    LIMIT sqlc.arg(row_limit)
)
RETURNING user_id;

-- name: DeleteUnresolvedReadNotifications :many
-- Rule 2: unresolved (a dismissed row counts when it was not resolved) and
-- read more than read_retention_seconds ago.
DELETE FROM notifications
WHERE id IN (
    SELECT id FROM notifications
    WHERE resolved_at IS NULL
      AND read_at < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8)
    ORDER BY read_at, id
    LIMIT sqlc.arg(row_limit)
)
RETURNING user_id;

-- name: DeleteAgedNotifications :many
-- Rule 3: created more than created_retention_seconds ago, whatever else.
DELETE FROM notifications
WHERE id IN (
    SELECT id FROM notifications
    WHERE created_at < now() - make_interval(secs => sqlc.arg(retention_seconds)::float8)
    ORDER BY created_at, id
    LIMIT sqlc.arg(row_limit)
)
RETURNING user_id;

-- name: DeleteOverCapNotifications :many
-- Rule 4: at most row_cap rows per person. Of a person's rows over the cap,
-- the first to go are the read ones, oldest first; unread rows go only once
-- no read row is left. Each batch re-counts, so the rows kept are always the
-- row_cap rows the rule ranks last.
DELETE FROM notifications
WHERE id IN (
    SELECT ranked.id
    FROM (
        SELECT id,
               count(*) OVER (PARTITION BY user_id) AS total,
               row_number() OVER (PARTITION BY user_id ORDER BY read_at IS NULL, created_at, id) AS evict_rank
        FROM notifications
    ) ranked
    WHERE ranked.evict_rank <= ranked.total - sqlc.arg(row_cap)::bigint
    LIMIT sqlc.arg(row_limit)
)
RETURNING user_id;
