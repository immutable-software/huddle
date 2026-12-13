-- IMM-3326: Hide (one person's) and Archive (everyone's) on sessions and
-- workflow runs (migration 000135). A hide names the user in every query; an
-- archive is a project owner's decision and is the same for everyone.

-- name: HideSession :exec
-- Hides a session for a person. Hiding twice changes nothing.
INSERT INTO session_hidden (user_id, session_id)
VALUES (sqlc.arg(user_id), sqlc.arg(session_id))
ON CONFLICT (user_id, session_id) DO NOTHING;

-- name: UnhideSession :exec
-- Brings the session back for the person. Not hidden is not an error.
DELETE FROM session_hidden
WHERE user_id = sqlc.arg(user_id) AND session_id = sqlc.arg(session_id);

-- name: ListHiddenSessionIDs :many
-- Which of ids the person hid, for one page of a listing.
SELECT session_id FROM session_hidden
WHERE user_id = sqlc.arg(user_id) AND session_id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ArchiveSession :exec
-- Archives a session for everyone. Archiving twice keeps the first archive.
INSERT INTO session_archives (session_id, archived_by)
VALUES (sqlc.arg(session_id), sqlc.arg(archived_by))
ON CONFLICT (session_id) DO NOTHING;

-- name: UnarchiveSession :exec
-- Not archived is not an error.
DELETE FROM session_archives WHERE session_id = sqlc.arg(session_id);

-- name: ListArchivedSessionIDs :many
-- Which of ids are archived, for one page of a listing.
SELECT session_id FROM session_archives
WHERE session_id = ANY (sqlc.arg(ids)::uuid[]);

-- name: HideWorkflowRun :exec
-- Hides a run for a person. Hiding twice changes nothing.
INSERT INTO workflow_run_hidden (user_id, workflow_run_id)
VALUES (sqlc.arg(user_id), sqlc.arg(workflow_run_id))
ON CONFLICT (user_id, workflow_run_id) DO NOTHING;

-- name: UnhideWorkflowRun :exec
-- Brings the run back for the person. Not hidden is not an error.
DELETE FROM workflow_run_hidden
WHERE user_id = sqlc.arg(user_id) AND workflow_run_id = sqlc.arg(workflow_run_id);

-- name: ListHiddenWorkflowRunIDs :many
-- Which of ids the person hid, for one page of a listing.
SELECT workflow_run_id FROM workflow_run_hidden
WHERE user_id = sqlc.arg(user_id) AND workflow_run_id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ArchiveWorkflowRun :exec
-- Archives a run of the project for everyone. Archiving twice keeps the first
-- archive. Nothing about the run's status changes: a running run keeps running.
UPDATE workflow_runs
SET archived_at = COALESCE(archived_at, now()), archived_by = COALESCE(archived_by, sqlc.arg(archived_by)::text)
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id);

-- name: UnarchiveWorkflowRun :exec
UPDATE workflow_runs SET archived_at = NULL, archived_by = NULL
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id);
