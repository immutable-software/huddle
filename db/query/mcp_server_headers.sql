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
INSERT INTO mcp_server_headers (server_id, position, name, plain_value, value_ciphertext, updated_by, updated_at)
VALUES (sqlc.arg(server_id), sqlc.arg(position), sqlc.arg(name), sqlc.narg(plain_value), sqlc.narg(value_ciphertext),
    sqlc.arg(updated_by), sqlc.arg(updated_at));
