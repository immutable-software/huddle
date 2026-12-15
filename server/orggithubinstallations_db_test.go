package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/andrewmyhre/huddle/db"
)

// An organization's GitHub installations over real Postgres (IMM-3418): the
// list shows only its own, oldest first; Remove is 409 naming the count while
// a project link was made through the installation, deletes the row (and only
// this organization's) once none is, writes one audit row, and is 404 for
// another organization's binding, a removed one or a malformed id.
func TestOrgGitHubInstallationsOverPostgres(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	const org, other = "88888888-8888-4888-8888-888888888801", "88888888-8888-4888-8888-888888888802"
	for _, o := range []struct{ id, slug string }{{org, "org-ghlist"}, {other, "org-ghlist-other"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, slug, name, created_by) VALUES ($1, $2, 'x', 'system')`, o.id, o.slug); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO organization_integrations (id, organization_id, kind, config, updated_by) VALUES (gen_random_uuid(), $1, 'github', '{}'::jsonb, 'x')`, o.id); err != nil {
			t.Fatal(err)
		}
	}
	const a, b, c = "88888888-8888-4888-8888-8888888888a1", "88888888-8888-4888-8888-8888888888b1", "88888888-8888-4888-8888-8888888888c1"
	for _, r := range []struct {
		id, org, login, typ, at string
		inst                    int64
		suspended               bool
	}{
		{a, org, "acme", "Organization", "2026-12-01T00:00:00Z", 42, false},
		{b, org, "me", "User", "2026-12-02T00:00:00Z", 43, true},
		{c, other, "acme", "Organization", "2026-12-01T00:00:00Z", 42, false},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO organization_github_installations (id, organization_id, installation_id, account_login, account_type, suspended, created_by, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, 'x', $7)`, r.id, r.org, r.inst, r.login, r.typ, r.suspended, r.at); err != nil {
			t.Fatal(err)
		}
	}
	// Two project links made through org's installation a (until IMM-3419 the
	// link routes do not set github_installation, so the rows are written here).
	const project = "88888888-8888-4888-8888-888888888899"
	if _, err := pool.Exec(ctx, `INSERT INTO projects (id, slug, name, created_by, restrict_providers, organization_id) VALUES ($1, 'p-ghlist', 'P', 'x', false, $2)`, project, org); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"acme/w", "acme/x"} {
		if _, err := pool.Exec(ctx, `INSERT INTO project_integration_links (id, project_id, integration_id, resource_kind, resource_id, resource_label, created_by, github_installation)
			SELECT gen_random_uuid(), $1, i.id, 'repository', $2, $2, 'x', $3
			FROM organization_integrations i WHERE i.organization_id = $4 AND i.kind = 'github'`, project, repo, a, org); err != nil {
			t.Fatal(err)
		}
	}

	api := NewOrganizationIntegrationsAPI(pool, nil, nil, nil)
	sctx := noteRequestSession(ctx, &Session{UserID: testSub, Email: "me@example.com"})
	orgUUID, err := parseUUID(org)
	if err != nil {
		t.Fatal(err)
	}
	sctx = noteAuthScope(sctx, db.Scope{Organization: db.OrganizationDomain(orgUUID)})
	count := func(sql string, args ...any) int {
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	status := func(err error) int {
		var se huma.StatusError
		if errors.As(err, &se) {
			return se.GetStatus()
		}
		return 0
	}
	remove := func(id string) error {
		_, err := api.RemoveGitHubInstallation(sctx, &OrgGitHubInstallationInput{OrgID: org, InstallationID: id})
		return err
	}

	out, err := api.ListGitHubInstallations(sctx, &OrganizationIntegrationsInput{OrgID: org})
	if err != nil {
		t.Fatal(err)
	}
	got := out.Body.Installations
	if len(got) != 2 || got[0].ID != a || got[0].InstallationID != 42 || got[0].AccountLogin != "acme" || got[0].AccountType != "Organization" || got[0].Suspended ||
		got[1].ID != b || got[1].AccountType != "User" || !got[1].Suspended {
		t.Fatalf("list = %+v, want a (42, acme) then b (43, me, suspended)", got)
	}

	// Links remain: 409 with the count, and nothing changes.
	err = remove(a)
	if status(err) != http.StatusConflict || !strings.Contains(err.Error(), "2 project links still use") {
		t.Fatalf("remove with links = %v, want 409 naming 2 links", err)
	}
	if n := count(`SELECT count(*) FROM organization_github_installations WHERE id = $1`, a); n != 1 {
		t.Error("a refused remove deleted the installation")
	}
	if n := count(`SELECT count(*) FROM project_integration_links WHERE project_id = $1`, project); n != 2 {
		t.Errorf("%d links after a refused remove, want 2", n)
	}

	// Another organization's binding of the same installation is not this one's.
	if err := remove(c); status(err) != http.StatusNotFound {
		t.Errorf("remove of another organization's binding = %v, want 404", err)
	}
	if err := remove("not-a-uuid"); status(err) != http.StatusNotFound {
		t.Errorf("remove of a malformed id = %v, want 404", err)
	}

	// No links: removed, audited, and only this organization's row goes.
	if err := remove(b); err != nil {
		t.Fatalf("remove without links: %v", err)
	}
	if n := count(`SELECT count(*) FROM organization_github_installations WHERE id = $1`, b); n != 0 {
		t.Error("the installation is still bound after Remove")
	}
	if n := count(`SELECT count(*) FROM organization_audit_events WHERE organization_id = $1 AND kind = 'integration' AND action = 'delete' AND actor = $2 AND subject LIKE 'github installation me (43)'`, org, testSub); n != 1 {
		t.Errorf("%d audit rows for the remove, want 1", n)
	}
	if n := count(`SELECT count(*) FROM organization_integrations WHERE organization_id = $1 AND kind = 'github'`, org); n != 1 {
		t.Error("removing an installation removed the GitHub row")
	}
	if err := remove(b); status(err) != http.StatusNotFound {
		t.Errorf("repeat remove = %v, want 404", err)
	}

	// Once the links are gone, a goes too; other's binding of 42 stays.
	if _, err := pool.Exec(ctx, `DELETE FROM project_integration_links WHERE project_id = $1`, project); err != nil {
		t.Fatal(err)
	}
	if err := remove(a); err != nil {
		t.Fatalf("remove after unlinking: %v", err)
	}
	if n := count(`SELECT count(*) FROM organization_github_installations WHERE id = $1`, c); n != 1 {
		t.Error("removing org's binding of 42 removed another organization's")
	}
	out, err = api.ListGitHubInstallations(sctx, &OrganizationIntegrationsInput{OrgID: org})
	if err != nil || len(out.Body.Installations) != 0 {
		t.Errorf("list after removing both = %+v, %v, want empty", out, err)
	}
}

func TestInstallationInUseNamesTheCount(t *testing.T) {
	if got := installationInUse("acme", 1); !strings.HasPrefix(got, "1 project link still uses the GitHub installation on acme") {
		t.Errorf("one link: %q", got)
	}
	if got := installationInUse("acme", 3); !strings.HasPrefix(got, "3 project links still use") {
		t.Errorf("three links: %q", got)
	}
}
