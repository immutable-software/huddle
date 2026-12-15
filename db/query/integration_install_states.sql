-- name: CreateIntegrationInstallState :exec
-- Stores the hash of a freshly issued install state (IMM-2981). purpose is
-- install or link (IMM-3417); the callback branches on it.
INSERT INTO integration_install_states (state_hash, organization_id, user_id, kind, expires_at, purpose)
VALUES (sqlc.arg(state_hash), sqlc.arg(organization_id), sqlc.arg(user_id), sqlc.arg(kind), sqlc.arg(expires_at), sqlc.arg(purpose));

-- name: ConsumeIntegrationInstallState :one
-- Takes a state exactly once: not used, not expired, issued to this user for
-- this kind. No rows means forged, expired, replayed or someone else's, and
-- the caller cannot tell which. A row of another user is left alone.
UPDATE integration_install_states
SET used_at = sqlc.arg(now)
WHERE state_hash = sqlc.arg(state_hash) AND user_id = sqlc.arg(user_id) AND kind = sqlc.arg(kind)
  AND used_at IS NULL AND expires_at > sqlc.arg(now)
RETURNING organization_id, purpose;

-- name: SetIntegrationInstallCandidates :execrows
-- Stores the installations a link may choose from on its consumed state row
-- (IMM-3417), until candidates_expires_at. Never a token.
UPDATE integration_install_states
SET candidates = sqlc.arg(candidates)::jsonb, candidates_expires_at = sqlc.arg(candidates_expires_at)
WHERE state_hash = sqlc.arg(state_hash) AND purpose = 'link' AND used_at IS NOT NULL;

-- name: GetIntegrationInstallCandidates :one
-- The newest unexpired candidates of a link this user started in this
-- organization (IMM-3417). No rows when there are none.
SELECT state_hash, candidates, candidates_expires_at FROM integration_install_states
WHERE organization_id = sqlc.arg(organization_id) AND user_id = sqlc.arg(user_id) AND kind = sqlc.arg(kind)
  AND purpose = 'link' AND candidates IS NOT NULL AND candidates_expires_at > sqlc.arg(now)
ORDER BY candidates_expires_at DESC
LIMIT 1;

-- name: ClearIntegrationInstallCandidates :execrows
-- Drops a link's candidates once one of them is bound, so a choice works once.
UPDATE integration_install_states
SET candidates = NULL, candidates_expires_at = NULL
WHERE state_hash = sqlc.arg(state_hash) AND candidates IS NOT NULL;

-- name: DeleteExpiredIntegrationInstallStates :execrows
-- Drops states that expired before the cutoff, used or not.
DELETE FROM integration_install_states WHERE expires_at < sqlc.arg(cutoff);
