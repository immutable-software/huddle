-- name: ListLinearIssues :many
-- The stored state of the named issues of one organization (IMM-3370). The
-- session read calls this, never Linear; a key with no row is simply absent.
SELECT organization_id, identifier, issue_id, team_id, state_id, state_name, state_type, url, linear_updated_at, fetched_at
FROM linear_issues
WHERE organization_id = sqlc.arg(organization_id) AND identifier = ANY(sqlc.arg(identifiers)::text[])
ORDER BY identifier;

-- name: UpsertLinearIssue :execrows
-- One issue as Linear answered it (a fetch, later a webhook). An answer whose
-- updatedAt is older than the stored one changes nothing (0 rows), so a late
-- fetch cannot undo a newer webhook; an equal one applies and marks the row
-- fresh. Rows not confirmed for 30 days are deleted here, so the table does
-- not grow without bound; a later read fetches them again.
WITH pruned AS (
    DELETE FROM linear_issues WHERE fetched_at < now() - interval '30 days'
)
INSERT INTO linear_issues (organization_id, identifier, issue_id, team_id, state_id, state_name, state_type, url, linear_updated_at, fetched_at)
VALUES (sqlc.arg(organization_id), sqlc.arg(identifier), sqlc.arg(issue_id), sqlc.arg(team_id), sqlc.arg(state_id), sqlc.arg(state_name),
        sqlc.arg(state_type), sqlc.arg(url), sqlc.arg(linear_updated_at), now())
ON CONFLICT (organization_id, identifier) DO UPDATE SET
    issue_id = EXCLUDED.issue_id,
    team_id = EXCLUDED.team_id,
    state_id = EXCLUDED.state_id,
    state_name = EXCLUDED.state_name,
    state_type = EXCLUDED.state_type,
    url = EXCLUDED.url,
    linear_updated_at = EXCLUDED.linear_updated_at,
    fetched_at = now()
WHERE linear_issues.linear_updated_at <= EXCLUDED.linear_updated_at;

-- name: DeleteLinearIssueByID :execrows
-- A webhook remove event (IMM-3372): the issue is gone on Linear, so its row
-- goes. Matched by Linear's issue id, which a remove always carries, within
-- the organization the delivery was routed to.
DELETE FROM linear_issues
WHERE organization_id = sqlc.arg(organization_id) AND issue_id = sqlc.arg(issue_id);

-- name: ListProjectLinearTeams :many
-- The Linear teams a project links (IMM-3369), with the organization they
-- belong to: the team id and the team key (resource_external_id). Only these
-- teams' issue keys are matched or fetched (owner decision, IMM-3362). A link
-- whose integration is in another organization than the project's, or whose
-- linear row is turned off, is not returned.
SELECT i.organization_id, l.resource_id AS team_id, l.resource_external_id AS team_key
FROM project_integration_links l
JOIN organization_integrations i ON i.id = l.integration_id
JOIN projects p ON p.id = l.project_id AND p.organization_id = i.organization_id
WHERE l.project_id = sqlc.arg(project_id) AND i.kind = 'linear' AND i.enabled AND l.resource_kind = 'team'
ORDER BY l.resource_external_id, l.resource_id;
