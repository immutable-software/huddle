-- name: ListProjectIntegrationLinks :many
-- A project's links with the kind of the integration each names, ordered so
-- the answer is stable. The join also drops a link whose integration is in
-- another organization than the project's (which no route can create). A
-- GitHub repository link carries the installation it was made through and
-- that installation's account (IMM-3419); other links carry none.
SELECT l.id, l.project_id, l.integration_id, i.kind AS integration_kind,
       l.resource_kind, l.resource_id, l.resource_label, l.created_by, l.created_at,
       l.github_installation,
       coalesce(gi.account_login, '')::text AS github_account_login,
       coalesce(gi.account_type, '')::text AS github_account_type
FROM project_integration_links l
JOIN organization_integrations i ON i.id = l.integration_id
JOIN projects p ON p.id = l.project_id AND p.organization_id = i.organization_id
LEFT JOIN organization_github_installations gi ON gi.id = l.github_installation
WHERE l.project_id = sqlc.arg(project_id)
ORDER BY i.kind, l.resource_kind, l.resource_label, l.id;

-- name: InsertProjectIntegrationLink :one
-- A unique violation is a resource the project already has linked.
-- github_installation is the installation a GitHub repository link is made
-- through (IMM-3419), null for every other kind; a foreign key violation is
-- an installation removed while linking.
INSERT INTO project_integration_links (id, project_id, integration_id, resource_kind, resource_id, resource_label, created_by, resource_external_id, github_installation)
VALUES (sqlc.arg(id), sqlc.arg(project_id), sqlc.arg(integration_id), sqlc.arg(resource_kind), sqlc.arg(resource_id), sqlc.arg(resource_label), sqlc.arg(created_by), sqlc.arg(resource_external_id), sqlc.narg(github_installation))
RETURNING id, project_id, integration_id, resource_kind, resource_id, resource_label, created_by, created_at, resource_external_id, github_installation;

-- name: GetProjectIntegrationLink :one
-- No rows: the project has no such link (a link of another project is none).
SELECT l.id, l.project_id, l.integration_id, i.kind AS integration_kind,
       l.resource_kind, l.resource_id, l.resource_label, l.created_by, l.created_at
FROM project_integration_links l
JOIN organization_integrations i ON i.id = l.integration_id
WHERE l.id = sqlc.arg(id) AND l.project_id = sqlc.arg(project_id);

-- name: DeleteProjectIntegrationLink :execrows
DELETE FROM project_integration_links WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id);

-- name: ListOrganizationLinearTeamLinks :many
-- Every Linear team link of the organization's projects in one read
-- (IMM-3382). resource_external_id is the team key.
SELECT l.id, l.project_id, l.resource_id, l.resource_label, l.resource_external_id
FROM project_integration_links l
JOIN organization_integrations i ON i.id = l.integration_id
JOIN projects p ON p.id = l.project_id AND p.organization_id = i.organization_id
WHERE i.organization_id = sqlc.arg(organization_id) AND i.kind = 'linear' AND l.resource_kind = 'team'
ORDER BY l.project_id, l.resource_label, l.id;

-- name: CountOrganizationSessionIssuePrefixes :many
-- How many sessions of each project of the organization are on a branch
-- naming an issue key, by key prefix, upper-cased (IMM-3382). The same rule
-- as the session's linked issue: the second path segment starts with
-- letters, a hyphen and digits (fix/imm-1234-slug is IMM). One query for the
-- whole organization.
SELECT s.project_id,
       upper((regexp_match(split_part(b.branch, '/', 2), '^([A-Za-z]+)-[0-9]+([^A-Za-z0-9].*)?$'))[1])::text AS prefix,
       count(*)::bigint AS sessions
FROM session_branches b
JOIN sessions s ON s.id = b.session_id
JOIN projects p ON p.id = s.project_id
WHERE p.organization_id = sqlc.arg(organization_id)
  AND split_part(b.branch, '/', 2) ~ '^[A-Za-z]+-[0-9]+([^A-Za-z0-9].*)?$'
GROUP BY s.project_id, 2;
