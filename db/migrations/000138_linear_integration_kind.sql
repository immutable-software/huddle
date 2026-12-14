-- +goose Up

-- IMM-3366 (epic IMM-3362): the linear integration kind. The kind checks on
-- organization_integrations and install_integrations list the compiled-in
-- kinds, so a new kind needs them widened (as 000092 did for volumes).
ALTER TABLE organization_integrations DROP CONSTRAINT organization_integrations_kind_check;
ALTER TABLE organization_integrations ADD CONSTRAINT organization_integrations_kind_check
    CHECK ((kind = ANY (ARRAY['github'::text, 'email'::text, 'slack'::text, 'google'::text, 'volumes'::text, 'linear'::text])));
ALTER TABLE install_integrations DROP CONSTRAINT install_integrations_kind_check;
ALTER TABLE install_integrations ADD CONSTRAINT install_integrations_kind_check
    CHECK ((kind = ANY (ARRAY['github'::text, 'email'::text, 'slack'::text, 'google'::text, 'volumes'::text, 'linear'::text])));

-- +goose Down

DELETE FROM organization_integrations WHERE kind = 'linear';
DELETE FROM install_integrations WHERE kind = 'linear';
ALTER TABLE organization_integrations DROP CONSTRAINT organization_integrations_kind_check;
ALTER TABLE organization_integrations ADD CONSTRAINT organization_integrations_kind_check
    CHECK ((kind = ANY (ARRAY['github'::text, 'email'::text, 'slack'::text, 'google'::text, 'volumes'::text])));
ALTER TABLE install_integrations DROP CONSTRAINT install_integrations_kind_check;
ALTER TABLE install_integrations ADD CONSTRAINT install_integrations_kind_check
    CHECK ((kind = ANY (ARRAY['github'::text, 'email'::text, 'slack'::text, 'google'::text, 'volumes'::text])));
