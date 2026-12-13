-- IMM-3299: per-person pins on sessions and workflow runs (migration 000132).
-- A pin is the caller's own; every query names the user.

-- name: PinSession :exec
-- Pins a session for a person. Pinning twice changes nothing.
INSERT INTO session_pins (user_id, session_id)
VALUES (sqlc.arg(user_id), sqlc.arg(session_id))
ON CONFLICT (user_id, session_id) DO NOTHING;

-- name: UnpinSession :exec
-- Removes the person's pin. No pin is not an error.
DELETE FROM session_pins
WHERE user_id = sqlc.arg(user_id) AND session_id = sqlc.arg(session_id);

-- name: ListPinnedSessionIDs :many
-- Which of ids the person pinned, for one page of a listing.
SELECT session_id FROM session_pins
WHERE user_id = sqlc.arg(user_id) AND session_id = ANY (sqlc.arg(ids)::uuid[]);

-- name: PinWorkflowRun :exec
-- Pins a run for a person. Pinning twice changes nothing.
INSERT INTO workflow_run_pins (user_id, workflow_run_id)
VALUES (sqlc.arg(user_id), sqlc.arg(workflow_run_id))
ON CONFLICT (user_id, workflow_run_id) DO NOTHING;

-- name: UnpinWorkflowRun :exec
-- Removes the person's pin. No pin is not an error.
DELETE FROM workflow_run_pins
WHERE user_id = sqlc.arg(user_id) AND workflow_run_id = sqlc.arg(workflow_run_id);

-- name: ListPinnedWorkflowRunIDs :many
-- Which of ids the person pinned, for one page of a listing.
SELECT workflow_run_id FROM workflow_run_pins
WHERE user_id = sqlc.arg(user_id) AND workflow_run_id = ANY (sqlc.arg(ids)::uuid[]);
