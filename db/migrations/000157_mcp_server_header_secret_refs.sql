-- +goose Up

-- IMM-3624: custom request headers on project, organization and install MCP
-- servers, and the end of the one-header auth_kind header.
--
-- A project server's secret header names one of the secrets its sessions
-- receive (the project's own, or its organization's: the project's wins a
-- name, IMM-3598) rather than holding a sealed value: secret_name. So a
-- header's value is now exactly one of plain_value, value_ciphertext and
-- secret_name. The API writes secret_name on project servers only; the MCP
-- proxy resolves it only for a project server, so a shared server never sends
-- one project's secret.
ALTER TABLE mcp_server_headers ADD COLUMN secret_name text;
ALTER TABLE mcp_server_headers DROP CONSTRAINT mcp_server_headers_value_check;
ALTER TABLE mcp_server_headers ADD CONSTRAINT mcp_server_headers_value_check
    CHECK ((num_nonnulls(plain_value, value_ciphertext, secret_name) = 1));
ALTER TABLE mcp_server_headers ADD CONSTRAINT mcp_server_headers_secret_name_check
    CHECK ((secret_name <> ''::text));

-- A project server with auth_kind header becomes auth_kind none with one
-- secret header: the same header name, naming the same secret. It sends the
-- same request as before. (No project server has custom headers yet, so the
-- position is 0; the guard keeps the insert safe if one does.)
INSERT INTO mcp_server_headers (server_id, position, name, secret_name, updated_by)
SELECT s.id,
    COALESCE((SELECT max(h.position) + 1 FROM mcp_server_headers h WHERE h.server_id = s.id), 0),
    s.header_name, s.header_secret_name, s.updated_by
FROM project_mcp_servers s
WHERE s.auth_kind = 'header' AND s.project_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM mcp_server_headers h WHERE h.server_id = s.id AND lower(h.name) = lower(s.header_name))
  AND (SELECT count(*) FROM mcp_server_headers h WHERE h.server_id = s.id) < 10;

UPDATE project_mcp_servers SET auth_kind = 'none', header_name = NULL, header_secret_name = NULL
WHERE auth_kind = 'header' AND project_id IS NOT NULL
  AND EXISTS (SELECT 1 FROM mcp_server_headers h WHERE h.server_id = project_mcp_servers.id
      AND h.secret_name = project_mcp_servers.header_secret_name AND lower(h.name) = lower(project_mcp_servers.header_name));

-- An organization or install header server's credential is sealed under
-- additional data that names the server only; a header row's is bound to
-- the server and the header's name. SQL cannot re-seal, so the server moves
-- those at start (server.MigrateMCPTierHeaders), opening each with the old
-- binding and sealing it with the new one; until then the proxy still sends
-- them as before.

-- +goose Down

-- A project server's first secret-reference header becomes its auth_kind
-- header again; the rest of the references are dropped with the column.
WITH firsts AS (
    SELECT DISTINCT ON (h.server_id) h.server_id, h.name, h.secret_name
    FROM mcp_server_headers h
    JOIN project_mcp_servers s ON s.id = h.server_id
    WHERE h.secret_name IS NOT NULL AND s.project_id IS NOT NULL AND s.auth_kind = 'none'
    ORDER BY h.server_id, h.position
)
UPDATE project_mcp_servers s SET auth_kind = 'header', header_name = f.name, header_secret_name = f.secret_name
FROM firsts f WHERE s.id = f.server_id;
DELETE FROM mcp_server_headers WHERE secret_name IS NOT NULL;
ALTER TABLE mcp_server_headers DROP CONSTRAINT mcp_server_headers_secret_name_check;
ALTER TABLE mcp_server_headers DROP CONSTRAINT mcp_server_headers_value_check;
ALTER TABLE mcp_server_headers DROP COLUMN secret_name;
ALTER TABLE mcp_server_headers ADD CONSTRAINT mcp_server_headers_value_check
    CHECK (((plain_value IS NULL) <> (value_ciphertext IS NULL)));
