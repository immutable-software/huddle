-- Custom request headers of an MCP server (IMM-3623, migration 000156). A
-- sealed value (value_ciphertext) is read only by the MCP proxy and by a
-- write that keeps it; the API's reads turn a row into its name, whether it
-- is secret and, for a plain one, its value.

-- name: ListMCPServerHeaders :many
SELECT * FROM mcp_server_headers
WHERE server_id = sqlc.arg(server_id)
ORDER BY position;

-- name: ListPersonalMCPServerHeaders :many
-- Every header of the owner's servers, for the owner's list.
SELECT h.* FROM mcp_server_headers h
JOIN project_mcp_servers s ON s.id = h.server_id
WHERE s.owner_user_id = sqlc.arg(owner_user_id)
ORDER BY h.server_id, h.position;

-- name: DeleteMCPServerHeaders :exec
DELETE FROM mcp_server_headers WHERE server_id = sqlc.arg(server_id);

-- name: InsertMCPServerHeader :exec
INSERT INTO mcp_server_headers (server_id, position, name, plain_value, value_ciphertext, secret_name, updated_by)
VALUES (sqlc.arg(server_id), sqlc.arg(position), sqlc.arg(name), sqlc.narg(plain_value), sqlc.narg(value_ciphertext), sqlc.narg(secret_name),
    sqlc.arg(updated_by));

-- name: ListProjectMCPServerHeaders :many
-- Every header of the project's own servers, for the project's list (IMM-3624).
-- An inherited server's headers are its tier's, shown on that tier's list.
SELECT h.* FROM mcp_server_headers h
JOIN project_mcp_servers s ON s.id = h.server_id
WHERE s.project_id = sqlc.arg(project_id)
ORDER BY h.server_id, h.position;

-- name: ListMCPServerHeadersInRealm :many
-- Every header of an organization's or the install's servers, for that
-- tier's list (IMM-3624). The realm is ListMCPServersInRealm's.
SELECT h.* FROM mcp_server_headers h
JOIN project_mcp_servers s ON s.id = h.server_id
WHERE s.project_id IS NOT DISTINCT FROM sqlc.narg(project_id)
  AND s.organization_id IS NOT DISTINCT FROM sqlc.narg(organization_id)
  AND s.owner_user_id IS NULL
ORDER BY h.server_id, h.position;

-- name: HasMergedSecretNamed :one
-- Whether a session of the project receives a secret of this name: the
-- project's own, or its organization's (IMM-3598). A header naming one is
-- checked with this when it is set.
SELECT (EXISTS (SELECT 1 FROM project_secrets ps WHERE ps.project_id = sqlc.arg(project_id) AND ps.name = sqlc.arg(name))
    OR EXISTS (SELECT 1 FROM organization_secrets os JOIN projects p ON p.organization_id = os.organization_id
        WHERE p.id = sqlc.arg(project_id) AND os.name = sqlc.arg(name)))::boolean AS found;

-- name: ListLegacyTierHeaderServers :many
-- The organization and install servers still on auth_kind header, with
-- their sealed credential, locked for MigrateMCPTierHeaders (IMM-3624).
SELECT s.id, s.header_name, s.updated_by, hs.value_ciphertext
FROM project_mcp_servers s
JOIN mcp_server_header_secrets hs ON hs.server_id = s.id
WHERE s.auth_kind = 'header' AND s.project_id IS NULL AND s.owner_user_id IS NULL
ORDER BY s.id
FOR UPDATE OF s;

-- name: ClearLegacyMCPHeaderAuth :execrows
-- Turns a migrated header server into auth_kind none (IMM-3624).
UPDATE project_mcp_servers SET auth_kind = 'none', header_name = NULL, header_secret_name = NULL
WHERE id = sqlc.arg(id) AND auth_kind = 'header';
