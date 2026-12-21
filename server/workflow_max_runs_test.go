package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// A step's max_runs (IMM-3526): how many times it may run in one run, 1 to
// 20, default 3. These run without Postgres; the engine's own test of the cap
// is TestWorkflowEngineStepMaxRuns.

func TestStepRunCapDefaultsToThree(t *testing.T) {
	t.Parallel()
	// A snapshot stored before the setting, or a step left at the default,
	// has no max_runs: the old cap of 3 holds.
	if got := stepRunCap(&RunSnapshotStep{}); got != 3 || maxStepExecutions != 3 {
		t.Fatalf("default cap %d (maxStepExecutions %d), want 3", got, maxStepExecutions)
	}
	if got := stepRunCap(&RunSnapshotStep{MaxRuns: 7}); got != 7 {
		t.Fatalf("cap %d, want 7", got)
	}
	var old RunSnapshotStep
	if err := json.Unmarshal([]byte(`{"id":"x","name":"A","prompt":"","skill":"","profile":"","position":0,"answers":[]}`), &old); err != nil {
		t.Fatal(err)
	}
	if got := stepRunCap(&old); got != 3 {
		t.Fatalf("an old snapshot's cap is %d, want 3", got)
	}
}

func TestOrdinalPastFour(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{1: "first", 4: "fourth", 5: "5th", 6: "6th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 22: "22nd", 23: "23rd"} {
		if got := ordinal(n); got != want {
			t.Errorf("ordinal(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestMaxRunsBounds(t *testing.T) {
	t.Parallel()
	if maxRunsOf(0) != defaultMaxRuns || maxRunsOf(9) != 9 {
		t.Fatalf("maxRunsOf: %d %d", maxRunsOf(0), maxRunsOf(9))
	}
	for _, n := range []int{1, 3, 20} {
		if err := checkMaxRuns(n); err != nil {
			t.Errorf("checkMaxRuns(%d): %v", n, err)
		}
	}
	for _, n := range []int{-1, 0, 21, 100} {
		if err := checkMaxRuns(n); err == nil || !strings.Contains(err.Error(), "max_runs must be from 1 to 20") {
			t.Errorf("checkMaxRuns(%d) = %v, want 422", n, err)
		}
	}
}

// The snapshot carries max_runs only when it is not the default, so a run's
// snapshot reads the same as before for an unchanged step.
func TestMaxRunsInTheRunSnapshot(t *testing.T) {
	t.Parallel()
	id := func() pgtype.UUID { u, _ := newUUID(); return u }
	wf := sqlc.Workflow{ID: id(), Name: "w", Inputs: []byte(`[]`), Outputs: []byte(`[]`)}
	mk := func(name string, runs int16, pos int32) stepRow {
		return stepRow{WorkflowStep: sqlc.WorkflowStep{ID: id(), WorkflowID: wf.ID, Name: name, Kind: kindPrompt, JoinRule: joinAllSucceed, Position: pos, Concurrency: 1, MaxRuns: runs}}
	}
	snap := snapshotOf(wf, workflowGraph{Steps: []stepRow{mk("A", 3, 0), mk("B", 12, 1), mk("C", 1, 2)}})
	got := map[string]int{}
	for _, s := range snap.Steps {
		got[s.Name] = s.MaxRuns
	}
	if got["A"] != 0 || got["B"] != 12 || got["C"] != 1 {
		t.Fatalf("snapshot max_runs = %v", got)
	}
	b, _ := json.Marshal(snap.Steps[0])
	if strings.Contains(string(b), "max_runs") {
		t.Fatalf("a default max_runs is in the snapshot: %s", b)
	}
}

// max_runs over the step routes: 3 by default on every kind, stored when
// sent, kept by a patch that does not send it, and 422 out of range or null.
func TestMaxRunsOverTheAPI(t *testing.T) {
	rig := newStepRig(t)
	p := rig.add(rig.flowA, map[string]any{"name": "Plan", "prompt": "plan it"})
	if p.MaxRuns != 3 {
		t.Errorf("a new step's max_runs = %d, want 3", p.MaxRuns)
	}
	r := rig.add(rig.flowA, map[string]any{"name": "Review", "prompt": "review", "max_runs": 8})
	if r.MaxRuns != 8 {
		t.Errorf("max_runs sent 8, stored %d", r.MaxRuns)
	}
	j := rig.add(rig.flowA, map[string]any{"name": "Wait", "kind": "join", "max_runs": 20})
	if j.MaxRuns != 20 {
		t.Errorf("a join's max_runs = %d, want 20", j.MaxRuns)
	}
	post := func(body map[string]any) int {
		return rig.send(http.MethodPost, rig.path(rig.orgA, rig.flowA, ""), body).Code
	}
	for name, body := range map[string]map[string]any{
		"zero":     {"name": "x0", "max_runs": 0},
		"negative": {"name": "x1", "max_runs": -2},
		"over 20":  {"name": "x2", "max_runs": 21},
		"a string": {"name": "x3", "max_runs": "5"},
	} {
		// Zero is the JSON default of an omitted int, so the schema's minimum
		// refuses it before the handler would read it as omitted.
		if got := post(body); got != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d, want 422", name, got)
		}
	}
	patch := func(id string, body map[string]any) *httptest.ResponseRecorder {
		return rig.send(http.MethodPatch, rig.path(rig.orgA, rig.flowA, id), body)
	}
	rec := patch(p.ID, map[string]any{"max_runs": 5})
	rig.want(rec, http.StatusOK)
	if got := decodeStep(t, rec.Body.String()); got.MaxRuns != 5 {
		t.Errorf("patched max_runs = %d", got.MaxRuns)
	}
	rec = patch(p.ID, map[string]any{"name": "Plan it"})
	rig.want(rec, http.StatusOK)
	if got := decodeStep(t, rec.Body.String()); got.MaxRuns != 5 {
		t.Errorf("a patch without max_runs changed it to %d", got.MaxRuns)
	}
	for name, body := range map[string]map[string]any{
		"null":    {"max_runs": nil},
		"zero":    {"max_runs": 0},
		"over 20": {"max_runs": 21},
	} {
		if got := patch(p.ID, body).Code; got != http.StatusUnprocessableEntity {
			t.Errorf("%s by patch: %d, want 422", name, got)
		}
	}
}

// max_runs in YAML: exported when not 3, round-tripped exactly, and checked
// on import like the API.
func TestMaxRunsYAMLRoundTrip(t *testing.T) {
	t.Parallel()
	w, steps, links, callee := yamlFixture()
	steps[0].MaxRuns = 9
	first, err := ExportWorkflowYAML(w, steps, links, callee, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), "max_runs: 9") {
		t.Fatalf("export lacks max_runs:\n%s", first)
	}
	doc, probs := ImportWorkflowYAML(first)
	if len(probs) > 0 {
		t.Fatalf("import refused its own export: %v\n%s", probs, first)
	}
	if m := doc.Steps[0].MaxRuns; m == nil || *m != 9 {
		t.Fatalf("imported max_runs = %v", m)
	}
	second, err := marshalDoc(*doc)
	if err != nil || string(first) != string(second) {
		t.Fatalf("export, import, marshal changed the file (%v):\n--- first\n%s--- second\n%s", err, first, second)
	}
	steps[0].MaxRuns = 3
	plain, err := ExportWorkflowYAML(w, steps, links, callee, nil)
	if err != nil || strings.Contains(string(plain), "max_runs") {
		t.Fatalf("a default max_runs is in the export (%v):\n%s", err, plain)
	}
}

func TestMaxRunsYAMLImport(t *testing.T) {
	t.Parallel()
	step := func(extra string) string {
		return "version: 1\nname: F\nsteps:\n  - key: a\n    name: A\n" + extra
	}
	doc, probs := ImportWorkflowYAML([]byte(step("    max_runs: 20\n")))
	if len(probs) > 0 || doc.Steps[0].MaxRuns == nil || *doc.Steps[0].MaxRuns != 20 {
		t.Fatalf("max_runs 20: %v %+v", probs, doc)
	}
	doc, probs = ImportWorkflowYAML([]byte(step("    max_runs: 3\n")))
	if len(probs) > 0 || doc.Steps[0].MaxRuns != nil {
		t.Fatalf("max_runs 3 is the default and is left out: %v %+v", probs, doc)
	}
	for _, y := range []string{"    max_runs: 0\n", "    max_runs: 21\n", "    kind: join\n    max_runs: -1\n"} {
		doc, probs := ImportWorkflowYAML([]byte(step(y)))
		ok := false
		for _, p := range probs {
			ok = ok || (p.Path == "steps[0].max_runs" && strings.Contains(p.Message, "max_runs must be from 1 to 20"))
		}
		if doc != nil || !ok {
			t.Errorf("%q: want a problem at steps[0].max_runs, got %v", y, probs)
		}
	}
}
