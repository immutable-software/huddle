package server

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations/linear"
)

// IMM-3371: url and state on a session's linked issue, on the three reads,
// over the real issue store with an in-memory table (never Linear).

// sessLinearDB is the issue table and team links, counting reads.
type sessLinearDB struct {
	mu          sync.Mutex
	rows        map[string]sqlc.LinearIssue
	teams       map[pgtype.UUID][]sqlc.ListProjectLinearTeamsRow
	issueReads  int
	settingRead int
}

func (d *sessLinearDB) ListLinearIssues(_ context.Context, arg sqlc.ListLinearIssuesParams) ([]sqlc.LinearIssue, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.issueReads++
	var out []sqlc.LinearIssue
	for _, id := range arg.Identifiers {
		if r, ok := d.rows[id]; ok && r.OrganizationID == arg.OrganizationID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (d *sessLinearDB) UpsertLinearIssue(context.Context, sqlc.UpsertLinearIssueParams) (int64, error) {
	return 0, nil
}

func (d *sessLinearDB) ListProjectLinearTeams(_ context.Context, p pgtype.UUID) ([]sqlc.ListProjectLinearTeamsRow, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.teams[p], nil
}

var sessLinearNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

// linearFixture wires the rig's session API to the store and a fixture
// session on branch fix/imm-3303-row-data (the issue IMM-3303).
func (rig *activityRig) linearFixture(t *testing.T, st sqlc.LinearIssue, linked bool, settings LinearOrgSettings, connected bool) (*sessLinearDB, string) {
	t.Helper()
	id := rig.rowDataFixture(t)
	pid := mustUUID(t, rig.project)
	org := rig.db.projects[pid].OrganizationID
	db := &sessLinearDB{rows: map[string]sqlc.LinearIssue{}, teams: map[pgtype.UUID][]sqlc.ListProjectLinearTeamsRow{}}
	const team = "11111111-aaaa-4bbb-8ccc-000000000001"
	if linked {
		db.teams[pid] = []sqlc.ListProjectLinearTeamsRow{{OrganizationID: org, TeamID: team, TeamKey: "IMM"}}
	}
	if st.StateType != "" || st.StateName != "" {
		st.OrganizationID, st.Identifier, st.TeamID = org, "IMM-3303", team
		st.Url = "https://evil.example/stored-payload-url"
		st.FetchedAt = pgtype.Timestamptz{Time: sessLinearNow, Valid: true}
		db.rows["IMM-3303"] = st
	}
	store := newLinearIssues(db, &fakeIssueTokens{token: "x"}, nil, zap.NewNop())
	store.now = func() time.Time { return sessLinearNow }
	rig.api.WithLinearIssues(store, func(context.Context, pgtype.UUID) (LinearOrgSettings, bool, error) {
		db.mu.Lock()
		db.settingRead++
		db.mu.Unlock()
		return settings, connected, nil
	})
	return db, id
}

// reads returns the linked issue each route shows for the fixture session.
func (rig *activityRig) linkedIssues(t *testing.T, id string) map[string]*SessionIssue {
	t.Helper()
	out := map[string]*SessionIssue{}
	for _, s := range rig.list(t, "?status=idle") {
		if s.ID == id {
			out["activity"] = s.LinkedIssue
		}
	}
	for _, c := range rig.listProject(t) {
		if c.ID == id {
			out["listing"] = c.LinkedIssue
		}
	}
	rec := rig.do(t, http.MethodGet, convPath(ConversationPath, rig.project, id), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("read = %d: %s", rec.Code, rec.Body)
	}
	var body ConversationOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &body.Body); err != nil {
		t.Fatal(err)
	}
	out["read"] = body.Body.Conversation.LinkedIssue
	return out
}

func started(name string) sqlc.LinearIssue {
	return sqlc.LinearIssue{StateType: "started", StateName: name, LinearUpdatedAt: pgtype.Timestamptz{Time: sessLinearNow.Add(-time.Minute), Valid: true}}
}

func TestLinkedIssueStateOnEveryRoute(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	_, id := rig.linearFixture(t, started("In Progress"), true, LinearOrgSettings{URLKey: "acme"}, true)
	for route, iss := range rig.linkedIssues(t, id) {
		if iss == nil || iss.Key != "IMM-3303" {
			t.Fatalf("%s: linked_issue = %+v", route, iss)
		}
		// Built from the workspace URL key, never the stored payload url.
		if iss.URL != "https://linear.app/acme/issue/IMM-3303" {
			t.Errorf("%s: url = %q", route, iss.URL)
		}
		wantSince := sessLinearNow.Add(-time.Minute).Format(time.RFC3339)
		if iss.State == nil || iss.State.Stage != "in_progress" || iss.State.Name != "In Progress" || iss.State.Since != wantSince {
			t.Errorf("%s: state = %+v, want in_progress / In Progress / %s", route, iss.State, wantSince)
		}
	}
}

func TestLinkedIssueUnknownOmitsStateAndURL(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	_, id := rig.linearFixture(t, sqlc.LinearIssue{}, true, LinearOrgSettings{URLKey: "acme"}, true)
	for route, iss := range rig.linkedIssues(t, id) {
		if iss == nil || iss.Key != "IMM-3303" || iss.URL != "" || iss.State != nil {
			t.Errorf("%s: unknown issue = %+v", route, iss)
		}
	}
}

func TestLinkedIssueUnlinkedTeamOmitsStateAndURL(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	_, id := rig.linearFixture(t, started("In Progress"), false, LinearOrgSettings{URLKey: "acme"}, true)
	for route, iss := range rig.linkedIssues(t, id) {
		if iss == nil || iss.URL != "" || iss.State != nil {
			t.Errorf("%s: unlinked team = %+v", route, iss)
		}
	}
}

func TestLinkedIssueNotConnectedOmitsStateAndURL(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	_, id := rig.linearFixture(t, started("In Progress"), true, LinearOrgSettings{URLKey: "acme"}, false)
	for route, iss := range rig.linkedIssues(t, id) {
		if iss == nil || iss.URL != "" || iss.State != nil {
			t.Errorf("%s: no connection = %+v", route, iss)
		}
	}
}

func TestLinkedIssueStageOverrides(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	// "QA" is started, so in_progress by type; the organization says in_review.
	_, id := rig.linearFixture(t, started("QA"), true, LinearOrgSettings{URLKey: "acme", Overrides: map[string]linear.Stage{"qa": linear.StageInReview}}, true)
	for route, iss := range rig.linkedIssues(t, id) {
		if iss == nil || iss.State == nil || iss.State.Stage != "in_review" || iss.State.Name != "QA" {
			t.Errorf("%s: state = %+v", route, iss)
		}
	}
}

func TestLinkedIssueDoneCarriesSince(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	done := sqlc.LinearIssue{StateType: "completed", StateName: "Done", LinearUpdatedAt: pgtype.Timestamptz{Time: sessLinearNow.Add(-3 * time.Minute), Valid: true}}
	_, id := rig.linearFixture(t, done, true, LinearOrgSettings{URLKey: "acme"}, true)
	iss := rig.linkedIssues(t, id)["read"]
	if iss == nil || iss.State == nil || iss.State.Stage != "done" || iss.State.Since != sessLinearNow.Add(-3*time.Minute).Format(time.RFC3339) {
		t.Errorf("done = %+v", iss)
	}
}

// A workspace URL key that is not a plain slug makes no link.
func TestLinkedIssueURLKeyIsNeverUntrusted(t *testing.T) {
	t.Parallel()
	for _, k := range []string{"", "a/b", "a b", "a?x=1", "../x", "ac\nme"} {
		if u := linearIssueURL(k, "IMM-1"); u != "" {
			t.Errorf("url key %q gave %q", k, u)
		}
	}
	if u := linearIssueURL("acme-co", "IMM-1"); u != "https://linear.app/acme-co/issue/IMM-1" {
		t.Errorf("url = %q", u)
	}
}

// One issue read and one settings read per request, however many sessions the
// page holds.
func TestLinkedIssueStateIsBatchedPerRequest(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	db, id := rig.linearFixture(t, started("In Progress"), true, LinearOrgSettings{URLKey: "acme"}, true)
	// More sessions on other issues of the same project.
	for i, branch := range []string{"fix/imm-1-a", "fix/imm-2-b", "feat/imm-3303-again", "fix/imm-4-c"} {
		sid := rig.stored(t, rig.project, SessionIdle, "claude-test", activityT0.Add(time.Duration(i+1)*time.Second))
		rig.db.mu.Lock()
		rig.db.branches[mustUUID(t, sid)] = branch
		rig.db.mu.Unlock()
	}
	reset := func() {
		db.mu.Lock()
		db.issueReads, db.settingRead = 0, 0
		db.mu.Unlock()
	}
	check := func(route string) {
		db.mu.Lock()
		defer db.mu.Unlock()
		if db.issueReads != 1 || db.settingRead != 1 {
			t.Errorf("%s: issue reads = %d, settings reads = %d, want 1 and 1", route, db.issueReads, db.settingRead)
		}
	}
	reset()
	if n := len(rig.list(t, "?status=idle")); n < 5 {
		t.Fatalf("activity page = %d", n)
	}
	check("activity")
	reset()
	rig.listProject(t)
	check("listing")
	reset()
	rec := rig.do(t, http.MethodGet, convPath(ConversationPath, rig.project, id), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("read = %d", rec.Code)
	}
	check("read")
}
