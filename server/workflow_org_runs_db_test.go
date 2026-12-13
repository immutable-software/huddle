package server

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The organization's run list over the real test Postgres (IMM-3304): which
// projects' runs it shows, the order by last activity, the cursor, the state
// filter and the current or last step. Runs only where HUDDLE_TEST_DATABASE_URL
// is set (CI).
func TestOrganizationWorkflowRunsOverPostgres(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	newID := func() pgtype.UUID {
		u, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	org, otherOrg := newID(), newID()
	for i, o := range []pgtype.UUID{org, otherOrg} {
		slug := []string{"ow-a", "ow-b"}[i]
		if _, err := q.CreateOrganization(ctx, sqlc.CreateOrganizationParams{ID: o, Slug: slug, Name: slug, CreatedBy: testSub}); err != nil {
			t.Fatal(err)
		}
	}
	mkProject := func(o pgtype.UUID, slug string) pgtype.UUID {
		p := newID()
		if _, err := q.CreateProject(ctx, sqlc.CreateProjectParams{ID: p, Slug: slug, Name: slug, CreatedBy: testSub, OrganizationID: o}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	visible, hidden, foreign := mkProject(org, "ow-visible"), mkProject(org, "ow-hidden"), mkProject(otherOrg, "ow-foreign")
	wf := newID()
	if _, err := q.InsertWorkflow(ctx, sqlc.InsertWorkflowParams{ID: wf, OrganizationID: org, Name: "flow", CreatedBy: testSub}); err != nil {
		t.Fatal(err)
	}
	// The other organization's project needs a workflow of its own
	// organization: InsertWorkflowRun refuses a cross-organization pair.
	wfOther := newID()
	if _, err := q.InsertWorkflow(ctx, sqlc.InsertWorkflowParams{ID: wfOther, OrganizationID: otherOrg, Name: "flow", CreatedBy: testSub}); err != nil {
		t.Fatal(err)
	}
	// mkRun stores a run with the times and status given. A final run needs
	// finished_at (workflow_runs_final_check), so the helper sets it with the
	// status.
	mkRun := func(project pgtype.UUID, status, created, updated string) pgtype.UUID {
		id := newID()
		w := wf
		if project == foreign {
			w = wfOther
		}
		if _, err := q.InsertWorkflowRun(ctx, sqlc.InsertWorkflowRunParams{ID: id, ProjectID: project, WorkflowID: w, Inputs: []byte(`{}`), Snapshot: []byte(`{}`), StartedBy: testSub}); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE workflow_runs SET status = $2, created_at = $3::timestamptz, updated_at = $4::timestamptz,
			finished_at = CASE WHEN $2 IN ('finished', 'failed', 'cancelled') THEN $4::timestamptz END WHERE id = $1`, id, status, created, updated); err != nil {
			t.Fatal(err)
		}
		return id
	}
	mkStep := func(run pgtype.UUID, seq int, name, status, at string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO workflow_run_steps (id, run_id, seq, step_id, step_name, status, created_at, started_at, finished_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7::timestamptz, $7::timestamptz, CASE WHEN $6 IN ('finished', 'failed', 'cancelled') THEN $7::timestamptz END)`,
			newID(), run, seq, newID(), name, status, at); err != nil {
			t.Fatal(err)
		}
	}
	// running: its newest step changed last (13:00), the current step is the open one.
	running := mkRun(visible, "running", "2026-12-01 08:00+00", "2026-12-01 08:00+00")
	mkStep(running, 0, "fetch", "finished", "2026-12-01 09:00+00")
	mkStep(running, 1, "load", "running", "2026-12-01 13:00+00")
	// finished: the run's own change (12:00) is later than its last step (11:30).
	finished := mkRun(visible, "finished", "2026-12-01 07:00+00", "2026-12-01 12:00+00")
	mkStep(finished, 0, "first", "finished", "2026-12-01 10:00+00")
	mkStep(finished, 1, "last", "finished", "2026-12-01 11:30+00")
	// failed: no step at all, so its activity is the run's own.
	failed := mkRun(visible, "failed", "2026-12-01 09:00+00", "2026-12-01 09:00+00")
	// A run of a project the caller may not read, and of another organization,
	// both newer than everything: neither may show.
	mkRun(hidden, "running", "2026-12-02 00:00+00", "2026-12-02 00:00+00")
	mkRun(foreign, "running", "2026-12-02 00:00+00", "2026-12-02 00:00+00")

	sctx := noteRequestSession(ctx, &Session{UserID: testSub})
	api := NewWorkflowRunAPI(pool, nil).WithPermissionCheck(func(_ context.Context, _ string, project pgtype.UUID, p Permission) bool {
		return p == workflowRunsRead && project == visible
	})
	list := func(in OrganizationWorkflowRunsInput) *OrganizationWorkflowRunsOutput {
		t.Helper()
		if in.Organization == "" {
			in.Organization = uuidString(org)
		}
		out, err := api.ListOrganizationRuns(sctx, &in)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ids := func(out *OrganizationWorkflowRunsOutput) []string {
		got := []string{}
		for _, r := range out.Body.Runs {
			got = append(got, r.RunID)
		}
		return got
	}
	same := func(got []string, want ...pgtype.UUID) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range want {
			if got[i] != uuidString(want[i]) {
				return false
			}
		}
		return true
	}

	// Visibility and order by last activity: the hidden and foreign runs, though
	// newest, are absent. The organization may be named by slug too.
	for _, ref := range []string{uuidString(org), "ow-a"} {
		out := list(OrganizationWorkflowRunsInput{Organization: ref})
		if got := ids(out); !same(got, running, finished, failed) {
			t.Fatalf("runs of %s = %v, want running, finished, failed", ref, got)
		}
	}
	out := list(OrganizationWorkflowRunsInput{})
	r0, r1, r2 := out.Body.Runs[0], out.Body.Runs[1], out.Body.Runs[2]
	if r0.ProjectSlug != "ow-visible" || r0.ProjectID != uuidString(visible) || r0.WorkflowName != "flow" || r0.WorkflowID != uuidString(wf) || r0.State != "running" {
		t.Errorf("first row = %+v", r0)
	}
	// Current step: the open one; last step for a finished run; none without steps.
	if r0.StepName != "load" || r0.StepStatus != "running" {
		t.Errorf("running run's step = %q %q, want load running", r0.StepName, r0.StepStatus)
	}
	if r1.StepName != "last" || r1.StepStatus != "finished" || r1.State != "finished" {
		t.Errorf("finished run's step = %q %q (%s), want last finished", r1.StepName, r1.StepStatus, r1.State)
	}
	if r2.StepName != "" || r2.StepStatus != "" || r2.State != "failed" {
		t.Errorf("failed run without steps has step %q %q", r2.StepName, r2.StepStatus)
	}
	if got := r0.LastActivityAt.UTC().Format("15:04"); got != "13:00" {
		t.Errorf("running run last activity = %s, want 13:00", got)
	}
	if got := r1.LastActivityAt.UTC().Format("15:04"); got != "12:00" {
		t.Errorf("finished run last activity = %s, want 12:00 (the run's own change is later than its step's)", got)
	}
	if got := r1.StartedAt.UTC().Format("15:04"); got != "07:00" {
		t.Errorf("finished run started_at = %s, want 07:00", got)
	}

	// The cursor pages without a skip or a repeat, and the last page has none.
	p1 := list(OrganizationWorkflowRunsInput{Limit: 2})
	if !same(ids(p1), running, finished) || p1.Body.NextCursor == "" {
		t.Fatalf("page 1 = %v next %q, want running, finished and a cursor", ids(p1), p1.Body.NextCursor)
	}
	p2 := list(OrganizationWorkflowRunsInput{Limit: 2, Cursor: p1.Body.NextCursor})
	if !same(ids(p2), failed) || p2.Body.NextCursor != "" {
		t.Fatalf("page 2 = %v next %q, want failed and no cursor", ids(p2), p2.Body.NextCursor)
	}
	if _, err := api.ListOrganizationRuns(sctx, &OrganizationWorkflowRunsInput{Organization: "ow-a", Cursor: "nonsense"}); err == nil {
		t.Error("a cursor this API did not return was accepted")
	}

	// The state filter, and the project filter on a project the caller may not read.
	if got := ids(list(OrganizationWorkflowRunsInput{State: "failed"})); !same(got, failed) {
		t.Errorf("state failed = %v, want only the failed run", got)
	}
	if got := ids(list(OrganizationWorkflowRunsInput{State: "waiting"})); len(got) != 0 {
		t.Errorf("state waiting = %v, want none", got)
	}
	if got := ids(list(OrganizationWorkflowRunsInput{Project: "ow-visible"})); len(got) != 3 {
		t.Errorf("project filter on the visible project = %v, want 3", got)
	}
	if got := ids(list(OrganizationWorkflowRunsInput{Project: "ow-hidden"})); len(got) != 0 {
		t.Errorf("project filter on a project the caller cannot read = %v, want none", got)
	}
	if got := ids(list(OrganizationWorkflowRunsInput{Project: uuidString(foreign)})); len(got) != 0 {
		t.Errorf("project filter on another organization's project = %v, want none", got)
	}

	// An organization that does not exist, and one the caller reads no runs in,
	// are the same empty list.
	if got := ids(list(OrganizationWorkflowRunsInput{Organization: "no-such-org"})); len(got) != 0 {
		t.Errorf("unknown organization = %v, want none", got)
	}
	if got := ids(list(OrganizationWorkflowRunsInput{Organization: uuidString(otherOrg)})); len(got) != 0 {
		t.Errorf("an organization with no readable project = %v, want none", got)
	}

	// pinned: only the caller's own pins show, on the rows of the page they pin.
	if out := list(OrganizationWorkflowRunsInput{}); out.Body.Runs[0].Pinned || out.Body.Runs[1].Pinned {
		t.Fatalf("runs pinned before any pin: %+v", out.Body.Runs)
	}
	if err := q.PinWorkflowRun(ctx, sqlc.PinWorkflowRunParams{UserID: testSub, WorkflowRunID: finished}); err != nil {
		t.Fatal(err)
	}
	if err := q.PinWorkflowRun(ctx, sqlc.PinWorkflowRunParams{UserID: "someone-else", WorkflowRunID: failed}); err != nil {
		t.Fatal(err)
	}
	pinnedOf := func(out *OrganizationWorkflowRunsOutput) map[string]bool {
		got := map[string]bool{}
		for _, r := range out.Body.Runs {
			got[r.RunID] = r.Pinned
		}
		return got
	}
	got := pinnedOf(list(OrganizationWorkflowRunsInput{}))
	if got[uuidString(running)] || !got[uuidString(finished)] || got[uuidString(failed)] {
		t.Errorf("pinned flags = %v, want only the finished run pinned by the caller", got)
	}
	otherCtx := noteRequestSession(ctx, &Session{UserID: "someone-else"})
	outOther, err := api.ListOrganizationRuns(otherCtx, &OrganizationWorkflowRunsInput{Organization: uuidString(org)})
	if err != nil {
		t.Fatal(err)
	}
	if got := pinnedOf(outOther); got[uuidString(finished)] || !got[uuidString(failed)] {
		t.Errorf("another person's pins = %v, want only the failed run pinned by them", got)
	}
}
