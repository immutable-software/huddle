-- name: GetProviderPrivateCIDRs :one
-- The private provider allowlist (IMM-3318): each column is NULL when never
-- set, and there are no rows when install_settings has no row.
SELECT provider_private_cidrs AS install_cidrs, org_provider_private_cidrs AS org_cidrs
FROM install_settings
WHERE singleton;

-- name: SetProviderPrivateCIDRs :exec
-- Replaces both lists. Writes only these columns, so the install default
-- provider, permission mode and resource ceiling (the same row) are kept.
INSERT INTO install_settings (singleton, provider_private_cidrs, org_provider_private_cidrs)
VALUES (true, sqlc.arg(install_cidrs)::text[], sqlc.arg(org_cidrs)::text[])
ON CONFLICT (singleton) DO UPDATE
SET provider_private_cidrs = excluded.provider_private_cidrs,
    org_provider_private_cidrs = excluded.org_provider_private_cidrs,
    updated_at = now();

-- name: SeedProviderPrivateCIDRs :execrows
-- Fills a list that was never set (NULL) and leaves one that was set, even to
-- empty, alone: the one-time import of the deprecated environment variables.
INSERT INTO install_settings (singleton, provider_private_cidrs, org_provider_private_cidrs)
VALUES (true, sqlc.narg(install_cidrs)::text[], sqlc.narg(org_cidrs)::text[])
ON CONFLICT (singleton) DO UPDATE
SET provider_private_cidrs = coalesce(install_settings.provider_private_cidrs, excluded.provider_private_cidrs),
    org_provider_private_cidrs = coalesce(install_settings.org_provider_private_cidrs, excluded.org_provider_private_cidrs),
    updated_at = now()
WHERE (install_settings.provider_private_cidrs IS NULL AND excluded.provider_private_cidrs IS NOT NULL)
   OR (install_settings.org_provider_private_cidrs IS NULL AND excluded.org_provider_private_cidrs IS NOT NULL);
