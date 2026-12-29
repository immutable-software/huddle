-- name: ListSessionTranscriptPurges :many
-- The sessions of the project deleted since their transcripts were last
-- purged (IMM-3675), oldest first, at most row_limit. The rows stay until
-- DeleteExpiredSessionTranscriptPurges: a launch that fails after reading them
-- finds them again on the next one.
SELECT session_id, deleted_at
FROM session_transcript_purges
WHERE project_id = sqlc.arg(project_id)
ORDER BY deleted_at, session_id
LIMIT sqlc.arg(row_limit);

-- name: DeleteExpiredSessionTranscriptPurges :execrows
-- Forgets the project's purges made before the cutoff (IMM-3675): a launch
-- has sent each one for the grace, so the harness has had its chance.
DELETE FROM session_transcript_purges
WHERE project_id = sqlc.arg(project_id)
  AND deleted_at < sqlc.arg(cutoff)::timestamptz;

-- name: ListIdleSessionsToPrune :many
-- The project's sessions, other than exclude_id, that have not been written
-- since updated_before and are not in flight (IMM-3675), oldest first, at most
-- row_limit. A launch asks its harness to remove their transcripts; a session
-- resumed since has a newer updated_at and is left out.
SELECT id
FROM sessions
WHERE project_id = sqlc.arg(project_id)
  AND id <> sqlc.arg(exclude_id)
  AND status IN ('idle', 'stopped', 'failed', 'interrupted')
  AND updated_at < sqlc.arg(updated_before)::timestamptz
ORDER BY updated_at, id
LIMIT sqlc.arg(row_limit);
