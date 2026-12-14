-- +goose Up

-- IMM-3368 (epic IMM-3362): the Linear OAuth install. The one-time install
-- states of migration 000093 learn the linear kind, and one Linear workspace
-- belongs to at most one organization: a second organization whose callback
-- would bind a workspace another already holds violates this index and is
-- refused (?linear=workspace_claimed), as 000086 does for GitHub installations
-- and Slack teams. workspace_id is set only by the OAuth callback.
ALTER TABLE integration_install_states DROP CONSTRAINT integration_install_states_kind_check;
ALTER TABLE integration_install_states ADD CONSTRAINT integration_install_states_kind_check
    CHECK ((kind = ANY (ARRAY['github'::text, 'email'::text, 'slack'::text, 'google'::text, 'linear'::text])));
CREATE UNIQUE INDEX organization_integrations_linear_workspace_key
    ON organization_integrations ((config->>'workspace_id'))
    WHERE kind = 'linear';

-- +goose Down

DROP INDEX organization_integrations_linear_workspace_key;
DELETE FROM integration_install_states WHERE kind = 'linear';
ALTER TABLE integration_install_states DROP CONSTRAINT integration_install_states_kind_check;
ALTER TABLE integration_install_states ADD CONSTRAINT integration_install_states_kind_check
    CHECK ((kind = ANY (ARRAY['github'::text, 'email'::text, 'slack'::text, 'google'::text])));
