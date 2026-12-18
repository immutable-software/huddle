package server

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestIsFailureAnswer(t *testing.T) {
	t.Parallel()
	for label, want := range map[string]bool{
		"Failed": true, "failed": true, " FAIL ": true, "Failure": true, "Error": true,
		"Done": false, "Any": false, "Failed review": false, "": false,
	} {
		if got := isFailureAnswer(label); got != want {
			t.Errorf("isFailureAnswer(%q) = %v, want %v", label, got, want)
		}
	}
}

func TestEndsOnFailure(t *testing.T) {
	t.Parallel()
	const stepID, failID, okID, nextID = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222", "33333333-3333-3333-3333-333333333333", "44444444-4444-4444-4444-444444444444"
	step := &RunSnapshotStep{ID: stepID, Name: "Write the code"}
	snap := WorkflowRunSnapshot{Links: []RunSnapshotLink{{FromStepID: stepID, AnswerID: okID, ToStepID: nextID}}}
	var fail, ok pgtype.UUID
	if err := fail.Scan(failID); err != nil {
		t.Fatal(err)
	}
	if err := ok.Scan(okID); err != nil {
		t.Fatal(err)
	}
	if !endsOnFailure(snap, step, fail, "Failed") {
		t.Error("a Failed answer with no link must end on failure")
	}
	if endsOnFailure(snap, step, ok, "Done") {
		t.Error("a non-failure answer must not")
	}
	snap.Links = append(snap.Links, RunSnapshotLink{FromStepID: stepID, AnswerID: failID, ToStepID: nextID})
	if endsOnFailure(snap, step, fail, "Failed") {
		t.Error("a Failed answer that a link follows is handled by the workflow and stays finished")
	}
	if got := failureAnswerReason(step, "Failed"); got != `step "Write the code" answered Failed` {
		t.Errorf("reason = %q", got)
	}
}
