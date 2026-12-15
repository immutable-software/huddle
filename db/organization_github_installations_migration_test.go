package db

import (
	"context"
	"testing"
)

// Migration 000141 (IMM-3416, epic IMM-3413): organization_github_installations,
// the dropped one-installation-per-organization index, and the links'
// github_installation column. Runs only where HUDDLE_TEST_DATABASE_URL is set
// (CI).

const (
	ghiOrgB  = "99999999-9999-4999-8999-99999999a002"
	ghiProj  = "99999999-9999-4999-8999-99999999a003"
	ghiRowA  = "99999999-9999-4999-8999-99999999a0a1"
	ghiRowB  = "99999999-9999-4999-8999-99999999a0a2"
	ghiInstA = "99999999-9999-4999-8999-99999999a0b1"
	ghiInstB = "99999999-9999-4999-8999-99999999a0b2"
	ghiLink  = "99999999-9999-4999-8999-99999999a0c1"
)

func TestOrganizationGitHubInstallationsMigration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool, n := migrateBefore(t, "000141")
	if n < 140 {
		t.Fatalf("%d migrations before 000141, want at least 140; the control is broken", n)
	}
	sigBefore := schemaSignature(t, pool)
	seedDefaultOrganization(t, pool)
	up := migrationSection(t, "000141_organization_github_installations.sql", true)
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatalf("up: %v", err)
	}
	sigAfter := schemaSignature(t, pool)
	org := uuidText(DefaultOrganization())
	exec := func(sql string, args ...any) error {
		_, err := pool.Exec(ctx, sql, args...)
		return err
	}
	must := func(what, sql string, args ...any) {
		t.Helper()
		if err := exec(sql, args...); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	count := func(sql string, args ...any) int {
		t.Helper()
		var c int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	must("second organization", `INSERT INTO organizations (id, slug, name, created_by) VALUES ($1, 'ghi-b', 'B', 'u1')`, ghiOrgB)
	const integ = `INSERT INTO organization_integrations (id, organization_id, kind, config, updated_by) VALUES ($1, $2, 'github', $3::jsonb, 'u1')`
	// The old index is gone: an installation id in two organizations' config
	// is no longer refused.
	must("github in org", integ, ghiRowA, org, `{"installation_id":"42"}`)
	must("github in org B with the same id", integ, ghiRowB, ghiOrgB, `{"installation_id":"42"}`)
	must("clear the configs", `UPDATE organization_integrations SET config = '{}' WHERE kind = 'github'`)

	const inst = `INSERT INTO organization_github_installations (id, organization_id, installation_id, account_login, account_type, created_by) VALUES ($1, $2, $3, $4, $5, 'u1')`
	must("an installation", inst, ghiInstA, org, 42, "acme", "Organization")
	must("the same installation in org B", inst, ghiInstB, ghiOrgB, 42, "acme", "")
	must("a second installation in org", inst, "99999999-9999-4999-8999-99999999a0b3", org, 43, "someone", "User")
	if c := count(`SELECT count(*) FROM organization_github_installations WHERE installation_id = 42`); c != 2 {
		t.Errorf("%d bindings of 42, want 2", c)
	}
	var suspended bool
	if err := pool.QueryRow(ctx, `SELECT suspended FROM organization_github_installations WHERE id = $1`, ghiInstA).Scan(&suspended); err != nil || suspended {
		t.Errorf("suspended default = %v (%v), want false", suspended, err)
	}
	for name, args := range map[string][]any{
		"the same installation twice in one organization": {"99999999-9999-4999-8999-99999999a0b9", org, 42, "acme", ""},
		"installation id 0": {"99999999-9999-4999-8999-99999999a0b9", org, 0, "acme", ""},
		"an empty login":    {"99999999-9999-4999-8999-99999999a0b9", org, 44, "", ""},
		"an unknown type":   {"99999999-9999-4999-8999-99999999a0b9", org, 44, "acme", "Enterprise"},
		"an unknown org":    {"99999999-9999-4999-8999-99999999a0b9", "99999999-9999-4999-8999-99999999afff", 44, "acme", ""},
	} {
		if err := exec(inst, args...); err == nil {
			t.Errorf("the table took %s", name)
		}
	}

	// Links: the new column is optional, and removing the installation
	// removes the links made through it.
	must("project", `INSERT INTO projects (id, slug, name, created_by, restrict_providers, organization_id) VALUES ($1, 'ghi-p', 'P', 'u1', false, $2)`, ghiProj, org)
	const link = `INSERT INTO project_integration_links (id, project_id, integration_id, resource_kind, resource_id, resource_label, created_by, github_installation) VALUES ($1, $2, $3, 'repository', $4, 'label', 'u1', $5)`
	must("a link through an installation", link, ghiLink, ghiProj, ghiRowA, "acme/web", ghiInstA)
	must("a link with none", link, "99999999-9999-4999-8999-99999999a0c2", ghiProj, ghiRowA, "acme/api", nil)
	if err := exec(link, "99999999-9999-4999-8999-99999999a0c3", ghiProj, ghiRowA, "acme/x", "99999999-9999-4999-8999-99999999afff"); err == nil {
		t.Error("a link to an installation that does not exist")
	}
	must("remove the installation", `DELETE FROM organization_github_installations WHERE id = $1`, ghiInstA)
	if c := count(`SELECT count(*) FROM project_integration_links`); c != 1 {
		t.Errorf("%d links left, want 1 (the one with no installation)", c)
	}
	must("remove org B", `DELETE FROM organizations WHERE id = $1`, ghiOrgB)
	if c := count(`SELECT count(*) FROM organization_github_installations WHERE organization_id = $1`, ghiOrgB); c != 0 {
		t.Errorf("%d installations survive their organization", c)
	}

	// Down: the schema is what 000140 left; up again is the first up.
	if _, err := pool.Exec(ctx, migrationSection(t, "000141_organization_github_installations.sql", false)); err != nil {
		t.Fatalf("down: %v", err)
	}
	if diff := signatureDiff(sigBefore, schemaSignature(t, pool)); diff != "" {
		t.Errorf("the down migration left a different schema than before 000141:\n%s", diff)
	}
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if diff := signatureDiff(sigAfter, schemaSignature(t, pool)); diff != "" {
		t.Errorf("up after down left a different schema than the first up:\n%s", diff)
	}
}
