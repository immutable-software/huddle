package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The installation webhook's store over real Postgres (IMM-2982, IMM-3416):
// deleting removes only that organization's binding (and the links made
// through it), a repeat or a stale installation id changes nothing, and every
// change writes one audit row.
func TestGitHubInstallationsOverPostgres(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	const org, other = "55555555-5555-5555-5555-555555555555", "66666666-6666-6666-6666-666666666666"
	for _, o := range []struct{ id, slug string }{{org, "org-ghinst"}, {other, "org-ghinst-other"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, slug, name, created_by) VALUES ($1, $2, 'x', 'system')`, o.id, o.slug); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO organization_integrations (id, organization_id, kind, config, updated_by) VALUES (gen_random_uuid(), $1, 'github', '{}'::jsonb, 'x')`, o.id); err != nil {
			t.Fatal(err)
		}
	}
	// org holds 42 and 43; other holds 42 too.
	for _, b := range []struct {
		org string
		id  int64
	}{{org, 42}, {org, 43}, {other, 42}} {
		if _, err := pool.Exec(ctx, `INSERT INTO organization_github_installations (id, organization_id, installation_id, account_login, account_type, created_by) VALUES (gen_random_uuid(), $1, $2, 'acme', 'Organization', 'x')`, b.org, b.id); err != nil {
			t.Fatal(err)
		}
	}
	// A project link made through org's installation 42.
	const project = "77777777-7777-7777-7777-777777777777"
	if _, err := pool.Exec(ctx, `INSERT INTO projects (id, slug, name, created_by, restrict_providers, organization_id) VALUES ($1, 'p-ghinst', 'P', 'x', false, $2)`, project, org); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO project_integration_links (id, project_id, integration_id, resource_kind, resource_id, resource_label, created_by, github_installation)
		SELECT gen_random_uuid(), $1, i.id, 'repository', 'acme/w', 'acme/w', 'x', g.id
		FROM organization_integrations i JOIN organization_github_installations g ON g.organization_id = i.organization_id AND g.installation_id = 42
		WHERE i.organization_id = $2 AND i.kind = 'github'`, project, org); err != nil {
		t.Fatal(err)
	}
	s := NewGitHubInstallations(pool)
	count := func(sql string, args ...any) int {
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	audits := func() int {
		return count(`SELECT count(*) FROM organization_audit_events WHERE organization_id = $1 AND kind = 'integration' AND actor = 'github-webhook'`, org)
	}
	suspended := func(o string, id int64) bool {
		var b bool
		if err := pool.QueryRow(ctx, `SELECT suspended FROM organization_github_installations WHERE organization_id = $1 AND installation_id = $2`, o, id).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}

	// A stale installation id does nothing.
	if ch, err := s.ClearInstallation(ctx, org, "41"); err != nil || ch || audits() != 0 {
		t.Fatalf("stale clear: changed=%v err=%v audits=%d", ch, err, audits())
	}
	if ch, err := s.SetSuspended(ctx, org, "42", false); err != nil || ch || audits() != 0 {
		t.Fatalf("unsuspend of a not-suspended installation: changed=%v err=%v audits=%d", ch, err, audits())
	}
	if ch, err := s.SetSuspended(ctx, org, "42", true); err != nil || !ch || audits() != 1 {
		t.Fatalf("suspend: changed=%v err=%v audits=%d", ch, err, audits())
	}
	if !suspended(org, 42) || suspended(org, 43) || suspended(other, 42) {
		t.Error("suspend flagged another binding than org's 42")
	}
	if ch, err := s.SetSuspended(ctx, org, "42", true); err != nil || ch || audits() != 1 {
		t.Fatalf("repeat suspend: changed=%v err=%v audits=%d", ch, err, audits())
	}
	if ch, err := s.SetSuspended(ctx, org, "42", false); err != nil || !ch || audits() != 2 {
		t.Fatalf("unsuspend: changed=%v err=%v audits=%d", ch, err, audits())
	}
	if ch, err := s.ClearInstallation(ctx, org, "42"); err != nil || !ch || audits() != 3 {
		t.Fatalf("clear: changed=%v err=%v audits=%d", ch, err, audits())
	}
	if n := count(`SELECT count(*) FROM organization_github_installations WHERE organization_id = $1`, org); n != 1 {
		t.Errorf("org holds %d installations after clearing 42, want 1 (43)", n)
	}
	// The account (login and type, IMM-3415) goes with the row; the GitHub
	// row's config never held it.
	if n := count(`SELECT count(*) FROM organization_integrations WHERE organization_id = $1 AND config <> '{}'::jsonb`, org); n != 0 {
		t.Error("the GitHub row's config holds installation fields after a clear")
	}
	if n := count(`SELECT count(*) FROM organization_github_installations WHERE organization_id = $1 AND installation_id = 42`, other); n != 1 {
		t.Error("clearing org's 42 removed another organization's binding")
	}
	if n := count(`SELECT count(*) FROM project_integration_links WHERE project_id = $1`, project); n != 0 {
		t.Errorf("%d links made through the removed installation are left, want 0", n)
	}
	if n := count(`SELECT count(*) FROM organization_integrations WHERE organization_id = $1 AND kind = 'github' AND enabled`, org); n != 1 {
		t.Error("clearing an installation removed or disabled the GitHub row")
	}
	if ch, err := s.ClearInstallation(ctx, org, "42"); err != nil || ch || audits() != 3 {
		t.Fatalf("repeat clear: changed=%v err=%v audits=%d", ch, err, audits())
	}
	// The cleared installation no longer routes to org, and still routes to other.
	rows, err := sqlc.New(pool).ListGitHubIntegrationsByInstallation(ctx, 42)
	if err != nil || len(rows) != 1 || uuidString(rows[0].OrganizationID) != other {
		t.Errorf("routing of 42 after clear = %+v, %v, want only %s", rows, err, other)
	}
	if _, err := s.ClearInstallation(ctx, org, "not-a-number"); err == nil {
		t.Error("a non-numeric installation id was accepted")
	}
}

// The whole path over Postgres (IMM-3416): organizations holding one
// installation get GitHub's suspend, then its delete, through the shared route
// and the real GitHub integration, each in its own organization. An
// organization with GitHub turned off gets them too, so it keeps no dead or
// wrongly flagged binding.
func TestGitHubInstallationEventsFanOutOverPostgres(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	orgs := []struct {
		id, slug string
		enabled  bool
	}{
		{"88888888-8888-8888-8888-888888888881", "org-fan-a", true},
		{"88888888-8888-8888-8888-888888888882", "org-fan-b", true},
		{"88888888-8888-8888-8888-888888888883", "org-fan-off", false},
	}
	for _, o := range orgs {
		if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, slug, name, created_by) VALUES ($1, $2, 'x', 'system')`, o.id, o.slug); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO organization_integrations (id, organization_id, kind, enabled, config, updated_by) VALUES (gen_random_uuid(), $1, 'github', $2, '{}'::jsonb, 'x')`, o.id, o.enabled); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO organization_github_installations (id, organization_id, installation_id, account_login, created_by) VALUES (gen_random_uuid(), $1, 42, 'acme', 'x')`, o.id); err != nil {
			t.Fatal(err)
		}
	}
	g := newGHRigWith(t, nil, NewGitHubInstallations(pool), sqlc.New(pool))
	state := func(o string) (held, suspended bool) {
		if err := pool.QueryRow(ctx, `SELECT true, suspended FROM organization_github_installations WHERE organization_id = $1 AND installation_id = 42`, o).Scan(&held, &suspended); err != nil {
			return false, false
		}
		return held, suspended
	}

	b := []byte(`{"action":"suspend","installation":{"id":42}}`)
	if rec := g.post("installation", "d-pg-suspend", b, ghSign(b)); rec.Code != http.StatusOK {
		t.Fatalf("suspend: status %d: %s", rec.Code, rec.Body)
	}
	for _, o := range orgs {
		if held, s := state(o.id); !held || !s {
			t.Errorf("after suspend, %s: held %v suspended %v", o.slug, held, s)
		}
	}
	b = []byte(`{"action":"deleted","installation":{"id":42}}`)
	if rec := g.post("installation", "d-pg-deleted", b, ghSign(b)); rec.Code != http.StatusOK {
		t.Fatalf("deleted: status %d: %s", rec.Code, rec.Body)
	}
	for _, o := range orgs {
		if held, _ := state(o.id); held {
			t.Errorf("after delete, %s: held %v", o.slug, held)
		}
	}
	var done int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM integration_event_seen WHERE kind = 'github' AND done_at IS NOT NULL`).Scan(&done); err != nil || done != 6 {
		t.Errorf("%d deliveries marked done (%v), want 6 (two events, three organizations)", done, err)
	}
}

// The single-installation readers' installation (IMM-3416): the oldest one
// that is not suspended, or the oldest when every one is.
func TestFirstGitHubInstallationPrefersAHealthyOne(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	const org = "99999999-9999-4999-8999-99999999f001"
	if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, slug, name, created_by) VALUES ($1, 'org-first-inst', 'x', 'system')`, org); err != nil {
		t.Fatal(err)
	}
	for _, inst := range []struct {
		id        int64
		suspended bool
		ago       string
	}{{61, true, "3 hours"}, {62, false, "2 hours"}, {63, false, "1 hour"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO organization_github_installations (id, organization_id, installation_id, account_login, suspended, created_by, created_at)
			VALUES (gen_random_uuid(), $1, $2, 'acme', $3, 'x', now() - $4::interval)`, org, inst.id, inst.suspended, inst.ago); err != nil {
			t.Fatal(err)
		}
	}
	q := sqlc.New(pool)
	o := evUUID(org)
	if got, err := q.FirstOrganizationGitHubInstallation(ctx, o); err != nil || got.InstallationID != 62 {
		t.Errorf("first = %d, %v, want 62 (61 is older but suspended)", got.InstallationID, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE organization_github_installations SET suspended = true WHERE organization_id = $1`, org); err != nil {
		t.Fatal(err)
	}
	if got, err := q.FirstOrganizationGitHubInstallation(ctx, o); err != nil || got.InstallationID != 61 {
		t.Errorf("all suspended: first = %d, %v, want the oldest, 61", got.InstallationID, err)
	}
}
