-- name: GetSessionProgress :one
-- IMM-3204: a session's progress gauge. No row: none is set.
SELECT session_id, title, done, total, percent, updated_at
FROM session_progress WHERE session_id = sqlc.arg(session_id);

-- name: SetSessionProgress :one
-- The agent sets or replaces the gauge. done and total, or percent, are given.
INSERT INTO session_progress (session_id, title, done, total, percent)
VALUES (sqlc.arg(session_id), sqlc.arg(title), sqlc.narg(done), sqlc.narg(total), sqlc.narg(percent))
ON CONFLICT (session_id) DO UPDATE
    SET title = EXCLUDED.title, done = EXCLUDED.done, total = EXCLUDED.total,
        percent = EXCLUDED.percent, updated_at = now()
RETURNING session_id, title, done, total, percent, updated_at;

-- name: ClearSessionProgress :execrows
-- The agent clears the gauge. Zero rows: none was set.
DELETE FROM session_progress WHERE session_id = sqlc.arg(session_id);
