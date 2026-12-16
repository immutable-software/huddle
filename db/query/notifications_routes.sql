-- Notifications routes (IMM-3438, docs/notifications.md). The same rows as
-- notifications.sql, limited to what the person still reads: a row of a
-- project they can no longer read sessions in is hidden, not deleted, and
-- returns if access returns. The readable set is the one ListActivity and
-- ListSessionInvitations use (all_projects, or the organization or project
-- ids). A row without a project (organization-level) follows its organization.

-- name: ListReadableNotifications :many
-- The person's readable notifications across all their organizations, newest
-- first. include_dismissed false leaves out dismissed rows. before_created_at
-- is NULL for the first page, else rows created strictly before it. Names are
-- joined here, never stored.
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
  AND (sqlc.arg(all_projects)::bool
       OR n.organization_id = ANY (sqlc.arg(readable_organization_ids)::uuid[])
       OR n.project_id = ANY (sqlc.arg(readable_project_ids)::uuid[]))
  AND (sqlc.arg(include_dismissed)::boolean OR n.dismissed_at IS NULL)
  AND (sqlc.narg(before_created_at)::timestamptz IS NULL OR n.created_at < sqlc.narg(before_created_at)::timestamptz)
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.arg(row_limit);

-- name: GetReadableNotification :one
-- One of the person's readable notifications. No rows: not theirs, or in a
-- project they no longer read.
SELECT n.id, n.user_id, n.kind, n.organization_id, n.project_id, n.session_id, n.actor_id, n.dedupe_key, n.data,
       n.created_at, n.read_at, n.dismissed_at, n.resolved_at, n.resolution,
       o.slug AS organization_slug, o.name AS organization_name,
       p.slug AS project_slug, p.name AS project_name,
       s.title AS session_title
FROM notifications n
JOIN organizations o ON o.id = n.organization_id
LEFT JOIN projects p ON p.id = n.project_id
LEFT JOIN sessions s ON s.id = n.session_id
WHERE n.id = sqlc.arg(id) AND n.user_id = sqlc.arg(user_id)
  AND (sqlc.arg(all_projects)::bool
       OR n.organization_id = ANY (sqlc.arg(readable_organization_ids)::uuid[])
       OR n.project_id = ANY (sqlc.arg(readable_project_ids)::uuid[]));

-- name: CountReadableUnreadNotifications :many
-- The badge: unread rows (not read, dismissed or resolved) of each
-- organization the person has readable rows in. The total is the sum.
SELECT n.organization_id, count(*)::bigint AS unread
FROM notifications n
WHERE n.user_id = sqlc.arg(user_id)
  AND n.read_at IS NULL AND n.dismissed_at IS NULL AND n.resolved_at IS NULL
  AND (sqlc.arg(all_projects)::bool
       OR n.organization_id = ANY (sqlc.arg(readable_organization_ids)::uuid[])
       OR n.project_id = ANY (sqlc.arg(readable_project_ids)::uuid[]))
GROUP BY n.organization_id
ORDER BY n.organization_id;

-- name: MarkReadableNotificationsRead :execrows
-- Mark all read: the caller's open unread readable rows; returns how many
-- changed. A hidden row is not touched.
UPDATE notifications n SET read_at = now()
WHERE n.user_id = sqlc.arg(user_id) AND n.read_at IS NULL AND n.dismissed_at IS NULL
  AND (sqlc.arg(all_projects)::bool
       OR n.organization_id = ANY (sqlc.arg(readable_organization_ids)::uuid[])
       OR n.project_id = ANY (sqlc.arg(readable_project_ids)::uuid[]));
