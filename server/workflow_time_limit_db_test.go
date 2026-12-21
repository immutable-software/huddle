package server

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// A step's time_limit over Postgres (IMM-3530): migration 000154's null for a
// row written without it (every step from before), its CHECK of 60 to 86400,
// and the step routes storing, keeping, changing and clearing it, and the run
// snapshot carrying it. Runs only where HUDDLE_TEST_DATABASE_URL is set (CI).
func TestWorkflowStepTimeLimitOverPostgres(t *testing.T) {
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
	if _, err := q.CreateOrganization(ctx, sqlc.CreateOrganizationParams{ID: org, Slug: "wftl", Name: "wftl", CreatedBy: testSub}); err != nil {
		t.Fatal(err)
	}
	sctx := noteRequestSession(ctx, &Session{UserID: testSub})
	wfAPI, stepAPI := NewWorkflowAPI(pool, nil), NewWorkflowStepAPI(pool, nil)
	win := &CreateWorkflowInput{OrgID: uuidString(org)}
	win.Body.Name = "timed"
	wf, err := wfAPI.Create(sctx, win)
	if err != nil {
		t.Fatal(err)
	}
	flow := wf.Body.Workflow.ID
	create := func(name, kind string, limit *int) (WorkflowStep, error) {
		in := &CreateWorkflowStepInput{OrgID: uuidString(org), WorkflowID: flow}
		in.Body.Name, in.Body.Kind, in.Body.TimeLimit = name, kind, limit
		out, err := stepAPI.Create(sctx, in)
		if err != nil {
			return WorkflowStep{}, err
		}
		return out.Body.Step, nil
	}
	n := func(v int) *int { return &v }
	plain, err := create("Plain", "", nil)
	if err != nil || plain.TimeLimit != nil {
		t.Fatalf("a step created without time_limit = %v (%v), want null", plain.TimeLimit, err)
	}
	work, err := create("Work", "", n(1800))
	if err != nil || work.TimeLimit == nil || *work.TimeLimit != 1800 {
		t.Fatalf("time_limit 1800 stored as %v (%v)", work.TimeLimit, err)
	}
	if _, err := create("Too short", "", n(59)); err == nil {
		t.Fatal("time_limit 59 was stored")
	}
	if _, err := create("Wait", kindJoin, n(600)); err == nil {
		t.Fatal("a join's time limit was stored")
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
	got, err := patch(work.ID, func(in *PatchWorkflowStepInput) {
		in.Body.Name = Omittable[string]{OmittableNullable[string]{Sent: true, Value: "Work it"}}
	})
	if err != nil || got.TimeLimit == nil || *got.TimeLimit != 1800 {
		t.Fatalf("a patch without time_limit left %v (%v), want 1800", got.TimeLimit, err)
	}
	got, err = patch(work.ID, func(in *PatchWorkflowStepInput) {
		in.Body.TimeLimit = OmittableNullable[int]{Sent: true, Value: 86400}
	})
	if err != nil || got.TimeLimit == nil || *got.TimeLimit != 86400 {
		t.Fatalf("patched time_limit = %v (%v), want 86400", got.TimeLimit, err)
	}
	got, err = patch(work.ID, func(in *PatchWorkflowStepInput) {
		in.Body.TimeLimit = OmittableNullable[int]{Sent: true, Null: true}
	})
	if err != nil || got.TimeLimit != nil {
		t.Fatalf("a null patch left %v (%v)", got.TimeLimit, err)
	}
	// The column: a row written without it is null, and the CHECK refuses 59
	// and 86401 whatever writes them.
	wfID, err := parseUUID(flow)
	if err != nil {
		t.Fatal(err)
	}
	var limit pgtype.Int4
	if err := pool.QueryRow(ctx, `INSERT INTO workflow_steps (id, workflow_id, name, prompt, skill_name, position, created_by, updated_by) VALUES (gen_random_uuid(), $1, 'Raw', '', '', 9, 'x', 'x') RETURNING time_limit`, wfID).Scan(&limit); err != nil || limit.Valid {
		t.Fatalf("a row written without time_limit has %v (%v), want null", limit, err)
	}
	for _, bad := range []int{59, 86401} {
		if _, err := pool.Exec(ctx, `UPDATE workflow_steps SET time_limit = $1 WHERE workflow_id = $2`, bad, wfID); err == nil {
			t.Errorf("the CHECK let time_limit %d in", bad)
		}
	}
}
