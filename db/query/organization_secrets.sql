-- name: LockOrganizationForSecrets :one
-- Locks the organization's row for the rest of the transaction, so two
-- writes to one organization's secrets run one after the other (the count
-- holds). No rows: no such organization (the install organization owns no
-- secrets).
SELECT id FROM organizations WHERE id = sqlc.arg(id) AND NOT is_install FOR UPDATE;

-- name: GetOrganizationSecretID :one
-- The id of the organization's secret with this name. No rows: none.
SELECT id FROM organization_secrets
WHERE organization_id = sqlc.arg(organization_id) AND name = sqlc.arg(name);

-- name: CountOrganizationSecrets :one
SELECT count(*) FROM organization_secrets WHERE organization_id = sqlc.arg(organization_id);

-- name: InsertOrganizationSecret :exec
INSERT INTO organization_secrets (id, organization_id, name, value_ciphertext, created_by, updated_by)
VALUES (sqlc.arg(id), sqlc.arg(organization_id), sqlc.arg(name), sqlc.arg(value_ciphertext), sqlc.arg(created_by), sqlc.arg(created_by));

-- name: ReplaceOrganizationSecret :execrows
-- A secret of another organization is not touched.
UPDATE organization_secrets
SET value_ciphertext = sqlc.arg(value_ciphertext), updated_by = sqlc.arg(updated_by), updated_at = now()
WHERE id = sqlc.arg(id) AND organization_id = sqlc.arg(organization_id);

-- name: DeleteOrganizationSecret :execrows
-- A secret of another organization is not touched.
DELETE FROM organization_secrets
WHERE organization_id = sqlc.arg(organization_id) AND name = sqlc.arg(name);

-- name: ListOrganizationSecretNames :many
-- What the API shows: never the ciphertext.
SELECT id, name, created_by, updated_by, created_at, updated_at
FROM organization_secrets
WHERE organization_id = sqlc.arg(organization_id)
ORDER BY name;

-- name: ListOrganizationSecretValues :many
-- The sealed values, for a session's launch only (IMM-3573).
SELECT id, name, value_ciphertext
FROM organization_secrets
WHERE organization_id = sqlc.arg(organization_id)
ORDER BY name;
