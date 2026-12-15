-- +goose Up

-- IMM-3416 (epic IMM-3413, ADR 0004 sections 3.3, 4.1 and 8.1): an
-- organization holds several GitHub App installations, and several
-- organizations may hold the same one. The installation leaves the GitHub
-- organization_integrations row (which stays, one per organization, for the
-- enabled flag and settings) and gets a row of its own here, one per
-- (organization, installation). Only the setup callback writes a row, after
-- GitHub confirmed the installation for the signed-in person; GitHub's own
-- installation webhook deletes or flags it.
--
-- installation_id is GitHub's id. account_login and account_type are the
-- GitHub account the App is installed on (account_type is User or
-- Organization, '' when GitHub did not say). suspended mirrors the
-- installation's state on GitHub. The index on installation_id is the webhook
-- route: one delivery reaches every organization holding the installation.
--
-- No data migration: data is disposable (IMM-3413), so an installation bound
-- before this migration must be installed (or linked) again.
CREATE TABLE organization_github_installations (
    id uuid NOT NULL,
    organization_id uuid NOT NULL,
    installation_id bigint NOT NULL,
    account_login text NOT NULL,
    account_type text DEFAULT ''::text NOT NULL,
    suspended boolean DEFAULT false NOT NULL,
    created_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT organization_github_installations_pkey PRIMARY KEY (id),
    CONSTRAINT organization_github_installations_organization_fkey FOREIGN KEY (organization_id) REFERENCES organizations(id) ON DELETE CASCADE,
    CONSTRAINT organization_github_installations_org_installation_key UNIQUE (organization_id, installation_id),
    CONSTRAINT organization_github_installations_installation_id_check CHECK ((installation_id >= 1)),
    CONSTRAINT organization_github_installations_account_login_check CHECK ((account_login <> ''::text)),
    CONSTRAINT organization_github_installations_account_type_check CHECK ((account_type = ANY (ARRAY[''::text, 'User'::text, 'Organization'::text]))),
    CONSTRAINT organization_github_installations_created_by_check CHECK ((created_by <> ''::text))
);
CREATE INDEX organization_github_installations_installation_idx ON organization_github_installations (installation_id);

-- One installation may now serve several organizations, so the one-to-one
-- index of migration 000086 goes. The GitHub row no longer carries an
-- installation id at all.
DROP INDEX organization_integrations_github_installation_key;

-- The installation a repository link was made through. Nullable until the
-- links child (IMM-3419) sets it on every link; removing the installation
-- removes its links.
ALTER TABLE project_integration_links
    ADD COLUMN github_installation uuid REFERENCES organization_github_installations(id) ON DELETE CASCADE;
CREATE INDEX project_integration_links_github_installation_idx
    ON project_integration_links (github_installation) WHERE github_installation IS NOT NULL;

-- +goose Down

DROP INDEX project_integration_links_github_installation_idx;
ALTER TABLE project_integration_links DROP COLUMN github_installation;
CREATE UNIQUE INDEX organization_integrations_github_installation_key
    ON organization_integrations ((config->>'installation_id'))
    WHERE kind = 'github';
DROP TABLE organization_github_installations;
