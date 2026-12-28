-- +goose Up

-- IMM-3623: custom request headers on an MCP server, sent on every call
-- besides whatever its auth_kind sends (an x-litellm-api-key for a LiteLLM
-- gateway, a tenant id). Zero to ten rows per server, in the order given.
--
-- A header's value is either plain (plain_value: shown and editable, for a
-- value that is no secret) or sealed (value_ciphertext: sealed with
-- secretbox under HUDDLE_CREDENTIALS_KEY, bound as additional data to the
-- server's id and the header's name, so a ciphertext moved to another server
-- or header does not open). A sealed value is written through the server's
-- own routes and never returned by one; only the MCP proxy opens it, per
-- call, so a pod never holds it. The rows go with the server (the foreign
-- key cascades), and the API drops the sealed ones when the server moves to
-- another url (a credential is never sent to an address its owner did not
-- register it for).
--
-- The table is the same for every tier; the personal tier writes it first.
-- Names are unique per server ignoring case, as HTTP header names are.
CREATE TABLE mcp_server_headers (
    server_id uuid NOT NULL,
    position smallint NOT NULL,
    name text NOT NULL,
    plain_value text,
    value_ciphertext bytea,
    updated_by text NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT mcp_server_headers_pkey PRIMARY KEY (server_id, position),
    CONSTRAINT mcp_server_headers_server_fkey FOREIGN KEY (server_id) REFERENCES project_mcp_servers(id) ON DELETE CASCADE,
    CONSTRAINT mcp_server_headers_position_check CHECK ((position >= 0 AND position < 10)),
    CONSTRAINT mcp_server_headers_name_check CHECK ((name ~ '^[!#$%&''*+.^_`|~0-9A-Za-z-]{1,64}$')),
    CONSTRAINT mcp_server_headers_value_check CHECK (((plain_value IS NULL) <> (value_ciphertext IS NULL))),
    CONSTRAINT mcp_server_headers_updated_by_check CHECK ((updated_by <> ''::text))
);

CREATE UNIQUE INDEX mcp_server_headers_name_key ON mcp_server_headers (server_id, lower(name));

-- +goose Down

DROP TABLE mcp_server_headers;
