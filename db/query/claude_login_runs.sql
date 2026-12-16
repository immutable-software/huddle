-- IMM-3464: the Claude sign-in single flight (docs/design/multiple-replicas.md, P14).
-- State only: nothing a login prints or receives is stored.

-- name: ClaimClaudeLoginRun :one
-- Takes the single flight of a subscription for one replica. It succeeds (a
-- row comes back) when no row exists, when the row's owner has no heartbeat
-- younger than 30 seconds (a dead owner's login is gone), or when the row is
-- this replica's own (the caller already checked its in-memory runs). No row
-- back: another live replica runs it.
INSERT INTO claude_login_runs (subscription_id, owner_boot_id, action)
VALUES (sqlc.arg(subscription_id), sqlc.arg(owner_boot_id), sqlc.arg(action))
ON CONFLICT (subscription_id) DO UPDATE
SET owner_boot_id = EXCLUDED.owner_boot_id, action = EXCLUDED.action, started_at = now()
WHERE claude_login_runs.owner_boot_id = EXCLUDED.owner_boot_id
   OR NOT EXISTS (
        SELECT 1 FROM api_replicas r
        WHERE r.boot_id = claude_login_runs.owner_boot_id AND r.heartbeat_at > now() - interval '30 seconds'
   )
RETURNING subscription_id, owner_boot_id, action, started_at;

-- name: GetClaudeLoginRun :one
SELECT subscription_id, owner_boot_id, action, started_at
FROM claude_login_runs
WHERE subscription_id = sqlc.arg(subscription_id);

-- name: ReleaseClaudeLoginRun :exec
-- The owner ends its run. Fenced on the owner, so a late release cannot drop
-- a row another replica took over.
DELETE FROM claude_login_runs
WHERE subscription_id = sqlc.arg(subscription_id) AND owner_boot_id = sqlc.arg(owner_boot_id);

-- name: DeleteDeadClaudeLoginRun :execrows
-- Clears a row whose owner has no live heartbeat. 0 rows: the owner is alive
-- (or the row is gone).
DELETE FROM claude_login_runs c
WHERE c.subscription_id = sqlc.arg(subscription_id)
  AND NOT EXISTS (
        SELECT 1 FROM api_replicas r
        WHERE r.boot_id = c.owner_boot_id AND r.heartbeat_at > now() - interval '30 seconds'
  );
