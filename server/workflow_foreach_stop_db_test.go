package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// A for-each's stop answer over Postgres (IMM-3525): the engine stops at the
// item that ends on it, and the routes store the column under its CHECK.
// workflow_foreach_stop_test.go runs the scenarios in memory.

func TestForEachStopAnswerOverPostgres(t *testing.T) {
	t.Parallel()
	var w atomic.Int32
	script := dbIDs("a", "b", "c", "d")
	f := newEngineFix(t, func(l StepLaunch) StepResult {
		if strings.HasSuffix(l.Title, "W") && w.Add(1) == 2 {
			return answerWith("Done")
		}
		return script(l)
	})
	top := stopFlow(1, "done")
	id := f.insertRun(top, nil, RunPending)
	f.run(id)
	okRun(t, f.get(id), RunFinished)
	eq(t, f.trail(id), []string{"Split:finished:Any", "Each:finished:Any", "After:finished:Any"})
	var n int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM workflow_runs WHERE parent_run_id = $1`, id).Scan(&n); err != nil || n != 2 {
		t.Fatalf("%d children, want 2: %v", n, err)
	}
	var raw []byte
	if err := f.pool.QueryRow(f.ctx, `SELECT output FROM workflow_run_steps WHERE run_id = $1 AND step_name = 'Each'`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var o struct {
		Output struct {
			Stopped   bool   `json:"stopped"`
			StoppedAt int    `json:"stopped_at"`
			StoppedOn string `json:"stopped_on"`
			Finished  int    `json:"finished"`
			Skipped   int    `json:"skipped"`
		} `json:"output"`
	}
	if err := json.Unmarshal(raw, &o); err != nil || !o.Output.Stopped || o.Output.StoppedAt != 1 || o.Output.StoppedOn != "Done" || o.Output.Finished != 2 || o.Output.Skipped != 2 {
		t.Fatalf("output %s: %v", raw, err)
	}
}

// The routes store stop_answer on a for-each, and the CHECK refuses it on any
// other kind for any other writer.
func TestWorkflowStepStopAnswerOverPostgres(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	org, _ := newUUID()
	if _, err := q.CreateOrganization(ctx, sqlc.CreateOrganizationParams{ID: org, Slug: "wfstop-a", Name: "wfstop-a", CreatedBy: testSub}); err != nil {
		t.Fatal(err)
	}
	sctx := noteRequestSession(ctx, &Session{UserID: testSub})
	wfAPI, api := NewWorkflowAPI(pool, nil), NewWorkflowStepAPI(pool, nil)
	in := &CreateWorkflowInput{OrgID: uuidString(org)}
	in.Body.Name = "stops"
	wf, err := wfAPI.Create(sctx, in)
	if err != nil {
		t.Fatal(err)
	}
	flow := wf.Body.Workflow.ID
	create := func(name, kind, stop string) (WorkflowStep, error) {
		in := &CreateWorkflowStepInput{OrgID: uuidString(org), WorkflowID: flow}
		in.Body.Name, in.Body.Kind, in.Body.StopAnswer = name, kind, stop
		out, err := api.Create(sctx, in)
		if err != nil {
			return WorkflowStep{}, err
		}
		return out.Body.Step, nil
	}
	each, err := create("Each", kindForEach, " Done ")
	if err != nil || each.StopAnswer != "Done" {
		t.Fatalf("a for-each with a stop answer: %+v %v", each, err)
	}
	var stored string
	if err := pool.QueryRow(ctx, `SELECT stop_answer FROM workflow_steps WHERE id = $1`, each.ID).Scan(&stored); err != nil || stored != "Done" {
		t.Fatalf("stored %q: %v", stored, err)
	}
	_, err = create("Plan", kindPrompt, "Done")
	var se interface{ GetStatus() int }
	if !errors.As(err, &se) || se.GetStatus() != http.StatusUnprocessableEntity || !strings.Contains(err.Error(), "stop_answer") {
		t.Fatalf("a prompt step with a stop answer: %v, want 422", err)
	}
	patch := &PatchWorkflowStepInput{OrgID: uuidString(org), WorkflowID: flow, StepID: each.ID}
	patch.Body.StopAnswer.Sent, patch.Body.StopAnswer.Null = true, true
	if out, err := api.Patch(sctx, patch); err != nil || out.Body.Step.StopAnswer != "" {
		t.Fatalf("clearing the stop answer: %v", err)
	}
	plan, err := create("Plan", kindPrompt, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE workflow_steps SET stop_answer = 'Done' WHERE id = $1`, plan.ID); sqlState(err) != "23514" {
		t.Fatalf("a stop answer on a prompt row: %v, want a check violation", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE workflow_steps SET stop_answer = ' Done' WHERE id = $1`, each.ID); sqlState(err) != "23514" {
		t.Fatalf("an untrimmed stop answer: %v, want a check violation", err)
	}
}
