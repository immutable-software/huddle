-- The GitHub App installations an organization holds (IMM-2982, IMM-3416). An
-- organization may hold several, and several organizations may hold one. Only
-- the setup callback adds or refreshes a row; GitHub's own `installation`
-- webhook deletes or flags it. Every statement names the organization as well
-- as the installation, so a late event about an installation the organization
-- no longer holds changes nothing.

-- name: UpsertOrganizationGitHubInstallation :one
-- Binds the installation to the organization, or refreshes the account of a
-- binding it already has. GitHub just reported the installation not
-- suspended, so a flag a webhook left behind is cleared. The id argument only
-- counts for a first insert; created_by and created_at stay.
INSERT INTO organization_github_installations (id, organization_id, installation_id, account_login, account_type, suspended, created_by)
VALUES (sqlc.arg(id), sqlc.arg(organization_id), sqlc.arg(installation_id), sqlc.arg(account_login), sqlc.arg(account_type), false, sqlc.arg(created_by))
ON CONFLICT (organization_id, installation_id) DO UPDATE
SET account_login = excluded.account_login, account_type = excluded.account_type, suspended = false
RETURNING id, organization_id, installation_id, account_login, account_type, suspended, created_by, created_at;

-- name: ListOrganizationGitHubInstallations :many
-- The organization's installations, oldest first.
SELECT id, organization_id, installation_id, account_login, account_type, suspended, created_by, created_at
FROM organization_github_installations
WHERE organization_id = sqlc.arg(organization_id)
ORDER BY created_at, id;

-- name: FirstOrganizationGitHubInstallation :one
-- The organization's oldest installation that is not suspended, or its
-- oldest when every one is suspended. Temporary (IMM-3416): the readers
-- that still act on one installation per organization (session tokens, the
-- huddle_github tools, the Integrations page) use it until the tokens child
-- (IMM-3420) resolves the installation per link; repository links use every
-- installation since IMM-3419. No rows:
-- the organization holds none.
SELECT id, organization_id, installation_id, account_login, account_type, suspended, created_by, created_at
FROM organization_github_installations
WHERE organization_id = sqlc.arg(organization_id)
ORDER BY suspended, created_at, id
LIMIT 1;

-- name: DeleteGitHubInstallation :execrows
-- The installation was deleted on GitHub: the organization's binding goes,
-- and with it the repository links made through it (ON DELETE CASCADE).
DELETE FROM organization_github_installations
WHERE organization_id = sqlc.arg(organization_id) AND installation_id = sqlc.arg(installation_id);

-- name: SetGitHubInstallationSuspended :execrows
-- Flags (or unflags) the installation as suspended on GitHub. A row already in
-- the requested state is not matched, so a repeat changes and audits nothing.
UPDATE organization_github_installations
SET suspended = sqlc.arg(suspended)
WHERE organization_id = sqlc.arg(organization_id) AND installation_id = sqlc.arg(installation_id)
  AND suspended IS DISTINCT FROM sqlc.arg(suspended)::boolean;

-- name: DeleteOrganizationGitHubInstallations :exec
-- The organization removed its GitHub integration: every installation it
-- held goes with the row, as the installation in the row's config once did.
DELETE FROM organization_github_installations WHERE organization_id = sqlc.arg(organization_id);

-- name: LockOrganizationGitHubInstallation :one
-- One of the organization's installations, by its row id, locked against a
-- concurrent link (a link insert takes a key-share lock on the row through
-- project_integration_links.github_installation) until the transaction ends,
-- so the count of links that use it holds while it is removed (IMM-3418).
SELECT id, organization_id, installation_id, account_login, account_type, suspended, created_by, created_at
FROM organization_github_installations
WHERE organization_id = sqlc.arg(organization_id) AND id = sqlc.arg(id)
FOR UPDATE;

-- name: CountGitHubInstallationLinks :one
-- The project links made through the installation row (IMM-3418): removing it
-- is refused while any remain.
SELECT count(*) FROM project_integration_links WHERE github_installation = sqlc.arg(github_installation);

-- name: DeleteOrganizationGitHubInstallation :execrows
-- The organization removes one of its installations in Huddle (IMM-3418). The
-- installation stays on GitHub and in any other organization holding it.
DELETE FROM organization_github_installations
WHERE organization_id = sqlc.arg(organization_id) AND id = sqlc.arg(id);
