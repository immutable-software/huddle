package db

import (
	"context"
	"testing"
)

// Migration 000157 (IMM-3624): a header's value may be a secret reference
// (secret_name), and every project server on auth_kind header becomes
// auth_kind none with one secret header of the same name naming the same
// secret, so it sends the same request. An organization or install header
// server is left to the server's start-up move (it needs the key to re-seal).
// Runs only where HUDDLE_TEST_DATABASE_URL is set (CI).
func TestMCPServerHeaderSecretRefsMigration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool, n := migrateBefore(t, "000157")
	if n < 140 {
		t.Fatalf("%d migrations before 000157, want at least 140; the control is broken", n)
	}
	sigBefore := schemaSignature(t, pool)
	exec := func(sql string, args ...any) error {
		_, err := pool.Exec(ctx, sql, args...)
		return err
	}
	must := func(sql string, args ...any) {
		t.Helper()
		if err := exec(sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	seedDefaultOrganization(t, pool)
	must(`INSERT INTO organizations (id, slug, name, created_by) VALUES ($1, 'org-a', 'A', 'u1')`, tierOrgA)
	must(`INSERT INTO projects (id, slug, name, created_by, restrict_providers, organization_id) VALUES ($1, 'pa', 'P', 'u1', false, $2)`, tierProjA, tierOrgA)
	const (
		projHdr  = "eeeeeeee-eeee-4eee-8eee-eeeeeeeee101"
		projNone = "eeeeeeee-eeee-4eee-8eee-eeeeeeeee102"
		orgHdr   = "eeeeeeee-eeee-4eee-8eee-eeeeeeeee103"
	)
	must(`INSERT INTO project_mcp_servers (id, project_id, name, url, auth_kind, header_name, header_secret_name, created_by, updated_by)
		VALUES ($1, $2, 'projhdr', 'https://x.example.com/mcp', 'header', 'X-Api-Key', 'MCP_KEY', 'u1', 'u2')`, projHdr, tierProjA)
	must(`INSERT INTO project_mcp_servers (id, project_id, name, url, auth_kind, created_by, updated_by)
		VALUES ($1, $2, 'projnone', 'https://x.example.com/mcp', 'none', 'u1', 'u1')`, projNone, tierProjA)
	must(`INSERT INTO project_mcp_servers (id, organization_id, name, url, auth_kind, header_name, created_by, updated_by)
		VALUES ($1, $2, 'orghdr', 'https://x.example.com/mcp', 'header', 'X-Org-Key', 'u1', 'u1')`, orgHdr, tierOrgA)
	must(`INSERT INTO mcp_server_header_secrets (server_id, value_ciphertext, updated_by) VALUES ($1, '\x01', 'u1')`, orgHdr)
	up := migrationSection(t, "000157_mcp_server_header_secret_refs.sql", true)
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatalf("up: %v", err)
	}
	sigAfter := schemaSignature(t, pool)

	// The project header server: none now, its credential one secret header.
	var kind string
	var hname, hsecret *string
	if err := pool.QueryRow(ctx, `SELECT auth_kind, header_name, header_secret_name FROM project_mcp_servers WHERE id = $1`, projHdr).Scan(&kind, &hname, &hsecret); err != nil {
		t.Fatal(err)
	}
	if kind != "none" || hname != nil || hsecret != nil {
		t.Errorf("project header server after up: %s %v %v", kind, hname, hsecret)
	}
	var pos int
	var name, by string
	var secret, plain *string
	var sealed []byte
	if err := pool.QueryRow(ctx, `SELECT position, name, secret_name, plain_value, value_ciphertext, updated_by FROM mcp_server_headers WHERE server_id = $1`, projHdr).
		Scan(&pos, &name, &secret, &plain, &sealed, &by); err != nil {
		t.Fatalf("the migrated header: %v", err)
	}
	if pos != 0 || name != "X-Api-Key" || secret == nil || *secret != "MCP_KEY" || plain != nil || sealed != nil || by != "u2" {
		t.Errorf("migrated header = %d %s %v %v %v %s", pos, name, secret, plain, sealed, by)
	}
	// Others are untouched: a none server gets no header, and an organization
	// header server keeps its kind and its sealed row for the start-up move.
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mcp_server_headers WHERE server_id = ANY($1::uuid[])`, []string{projNone, orgHdr}).Scan(&count); err != nil || count != 0 {
		t.Errorf("%d headers on servers that had none to move (%v)", count, err)
	}
	if err := pool.QueryRow(ctx, `SELECT auth_kind FROM project_mcp_servers WHERE id = $1`, orgHdr).Scan(&kind); err != nil || kind != "header" {
		t.Errorf("organization header server: %s %v", kind, err)
	}
	// A header holds exactly one of a plain value, a sealed value and a reference.
	ins := func(pos int, cols, vals string) error {
		return exec(`INSERT INTO mcp_server_headers (server_id, position, name, `+cols+`, updated_by) VALUES ($1, $2::int, 'X-H'||$2::text, `+vals+`, 'u1')`, projNone, pos)
	}
	for name, err := range map[string]error{
		"a reference and a plain value": ins(1, "secret_name, plain_value", "'K', 'v'"),
		"a reference and a sealed one":  ins(2, "secret_name, value_ciphertext", `'K', '\x01'`),
		"an empty reference":            ins(3, "secret_name", "''"),
	} {
		if err == nil {
			t.Errorf("the table took %s", name)
		}
	}
	if err := ins(4, "secret_name", "'K'"); err != nil {
		t.Errorf("a reference alone: %v", err)
	}
	must(`DELETE FROM mcp_server_headers WHERE server_id = $1`, projNone)

	// Down: the project server is a header server again; the schema is 000156's.
	if _, err := pool.Exec(ctx, migrationSection(t, "000157_mcp_server_header_secret_refs.sql", false)); err != nil {
		t.Fatalf("down: %v", err)
	}
	if diff := signatureDiff(sigBefore, schemaSignature(t, pool)); diff != "" {
		t.Errorf("the down migration left a different schema than before:\n%s", diff)
	}
	if err := pool.QueryRow(ctx, `SELECT auth_kind, header_name, header_secret_name FROM project_mcp_servers WHERE id = $1`, projHdr).Scan(&kind, &hname, &hsecret); err != nil {
		t.Fatal(err)
	}
	if kind != "header" || hname == nil || *hname != "X-Api-Key" || hsecret == nil || *hsecret != "MCP_KEY" {
		t.Errorf("project header server after down: %s %v %v", kind, hname, hsecret)
	}
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if diff := signatureDiff(sigAfter, schemaSignature(t, pool)); diff != "" {
		t.Errorf("up after down left a different schema than the first up:\n%s", diff)
	}
}
