package server

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// A step's max_runs over Postgres (IMM-3526): migration 000151's default of 3
// for a row written without it (every step from before), its CHECK of 1 to
// 20, and the step routes storing, keeping and changing it. Runs only where
// HUDDLE_TEST_DATABASE_URL is set (CI).
func TestWorkflowStepMaxRunsOverPostgres(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	id := func() pgtype.UUID {
		u, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	org := id()
	if _, err := q.CreateOrganization(ctx, sqlc.CreateOrganizationParams{ID: org, Slug: "wfmr", Name: "wfmr", CreatedBy: testSub}); err != nil {
		t.Fatal(err)
	}
	sctx := noteRequestSession(ctx, &Session{UserID: testSub})
	wfAPI, stepAPI := NewWorkflowAPI(pool, nil), NewWorkflowStepAPI(pool, nil)
	win := &CreateWorkflowInput{OrgID: uuidString(org)}
	win.Body.Name = "loops"
	wf, err := wfAPI.Create(sctx, win)
	if err != nil {
		t.Fatal(err)
	}
	flow := wf.Body.Workflow.ID
	create := func(name string, runs int) (WorkflowStep, error) {
		in := &CreateWorkflowStepInput{OrgID: uuidString(org), WorkflowID: flow}
		in.Body.Name, in.Body.MaxRuns = name, runs
		out, err := stepAPI.Create(sctx, in)
		if err != nil {
			return WorkflowStep{}, err
		}
		return out.Body.Step, nil
	}
	plain, err := create("Plain", 0)
	if err != nil || plain.MaxRuns != 3 {
		t.Fatalf("a step created without max_runs = %d (%v), want 3", plain.MaxRuns, err)
	}
	review, err := create("Review", 7)
	if err != nil || review.MaxRuns != 7 {
		t.Fatalf("max_runs 7 stored as %d (%v)", review.MaxRuns, err)
	}
	if _, err := create("Too many", 21); err == nil {
		t.Fatal("max_runs 21 was stored")
	}
	patch := func(stepID string, f func(in *PatchWorkflowStepInput)) (WorkflowStep, error) {
		in := &PatchWorkflowStepInput{OrgID: uuidString(org), WorkflowID: flow, StepID: stepID}
		f(in)
		out, err := stepAPI.Patch(sctx, in)
		if err != nil {
			return WorkflowStep{}, err
		}
		return out.Body.Step, nil
	}
	got, err := patch(review.ID, func(in *PatchWorkflowStepInput) {
		in.Body.Name = Omittable[string]{OmittableNullable[string]{Sent: true, Value: "Review it"}}
	})
	if err != nil || got.MaxRuns != 7 {
		t.Fatalf("a patch without max_runs left %d (%v), want 7", got.MaxRuns, err)
	}
	got, err = patch(review.ID, func(in *PatchWorkflowStepInput) {
		in.Body.MaxRuns = Omittable[int]{OmittableNullable[int]{Sent: true, Value: 20}}
	})
	if err != nil || got.MaxRuns != 20 {
		t.Fatalf("patched max_runs = %d (%v), want 20", got.MaxRuns, err)
	}
	// The column: a row written without it (as before the migration) is 3, and
	// the CHECK refuses 0 and 21 whatever writes them.
	wfID, err := parseUUID(flow)
	if err != nil {
		t.Fatal(err)
	}
	var runs int16
	if err := pool.QueryRow(ctx, `INSERT INTO workflow_steps (id, workflow_id, name, prompt, skill_name, position, created_by, updated_by) VALUES (gen_random_uuid(), $1, 'Raw', '', '', 9, 'x', 'x') RETURNING max_runs`, wfID).Scan(&runs); err != nil || runs != 3 {
		t.Fatalf("a row written without max_runs has %d (%v), want 3", runs, err)
	}
	for _, bad := range []int{0, 21} {
		if _, err := pool.Exec(ctx, `UPDATE workflow_steps SET max_runs = $1 WHERE workflow_id = $2`, bad, wfID); err == nil {
			t.Errorf("the CHECK let max_runs %d in", bad)
		}
	}
}
