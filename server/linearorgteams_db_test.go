package server

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
)

// The queries behind the organization's Linear team links card (IMM-3382).
func TestOrganizationLinearTeamQueriesDB(t *testing.T) {
	r := newLIDBRig(t)
	ctx := context.Background()
	r.link(t, r.integ, "team", liTeamIMM, "IMM")
	gh := r.integration(t, r.org, integrations.KindGitHub, true)
	r.link(t, gh, "repository", "123", "acme/app")

	// A second project, and one in another organization.
	p2, _ := newUUID()
	if _, err := r.q.CreateProject(ctx, sqlc.CreateProjectParams{ID: p2, Slug: "li-proj2", Name: "A", CreatedBy: testSub, OrganizationID: r.org}); err != nil {
		t.Fatal(err)
	}
	po, _ := newUUID()
	if _, err := r.q.CreateProject(ctx, sqlc.CreateProjectParams{ID: po, Slug: "li-elsewhere", Name: "Z", CreatedBy: testSub, OrganizationID: r.other}); err != nil {
		t.Fatal(err)
	}
	names, err := r.q.ListOrganizationProjectNames(ctx, r.org)
	if err != nil || len(names) != 2 || names[0].ID != p2 || names[1].ID != r.project {
		t.Fatalf("names = %+v, %v; want the organization's two by name", names, err)
	}
	links, err := r.q.ListOrganizationLinearTeamLinks(ctx, r.org)
	if err != nil || len(links) != 1 || links[0].ProjectID != r.project || links[0].ResourceID != liTeamIMM || links[0].ResourceExternalID != "IMM" {
		t.Fatalf("links = %+v, %v; want the one Linear team link, not the repository", links, err)
	}
	if other, _ := r.q.ListOrganizationLinearTeamLinks(ctx, r.other); len(other) != 0 {
		t.Errorf("another organization read %+v", other)
	}

	session := func(project pgtype.UUID, branch string) {
		id, _ := newUUID()
		if _, err := r.q.CreateSession(ctx, sqlc.CreateSessionParams{ID: id, ProjectID: project, CreatedBy: "u", HarnessKind: LabHarnessClaude, ProviderName: "p", Model: "m", Status: "idle"}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.q.SetSessionBranch(ctx, sqlc.SetSessionBranchParams{SessionID: id, Generation: 1, Branch: branch}); err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range []string{"fix/imm-1-a", "feat/IMM-2", "feat/imm-3-b", "feat/ops-9-x"} {
		session(r.project, b)
	}
	for _, b := range []string{"main", "feat/nokey", "feat/imm-x", "feat/imm-4abc", ""} { // none names a key
		session(r.project, b)
	}
	session(p2, "feat/ops-1")
	session(po, "feat/imm-7") // another organization
	rows, err := r.q.CountOrganizationSessionIssuePrefixes(ctx, r.org)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, row := range rows {
		got[uuidString(row.ProjectID)+"/"+row.Prefix] = row.Sessions
	}
	want := map[string]int64{uuidString(r.project) + "/IMM": 3, uuidString(r.project) + "/OPS": 1, uuidString(p2) + "/OPS": 1}
	if len(got) != len(want) {
		t.Fatalf("counts = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("count %s = %d, want %d (all: %v)", k, got[k], v, got)
		}
	}
}
