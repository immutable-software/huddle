-- +goose Up

-- IMM-3572 (epic IMM-3571): an organization's secrets, which every project
-- of the organization will receive at launch (IMM-3573). Same shape and
-- sealing as project_secrets: the value is sealed with secretbox under
-- HUDDLE_CREDENTIALS_KEY, bound as additional data to the row's id, the
-- organization and the name (orgSecretAAD, versioned), and no route reads
-- value_ciphertext back. Same name rule as project_secrets; the count cap
-- is the API's (maxOrganizationSecrets).
CREATE TABLE organization_secrets (
    id uuid NOT NULL,
    organization_id uuid NOT NULL,
    name text NOT NULL,
    value_ciphertext bytea NOT NULL,
    created_by text NOT NULL,
    updated_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT organization_secrets_pkey PRIMARY KEY (id),
    CONSTRAINT organization_secrets_organization_fkey FOREIGN KEY (organization_id) REFERENCES organizations(id) ON DELETE CASCADE,
    CONSTRAINT organization_secrets_name_check CHECK ((name ~ '^[A-Z_][A-Z0-9_]{0,63}$')),
    CONSTRAINT organization_secrets_created_by_check CHECK ((created_by <> ''::text)),
    CONSTRAINT organization_secrets_updated_by_check CHECK ((updated_by <> ''::text)),
    CONSTRAINT organization_secrets_unique UNIQUE (organization_id, name)
);

-- Every change is audited in organization_audit_events as kind secret, with
-- the action set (a new name), replace (a new value) or delete. The subject
-- is the name, never a value.
ALTER TABLE organization_audit_events DROP CONSTRAINT organization_audit_events_kind_check;
ALTER TABLE organization_audit_events ADD CONSTRAINT organization_audit_events_kind_check
    CHECK ((kind = ANY (ARRAY['instructions'::text, 'email'::text, 'mcp_server'::text, 'token'::text, 'project'::text, 'skill'::text, 'permission_rule'::text, 'profile'::text, 'permission_mode'::text, 'integration'::text, 'secret'::text])));
ALTER TABLE organization_audit_events DROP CONSTRAINT organization_audit_events_action_check;
ALTER TABLE organization_audit_events ADD CONSTRAINT organization_audit_events_action_check
    CHECK ((action = ANY (ARRAY['set'::text, 'delete'::text, 'create'::text, 'revoke'::text, 'rotate'::text, 'edit'::text, 'replace'::text])));

-- +goose Down

DELETE FROM organization_audit_events WHERE kind = 'secret' OR action = 'replace';
ALTER TABLE organization_audit_events DROP CONSTRAINT organization_audit_events_action_check;
ALTER TABLE organization_audit_events ADD CONSTRAINT organization_audit_events_action_check
    CHECK ((action = ANY (ARRAY['set'::text, 'delete'::text, 'create'::text, 'revoke'::text, 'rotate'::text, 'edit'::text])));
ALTER TABLE organization_audit_events DROP CONSTRAINT organization_audit_events_kind_check;
ALTER TABLE organization_audit_events ADD CONSTRAINT organization_audit_events_kind_check
    CHECK ((kind = ANY (ARRAY['instructions'::text, 'email'::text, 'mcp_server'::text, 'token'::text, 'project'::text, 'skill'::text, 'permission_rule'::text, 'profile'::text, 'permission_mode'::text, 'integration'::text])));
DROP TABLE organization_secrets;
