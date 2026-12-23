package server

import (
	"bytes"
	"context"
	"testing"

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
