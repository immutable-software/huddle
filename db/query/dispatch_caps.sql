-- IMM-3462: sub-agent caps and the project-delete mark in the database
-- (docs/design/multiple-replicas.md, plan row P12, findings A12 and A13).

-- name: LockDispatchProject :exec
-- Serializes the child creates of one project across replicas: the caller
-- holds it (a transaction-scoped advisory lock) from the count to the insert.
SELECT pg_advisory_xact_lock(hashtextextended('dispatch:' || sqlc.arg(project_id)::text, 0));

-- name: CountDispatchChildren :one
-- The numbers the dispatch caps are checked against, for one more child of a
-- parent: the parent's depth, its live children, and the live children of the
-- whole project. A child is live when it is running or queued and its owner is
-- a replica with a heartbeat younger than 30 seconds; a dead replica's
-- children no longer count. No rows: the parent is not in the project.
SELECT par.depth::int AS depth,
       (SELECT count(*) FROM sessions c
        WHERE c.parent_session_id = par.id
          AND c.status IN ('running', 'queued')
          AND c.owner_boot_id IN (SELECT r.boot_id FROM api_replicas r WHERE r.heartbeat_at > now() - interval '30 seconds'))::int AS fan_out,
       (SELECT count(*) FROM sessions c
        WHERE c.project_id = par.project_id
          AND c.parent_session_id IS NOT NULL
          AND c.status IN ('running', 'queued')
          AND c.owner_boot_id IN (SELECT r.boot_id FROM api_replicas r WHERE r.heartbeat_at > now() - interval '30 seconds'))::int AS in_project
FROM sessions par
WHERE par.id = sqlc.arg(parent_id) AND par.project_id = sqlc.arg(project_id);

-- name: MarkProjectDeleting :execrows
-- Sets the project's delete mark (kept when already set, so its age is the
-- first delete's). 0 rows: the project is gone.
UPDATE projects SET deleting_at = COALESCE(deleting_at, now()) WHERE id = sqlc.arg(id);

-- name: ClearProjectDeleting :exec
-- Ends the mark of a delete that failed.
UPDATE projects SET deleting_at = NULL WHERE id = sqlc.arg(id);

-- name: ProjectDeleting :one
-- Whether a launch in the project must be refused: its mark is set (and not
-- older than 15 minutes), or the project no longer exists.
SELECT NOT EXISTS (
    SELECT 1 FROM projects
    WHERE id = sqlc.arg(id) AND (deleting_at IS NULL OR deleting_at < now() - interval '15 minutes')
);
