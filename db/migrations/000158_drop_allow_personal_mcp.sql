-- +goose Up

-- IMM-3637: the allow_personal_mcp switches of organizations and projects
-- (000053, IMM-2749) are removed. A person's personal MCP servers always attach
-- to that person's own sessions, so nothing stores the switches any more: the
-- two side tables have no reader or writer left.
DROP TABLE project_mcp_settings;
DROP TABLE organization_mcp_settings;

-- +goose Down

-- The tables as 000053 made them, so the schema is what it was before this
-- migration. The rows are gone; a switch is a default again.
CREATE TABLE organization_mcp_settings (
    organization_id uuid PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    allow_personal_mcp boolean NOT NULL,
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT organization_mcp_settings_updated_by_check CHECK (updated_by <> '')
);

CREATE TABLE project_mcp_settings (
    project_id uuid PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    allow_personal_mcp boolean NOT NULL,
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT project_mcp_settings_updated_by_check CHECK (updated_by <> '')
);
