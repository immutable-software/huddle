-- +goose Up

-- IMM-3318: the private provider allowlist, an install-admin setting on the
-- install_settings row. It names the non-public networks a provider's base
-- URL may point into: provider_private_cidrs for install providers,
-- org_provider_private_cidrs for an organization's. They replace the
-- HUDDLE_PROVIDER_PRIVATE_CIDRS and HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS
-- environment variables.
--
-- NULL means never set: the API seeds the column once from the deprecated
-- environment variable at startup. An empty array is a deliberate empty list
-- (nothing private allowed) that the seed leaves alone. The server validates
-- every entry as a CIDR and refuses 0.0.0.0/0, loopback, link-local and the
-- metadata range; the length check is only a backstop.
ALTER TABLE install_settings ADD COLUMN provider_private_cidrs text[];
ALTER TABLE install_settings ADD COLUMN org_provider_private_cidrs text[];
ALTER TABLE install_settings ADD CONSTRAINT install_settings_provider_private_cidrs_check
    CHECK (coalesce(cardinality(provider_private_cidrs), 0) <= 64 AND coalesce(cardinality(org_provider_private_cidrs), 0) <= 64);

-- +goose Down
ALTER TABLE install_settings DROP CONSTRAINT install_settings_provider_private_cidrs_check;
ALTER TABLE install_settings DROP COLUMN org_provider_private_cidrs;
ALTER TABLE install_settings DROP COLUMN provider_private_cidrs;
