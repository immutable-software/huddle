-- +goose Up

-- IMM-3673 (epic IMM-3670): the transcript_sink integration kind. The kind
-- checks on organization_integrations and install_integrations list the
-- compiled-in kinds, so a new kind needs them widened (as 000138 did for
-- linear).
ALTER TABLE organization_integrations DROP CONSTRAINT organization_integrations_kind_check;
ALTER TABLE organization_integrations ADD CONSTRAINT organization_integrations_kind_check
    CHECK ((kind = ANY (ARRAY['github'::text, 'email'::text, 'slack'::text, 'google'::text, 'volumes'::text, 'linear'::text, 'transcript_sink'::text])));
ALTER TABLE install_integrations DROP CONSTRAINT install_integrations_kind_check;
ALTER TABLE install_integrations ADD CONSTRAINT install_integrations_kind_check
    CHECK ((kind = ANY (ARRAY['github'::text, 'email'::text, 'slack'::text, 'google'::text, 'volumes'::text, 'linear'::text, 'transcript_sink'::text])));

-- The Test button's audit row (action test).
ALTER TABLE instance_audit_events DROP CONSTRAINT instance_audit_events_action_check;
ALTER TABLE instance_audit_events ADD CONSTRAINT instance_audit_events_action_check
    CHECK ((action = ANY (ARRAY['create'::text, 'patch'::text, 'delete'::text, 'list'::text, 'seed'::text, 'reset'::text, 'test'::text])));

-- +goose Down

DELETE FROM instance_audit_events WHERE action = 'test';
ALTER TABLE instance_audit_events DROP CONSTRAINT instance_audit_events_action_check;
ALTER TABLE instance_audit_events ADD CONSTRAINT instance_audit_events_action_check
    CHECK ((action = ANY (ARRAY['create'::text, 'patch'::text, 'delete'::text, 'list'::text, 'seed'::text, 'reset'::text])));

DELETE FROM organization_integrations WHERE kind = 'transcript_sink';
DELETE FROM install_integrations WHERE kind = 'transcript_sink';
ALTER TABLE organization_integrations DROP CONSTRAINT organization_integrations_kind_check;
ALTER TABLE organization_integrations ADD CONSTRAINT organization_integrations_kind_check
    CHECK ((kind = ANY (ARRAY['github'::text, 'email'::text, 'slack'::text, 'google'::text, 'volumes'::text, 'linear'::text])));
ALTER TABLE install_integrations DROP CONSTRAINT install_integrations_kind_check;
ALTER TABLE install_integrations ADD CONSTRAINT install_integrations_kind_check
    CHECK ((kind = ANY (ARRAY['github'::text, 'email'::text, 'slack'::text, 'google'::text, 'volumes'::text, 'linear'::text])));
