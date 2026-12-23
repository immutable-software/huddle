package server

import (
	"bytes"
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The organization secrets API over the real test Postgres (IMM-3572): the
// migration's table and checks, the audit constraints and the cascade when
// the organization goes. Runs only where HUDDLE_TEST_DATABASE_URL is set (CI).
func TestOrganizationSecretsOverPostgres(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	org, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.CreateOrganization(ctx, sqlc.CreateOrganizationParams{ID: org, Slug: "secrets-org", Name: "secrets-org", CreatedBy: testSub}); err != nil {
		t.Fatal(err)
	}
	a := NewOrganizationSecretAPI(pool, testBox(t), allowAll{}, nil)
	sctx := noteRequestSession(ctx, &Session{UserID: testSub})
	oid := uuidString(org)

	set := func(name, value string) *SetOrganizationSecretOutput {
		t.Helper()
		in := &SetOrganizationSecretInput{OrgID: oid, Name: name}
		in.Body.Value = value
		out, err := a.Set(sctx, in)
		if err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
		return out
	}
	if out := set("TV_URL", secretValue); !out.Body.Created || out.Body.Secret.CreatedAt.IsZero() {
		t.Errorf("first set = %+v", out.Body)
	}
	if out := set("TV_URL", secretValue+"-2"); out.Body.Created {
		t.Error("the second set of a name was not a replace")
	}
	var raw []byte
	if err := pool.QueryRow(ctx, "SELECT value_ciphertext FROM organization_secrets WHERE organization_id = $1 AND name = 'TV_URL'", org).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(secretValue)) {
		t.Error("value_ciphertext holds the plain value")
	}
	env, err := a.OpenValues(ctx, org)
	if err != nil || env["TV_URL"] != secretValue+"-2" {
		t.Fatalf("OpenValues = %v, %v", env, err)
	}
	names, err := a.List(sctx, &OrganizationSecretsInput{OrgID: oid})
	if err != nil || len(names.Body.Secrets) != 1 || names.Body.Secrets[0].Name != "TV_URL" {
		t.Fatalf("list = %+v, %v", names, err)
	}

	// The audit rows are the organization's, names only.
	rows, err := pool.Query(ctx, "SELECT action || ' ' || subject FROM organization_audit_events WHERE organization_id = $1 AND kind = 'secret' ORDER BY at, action", org)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	rows.Close()
	if len(got) != 2 {
		t.Errorf("audit = %q, want a set and a replace of TV_URL", got)
	}

	// The migration's checks beneath the API's.
	if _, err := pool.Exec(ctx, "INSERT INTO organization_secrets (id, organization_id, name, value_ciphertext, created_by, updated_by) VALUES (gen_random_uuid(), $1, 'lower', '\\x00', 'x', 'x')", org); err == nil {
		t.Error("the table took a lower-case name")
	}
	if _, err := pool.Exec(ctx, "INSERT INTO organization_secrets (id, organization_id, name, value_ciphertext, created_by, updated_by) VALUES (gen_random_uuid(), $1, 'TV_URL', '\\x00', 'x', 'x')", org); err == nil {
		t.Error("the table took a duplicate name")
	}

	// The rows go with the organization; its audit rows too.
	if _, err := pool.Exec(ctx, "DELETE FROM organizations WHERE id = $1", org); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"organization_secrets", "organization_audit_events"} {
		var n int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE organization_id = $1", org).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s keeps %d rows of a deleted organization", table, n)
		}
	}
	in := &SetOrganizationSecretInput{OrgID: oid, Name: "X_URL"}
	in.Body.Value = secretValue
	if _, err := a.Set(sctx, in); err == nil {
		t.Error("set in a deleted organization succeeded")
	}
}

// TestOrganizationSecretsReachLaunchOverPostgres: an org secret reaches a
// project of the organization through LaunchEnv, a project secret of the
// same name wins, and a project of another organization gets none (IMM-3573).
func TestOrganizationSecretsReachLaunchOverPostgres(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	box := testBox(t)
	mk := func(slug string) (pgtype.UUID, pgtype.UUID) {
		org, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := q.CreateOrganization(ctx, sqlc.CreateOrganizationParams{ID: org, Slug: slug, Name: slug, CreatedBy: testSub}); err != nil {
			t.Fatal(err)
		}
		proj, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO projects (id, slug, name, created_by, restrict_providers, organization_id) VALUES ($1, $2, $2, $3, false, $4)", proj, slug+"-p", testSub, org); err != nil {
			t.Fatal(err)
		}
		return org, proj
	}
	orgA, projA := mk("launch-org-a")
	_, projB := mk("launch-org-b")
	oa := NewOrganizationSecretAPI(pool, box, allowAll{}, nil)
	pa := NewProjectSecretAPI(pool, box, allowAll{}, nil)
	sctx := noteRequestSession(ctx, &Session{UserID: testSub})
	for name, value := range map[string]string{"ORG_ONLY": secretValue, "CLASH": secretValue + "-org"} {
		in := &SetOrganizationSecretInput{OrgID: uuidString(orgA), Name: name}
		in.Body.Value = value
		if _, err := oa.Set(sctx, in); err != nil {
			t.Fatal(err)
		}
	}
	in := &SetProjectSecretInput{ProjectID: uuidString(projA), Name: "CLASH"}
	in.Body.Value = secretValue + "-project"
	if _, err := pa.Set(sctx, in); err != nil {
		t.Fatal(err)
	}
	env, err := pa.LaunchEnv(ctx, projA)
	if err != nil || env["ORG_ONLY"] != secretValue || env["CLASH"] != secretValue+"-project" || len(env) != 2 {
		t.Fatalf("project A env = %v, %v", keysOf(env), err)
	}
	if envB, err := pa.LaunchEnv(ctx, projB); err != nil || len(envB) != 0 {
		t.Fatalf("project B env = %v, %v, want none", keysOf(envB), err)
	}
}
