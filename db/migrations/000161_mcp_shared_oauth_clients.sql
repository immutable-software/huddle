-- +goose Up

-- IMM-3671: install-level shared OAuth clients for MCP servers. The global
-- Admin registers a client once (for example Google's, for the Gmail MCP
-- server) and every user's own server at that url signs in through it, so no
-- user ever sees or types the client id or secret.
--
-- The secret is sealed with secretbox under HUDDLE_CREDENTIALS_KEY, bound to
-- the client's id; no route reads it back. A user's connection keeps only a
-- reference (project_mcp_oauth.shared_client_id) and that user's own tokens:
-- the client id and secret are read from here at each use, never copied.
CREATE TABLE mcp_shared_oauth_clients (
    id uuid NOT NULL,
    name text NOT NULL,
    server_url text NOT NULL,
    issuer text DEFAULT ''::text NOT NULL,
    client_id text NOT NULL,
    client_secret_ciphertext bytea,
    scope text DEFAULT ''::text NOT NULL,
    created_by text NOT NULL,
    updated_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT mcp_shared_oauth_clients_pkey PRIMARY KEY (id),
    CONSTRAINT mcp_shared_oauth_clients_name_key UNIQUE (name),
    CONSTRAINT mcp_shared_oauth_clients_server_url_key UNIQUE (server_url),
    CONSTRAINT mcp_shared_oauth_clients_name_check CHECK ((name <> ''::text)),
    CONSTRAINT mcp_shared_oauth_clients_client_id_check CHECK ((client_id <> ''::text))
);

-- Deleting a shared client deletes every connection made through it (the
-- tokens were issued to that client), so none is left pointing at nothing.
ALTER TABLE project_mcp_oauth ADD COLUMN shared_client_id uuid;
ALTER TABLE project_mcp_oauth ADD CONSTRAINT project_mcp_oauth_shared_client_fkey
    FOREIGN KEY (shared_client_id) REFERENCES mcp_shared_oauth_clients(id) ON DELETE CASCADE;
CREATE INDEX project_mcp_oauth_shared_client_idx ON project_mcp_oauth (shared_client_id) WHERE shared_client_id IS NOT NULL;

ALTER TABLE project_mcp_oauth DROP CONSTRAINT project_mcp_oauth_registration_kind_check;
ALTER TABLE project_mcp_oauth ADD CONSTRAINT project_mcp_oauth_registration_kind_check
    CHECK (((registration_kind IS NULL) OR (registration_kind = ANY (ARRAY['dynamic'::text, 'manual'::text, 'shared'::text]))));

-- +goose Down

DELETE FROM project_mcp_oauth WHERE shared_client_id IS NOT NULL OR registration_kind = 'shared';
ALTER TABLE project_mcp_oauth DROP CONSTRAINT project_mcp_oauth_registration_kind_check;
ALTER TABLE project_mcp_oauth ADD CONSTRAINT project_mcp_oauth_registration_kind_check
    CHECK (((registration_kind IS NULL) OR (registration_kind = ANY (ARRAY['dynamic'::text, 'manual'::text]))));
DROP INDEX project_mcp_oauth_shared_client_idx;
ALTER TABLE project_mcp_oauth DROP CONSTRAINT project_mcp_oauth_shared_client_fkey;
ALTER TABLE project_mcp_oauth DROP COLUMN shared_client_id;
DROP TABLE mcp_shared_oauth_clients;
