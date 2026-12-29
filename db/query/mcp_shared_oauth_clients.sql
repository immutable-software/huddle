-- The install's shared OAuth clients for MCP servers (IMM-3671). Only the
-- OAuth store opens a secret; the routes read client_secret_ciphertext only
-- to say whether one is set.

-- name: ListMCPSharedOAuthClients :many
SELECT * FROM mcp_shared_oauth_clients ORDER BY name;

-- name: GetMCPSharedOAuthClient :one
SELECT * FROM mcp_shared_oauth_clients WHERE id = sqlc.arg(id);

-- name: InsertMCPSharedOAuthClient :one
INSERT INTO mcp_shared_oauth_clients (id, name, server_url, issuer, client_id, client_secret_ciphertext, scope, created_by, updated_by)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(server_url), sqlc.arg(issuer), sqlc.arg(client_id),
    sqlc.narg(client_secret_ciphertext), sqlc.arg(scope), sqlc.arg(created_by), sqlc.arg(created_by))
RETURNING *;

-- name: UpdateMCPSharedOAuthClient :one
-- Every field is written as given; the caller passes the stored secret back
-- when the request did not carry a new one.
UPDATE mcp_shared_oauth_clients SET name = sqlc.arg(name), server_url = sqlc.arg(server_url), issuer = sqlc.arg(issuer),
    client_id = sqlc.arg(client_id), client_secret_ciphertext = sqlc.narg(client_secret_ciphertext), scope = sqlc.arg(scope),
    updated_by = sqlc.arg(updated_by), updated_at = now()
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: LockMCPSharedOAuthClient :one
SELECT * FROM mcp_shared_oauth_clients WHERE id = sqlc.arg(id) FOR UPDATE;

-- name: DeleteMCPSharedOAuthClient :execrows
-- The connections made through it go with it (ON DELETE CASCADE).
DELETE FROM mcp_shared_oauth_clients WHERE id = sqlc.arg(id);

-- name: SignOutMCPSharedOAuthClientServers :execrows
-- Every server connected through the client needs a new sign-in: status
-- needs_auth with the fixed detail text the caller gives.
UPDATE project_mcp_servers SET status = 'needs_auth', status_detail = sqlc.arg(status_detail), updated_at = now()
WHERE id IN (SELECT o.server_id FROM project_mcp_oauth o WHERE o.shared_client_id = sqlc.arg(shared_client_id));

-- name: DeleteMCPSharedOAuthClientConnections :execrows
-- Drops every connection made through the client (registration, discovery and
-- tokens), so the next Connect sets the server up again.
DELETE FROM project_mcp_oauth WHERE shared_client_id = sqlc.arg(shared_client_id);
