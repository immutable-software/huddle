package server

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
)

// The linear_issues queries (IMM-3370) over the real test Postgres, and the
// store end to end with the fake Linear. Never the real Linear API.

type liDBRig struct {
	q       *sqlc.Queries
	org     pgtype.UUID
	other   pgtype.UUID
	project pgtype.UUID
	integ   pgtype.UUID
}

func newLIDBRig(t *testing.T) *liDBRig {
	t.Helper()
	pool := testDBPool(t)
	ctx := context.Background()
	r := &liDBRig{q: sqlc.New(pool)}
	for i, slug := range []string{"li-org", "li-other"} {
		id, _ := newUUID()
		if _, err := r.q.CreateOrganization(ctx, sqlc.CreateOrganizationParams{ID: id, Slug: slug, Name: slug, CreatedBy: testSub}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			r.org = id
		} else {
			r.other = id
		}
	}
	r.project, _ = newUUID()
	if _, err := r.q.CreateProject(ctx, sqlc.CreateProjectParams{ID: r.project, Slug: "li-proj", Name: "P", CreatedBy: testSub, OrganizationID: r.org}); err != nil {
		t.Fatal(err)
	}
	r.integ = r.integration(t, r.org, integrations.KindLinear, true)
	return r
}

func (r *liDBRig) integration(t *testing.T, org pgtype.UUID, kind string, enabled bool) pgtype.UUID {
	t.Helper()
	id, _ := newUUID()
	row, err := r.q.UpsertOrganizationIntegration(context.Background(), sqlc.UpsertOrganizationIntegrationParams{ID: id, OrganizationID: org, Kind: kind,
		Enabled: enabled, Config: []byte(`{}`), SecretsVersion: 1, UpdatedBy: testSub})
	if err != nil {
		t.Fatal(err)
	}
	return row.ID
}

func (r *liDBRig) link(t *testing.T, integ pgtype.UUID, kind, id, ext string) {
	t.Helper()
	lid, _ := newUUID()
	if _, err := r.q.InsertProjectIntegrationLink(context.Background(), sqlc.InsertProjectIntegrationLinkParams{ID: lid, ProjectID: r.project,
		IntegrationID: integ, ResourceKind: kind, ResourceID: id, ResourceLabel: ext + " team", CreatedBy: testSub, ResourceExternalID: ext}); err != nil {
		t.Fatal(err)
	}
}

func liUpsert(org pgtype.UUID, key, state string, updated time.Time) sqlc.UpsertLinearIssueParams {
	return sqlc.UpsertLinearIssueParams{OrganizationID: org, Identifier: key, IssueID: "issue-" + key, TeamID: liTeamIMM, StateID: "s-" + state,
		StateName: state, StateType: "started", Url: "https://linear.app/acme/issue/" + key, LinearUpdatedAt: pgtype.Timestamptz{Time: updated, Valid: true}}
}

func TestLinearIssuesQueriesDB(t *testing.T) {
	r := newLIDBRig(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
	if n, err := r.q.UpsertLinearIssue(ctx, liUpsert(r.org, "IMM-1", "In Progress", t0)); err != nil || n != 1 {
		t.Fatalf("insert: %d, %v", n, err)
	}
	// An older answer changes nothing; a newer one applies.
	if n, err := r.q.UpsertLinearIssue(ctx, liUpsert(r.org, "IMM-1", "Todo", t0.Add(-time.Minute))); err != nil || n != 0 {
		t.Fatalf("older: %d, %v", n, err)
	}
	if n, err := r.q.UpsertLinearIssue(ctx, liUpsert(r.org, "IMM-1", "In Review", t0.Add(time.Minute))); err != nil || n != 1 {
		t.Fatalf("newer: %d, %v", n, err)
	}
	// An equal one applies too, and marks the row fetched again.
	if n, err := r.q.UpsertLinearIssue(ctx, liUpsert(r.org, "IMM-1", "In Review", t0.Add(time.Minute))); err != nil || n != 1 {
		t.Fatalf("equal: %d, %v", n, err)
	}
	rows, err := r.q.ListLinearIssues(ctx, sqlc.ListLinearIssuesParams{OrganizationID: r.org, Identifiers: []string{"IMM-1", "IMM-2"}})
	if err != nil || len(rows) != 1 {
		t.Fatalf("list = %+v, %v", rows, err)
	}
	if got := rows[0]; got.StateName != "In Review" || got.TeamID != liTeamIMM || got.Url != "https://linear.app/acme/issue/IMM-1" || !got.FetchedAt.Valid {
		t.Errorf("row = %+v", got)
	}
	// Another organization sees none of it.
	if rows, _ := r.q.ListLinearIssues(ctx, sqlc.ListLinearIssuesParams{OrganizationID: r.other, Identifiers: []string{"IMM-1"}}); len(rows) != 0 {
		t.Errorf("another organization read %d rows", len(rows))
	}
	// The table refuses what Linear never sends.
	for _, bad := range []sqlc.UpsertLinearIssueParams{
		liUpsert(r.org, "imm-2", "Todo", t0),
		func() sqlc.UpsertLinearIssueParams {
			p := liUpsert(r.org, "IMM-3", "Todo", t0)
			p.Url = "https://evil.example/IMM-3"
			return p
		}(),
		func() sqlc.UpsertLinearIssueParams {
			p := liUpsert(r.org, "IMM-4", "Todo", t0)
			p.TeamID = ""
			return p
		}(),
	} {
		if _, err := r.q.UpsertLinearIssue(ctx, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestListProjectLinearTeamsDB(t *testing.T) {
	r := newLIDBRig(t)
	ctx := context.Background()
	r.link(t, r.integ, "team", liTeamOPS, "OPS")
	r.link(t, r.integ, "team", liTeamIMM, "IMM")
	// A GitHub repository link is not a Linear team.
	gh := r.integration(t, r.org, integrations.KindGitHub, true)
	r.link(t, gh, "repository", "123", "acme/app")
	teams, err := r.q.ListProjectLinearTeams(ctx, r.project)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(teams); len(teams) != 2 || teams[0].TeamKey != "IMM" || teams[0].TeamID != liTeamIMM || teams[1].TeamKey != "OPS" || teams[0].OrganizationID != r.org {
		t.Fatalf("teams = %s", got)
	}
	// A turned-off Linear row links nothing.
	if _, err := r.q.UpsertOrganizationIntegration(ctx, sqlc.UpsertOrganizationIntegrationParams{ID: r.integ, OrganizationID: r.org, Kind: integrations.KindLinear,
		Enabled: false, Config: []byte(`{}`), SecretsVersion: 1, UpdatedBy: testSub}); err != nil {
		t.Fatal(err)
	}
	if teams, _ := r.q.ListProjectLinearTeams(ctx, r.project); len(teams) != 0 {
		t.Errorf("a disabled integration still links %d teams", len(teams))
	}
}

func TestLinearIssuesStoreDB(t *testing.T) {
	r := newLIDBRig(t)
	r.link(t, r.integ, "team", liTeamIMM, "IMM")
	lin := newFakeLinearAPI(t)
	lin.issues = func(w http.ResponseWriter, _ []byte) {
		_, _ = fmt.Fprintf(w, `{"data":{"issues":{"nodes":[{"id":"i-7","identifier":"IMM-7","url":"https://linear.app/acme/issue/IMM-7","updatedAt":"2026-12-14T11:00:00Z","team":{"id":"%s","key":"IMM"},"state":{"id":"s-1","name":"Blocked","type":"started"}}]}}}`, liTeamIMM)
	}
	l := newLinearIssues(r.q, &fakeIssueTokens{token: fakeLinearAccess + "-1"}, lin.client(), nil)
	stop := l.Start(context.Background())
	defer stop()
	ctx := context.Background()
	got, err := l.Lookup(ctx, r.org, r.project, []string{"IMM-7", "OPS-1"})
	if err != nil || len(got) != 0 {
		t.Fatalf("first read = %v, %v; want nothing yet", got, err)
	}
	l.wg.Wait()
	got, err = l.Lookup(ctx, r.org, r.project, []string{"IMM-7", "OPS-1"})
	if err != nil {
		t.Fatal(err)
	}
	if iss, ok := got["IMM-7"]; !ok || iss.StateName != "Blocked" || iss.Stale || len(got) != 1 {
		t.Errorf("second read = %+v", got)
	}
	if lin.count("/graphql") != 1 {
		t.Errorf("graphql calls = %d, want 1", lin.count("/graphql"))
	}
}
