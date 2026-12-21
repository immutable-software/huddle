package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/harness/runtime"
)

// A for-each's stop answer (IMM-3525) over the in-memory store.
// workflow_foreach_stop_db_test.go runs the main cases over Postgres.

// stopOut is the stop part of a for-each's output.
type stopOut struct {
	Output struct {
		Stopped   bool
		StoppedAt *int   `json:"stopped_at"`
		StoppedOn string `json:"stopped_on"`
	}
}

func (f *noticeFix) stopOf(run pgtype.UUID, seq int) stopOut {
	f.t.Helper()
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	var o stopOut
	if err := json.Unmarshal(f.store.steps[run][seq].Output, &o); err != nil {
		f.t.Fatalf("output %s: %v", f.store.steps[run][seq].Output, err)
	}
	return o
}

// stopFlow is forEachFlow whose callee W declares Ok and Done, and whose
// for-each stops on stop.
func stopFlow(concurrency int, stop string) WorkflowRunSnapshot {
	child := wf(flowSpec{names: []string{"W"}, prompts: map[string]string{"W": "work on {{q}}"}, answers: map[string][]string{"W": {"Ok", "Done"}},
		inputs: []WorkflowDeclaredInput{{Name: "q", Label: "Q", Required: true}}})
	top := wf(flowSpec{names: []string{"Split", "Each", "After"}, links: []string{"Split:*>Each", "Each:*>After"}})
	known(&top, child)
	forEach(&top, "Each", child, "steps.split.output.ids", map[string]string{"q": "{{item}}"}, concurrency)
	top.Steps[1].StopAnswer = stop
	return top
}

func itemStatuses(o eachOut) []string {
	var got []string
	for _, it := range o.Output.Items {
		got = append(got, it.Status)
	}
	return got
}

// At concurrency 1 the item that ends on the stop answer is the last to run;
// the rest are skipped and the step finishes, so the run goes on. The answer
// matches ignoring case.
func TestForEachStopsOnItsStopAnswer(t *testing.T) {
	t.Parallel()
	f := newNoticeFix(t, splitWith(itemNames(5), answers(map[string][]string{"W": {"Ok", "Ok", "Done", "Ok"}})))
	top := stopFlow(1, "done")
	id := f.insertSnap(top, nil, RunPending)
	f.run(id)
	if r := f.status(id); r.Status != RunFinished {
		t.Fatalf("run is %s: %s", r.Status, r.Error)
	}
	eq(t, f.rowsOf(id), []string{"Split@:finished:Any", "Each@:finished:Any", "After@:finished:Any"})
	if kids := f.childrenOf(id); len(kids) != 3 {
		t.Fatalf("%d children, want 3", len(kids))
	}
	o := f.eachOutput(id, 1)
	eq(t, itemStatuses(o), []string{"finished", "finished", "finished", "skipped", "skipped"})
	if o.Output.Count != 5 || o.Output.Finished != 3 || o.Output.Skipped != 2 || o.Output.Failed != 0 || o.Output.Items[2].Answer != "Done" {
		t.Fatalf("output = %+v", o)
	}
	if s := f.stopOf(id, 1); !s.Output.Stopped || s.Output.StoppedAt == nil || *s.Output.StoppedAt != 2 || s.Output.StoppedOn != "Done" {
		t.Fatalf("stop = %+v", s)
	}
}

// Without a stop answer, or when no item ends on it, nothing stops and the
// output carries no stop fields.
func TestForEachWithoutAStopRunsEveryItem(t *testing.T) {
	t.Parallel()
	for _, stop := range []string{"", "Never"} {
		f := newNoticeFix(t, splitWith(itemNames(3), answers(map[string][]string{"W": {"Done"}})))
		top := stopFlow(1, stop)
		if stop == "" {
			top.Steps[1].StopAnswer = ""
		}
		id := f.insertSnap(top, nil, RunPending)
		f.run(id)
		if r := f.status(id); r.Status != RunFinished {
			t.Fatalf("%q: run is %s: %s", stop, r.Status, r.Error)
		}
		if o := f.eachOutput(id, 1); o.Output.Finished != 3 {
			t.Fatalf("%q: output = %+v", stop, o)
		}
		f.store.mu.Lock()
		raw := string(f.store.steps[id][1].Output)
		f.store.mu.Unlock()
		if strings.Contains(raw, "stopped") {
			t.Fatalf("%q: output has a stop: %s", stop, raw)
		}
	}
}

// At concurrency 2 the item already running when another stops finishes; no
// further item starts.
func TestForEachStopLetsRunningItemsFinish(t *testing.T) {
	t.Parallel()
	f := newNoticeFix(t, splitWith(itemNames(6), func(step string, n int) StepResult {
		if step != "W" {
			return answerWith("Ok")
		}
		if n == 1 {
			return answerWith("Done")
		}
		time.Sleep(60 * time.Millisecond)
		return answerWith("Ok")
	}))
	top := stopFlow(2, "Done")
	id := f.insertSnap(top, nil, RunPending)
	f.run(id)
	if r := f.status(id); r.Status != RunFinished {
		t.Fatalf("run is %s: %s", r.Status, r.Error)
	}
	kids := f.childrenOf(id)
	if len(kids) != 2 {
		t.Fatalf("%d children, want 2 (nothing started after the stop)", len(kids))
	}
	for _, c := range kids {
		if c.Status != RunFinished {
			t.Fatalf("a child is %s", c.Status)
		}
	}
	o := f.eachOutput(id, 1)
	if o.Output.Finished != 2 || o.Output.Skipped != 4 {
		t.Fatalf("output = %+v", o)
	}
	s := f.stopOf(id, 1)
	if !s.Output.Stopped || s.Output.StoppedAt == nil || *s.Output.StoppedAt > 1 || o.Output.Items[*s.Output.StoppedAt].Answer != "Done" {
		t.Fatalf("stop = %+v, items %+v", s, o.Output.Items)
	}
}

// A stop never hides a failure: an item that fails after another stopped the
// for-each, while it was already running, still fails the step; one that fails
// first stops it (D7) before any item can end on the stop answer.
func TestForEachFailureWinsOverStop(t *testing.T) {
	t.Parallel()
	t.Run("failure after the stop", func(t *testing.T) {
		t.Parallel()
		f := newNoticeFix(t, splitWith(itemNames(4), func(step string, n int) StepResult {
			if step != "W" {
				return answerWith("Ok")
			}
			if n == 1 {
				return answerWith("Done")
			}
			time.Sleep(60 * time.Millisecond)
			return StepResult{Error: "boom"}
		}))
		top := stopFlow(2, "Done")
		id := f.insertSnap(top, nil, RunPending)
		f.run(id)
		r := f.status(id)
		if r.Status != RunFailed || !strings.Contains(r.Error, "boom") || !strings.Contains(r.Error, "2 later item(s) were skipped") || !strings.Contains(r.Error, `had ended on the stop answer "Done"`) {
			t.Fatalf("run is %s: %q", r.Status, r.Error)
		}
		eq(t, f.rowsOf(id), []string{"Split@:finished:Any", "Each@:failed:"})
		o := f.eachOutput(id, 1)
		if o.Output.Finished != 1 || o.Output.Failed != 1 || o.Output.Skipped != 2 {
			t.Fatalf("output = %+v", o)
		}
		if s := f.stopOf(id, 1); !s.Output.Stopped {
			t.Fatalf("the failed step's output lost the stop: %+v", s)
		}
	})
	t.Run("failure first", func(t *testing.T) {
		t.Parallel()
		f := newNoticeFix(t, splitWith(itemNames(3), func(step string, n int) StepResult {
			if step == "W" && n == 1 {
				return StepResult{Error: "boom"}
			}
			return answerWith("Done")
		}))
		top := stopFlow(1, "Done")
		id := f.insertSnap(top, nil, RunPending)
		f.run(id)
		if r := f.status(id); r.Status != RunFailed || !strings.Contains(r.Error, "boom") || strings.Contains(r.Error, "stop answer") {
			t.Fatalf("run is %s: %q", r.Status, r.Error)
		}
		if kids := f.childrenOf(id); len(kids) != 1 {
			t.Fatalf("%d children, want 1", len(kids))
		}
	})
}

// A body item's final answer is the answer of its last finished execution: B1
// answering Done does not stop the for-each, B2 answering Done does.
func TestForEachBodyStopsOnTheLastStepsAnswer(t *testing.T) {
	t.Parallel()
	f := newNoticeFix(t, splitWith([]string{"a", "b", "c", "d"}, answers(map[string][]string{"B1": {"Done"}, "B2": {"Ok", "Done", "Ok"}})))
	top := wf(flowSpec{names: []string{"Split", "Each", "After"}, links: []string{"Split:*>Each", "Each:*>After"}})
	withBody(&top, "Each", wf(flowSpec{names: []string{"B1", "B2"}, links: []string{"B1:*>B2"}, answers: map[string][]string{"B1": {"Done"}, "B2": {"Ok", "Done"}}}), "steps.split.output.ids", 1)
	top.Steps[1].StopAnswer = "Done"
	id := f.insertSnap(top, nil, RunPending)
	f.run(id)
	if r := f.status(id); r.Status != RunFinished {
		t.Fatalf("run is %s: %s", r.Status, r.Error)
	}
	eq(t, f.rowsOf(id), []string{"Split@:finished:Any", "Each@:finished:Any", "After@:finished:Any"})
	if kids := f.itemsOf(id); len(kids) != 2 {
		t.Fatalf("%d items ran, want 2", len(kids))
	}
	o := f.eachOutput(id, 1)
	if o.Output.Count != 4 || o.Output.Finished != 2 || o.Output.Skipped != 2 || o.Output.Yields == nil {
		t.Fatalf("output = %+v", o)
	}
	if s := f.stopOf(id, 1); !s.Output.Stopped || s.Output.StoppedAt == nil || *s.Output.StoppedAt != 1 || s.Output.StoppedOn != "Done" {
		t.Fatalf("stop = %+v", s)
	}
}

// A for-each that had stopped when the engine went down stays stopped: the
// restart reads the finished child's answer and starts nothing more.
func TestForEachRestartAfterStopStaysStopped(t *testing.T) {
	t.Parallel()
	f := newNoticeFix(t, splitWith(itemNames(4), answers(nil)))
	top := stopFlow(1, "Done")
	child := top.Called[top.Steps[1].CallWorkflowID]
	id := f.insertSnap(top, nil, RunRunning)
	p := f.begun(id, top, "Split", kindPrompt, 0, pgtype.UUID{})
	f.ended(p, "Any", `{"answer":"Ok","output":{"ids":["i0","i1","i2","i3"]}}`)
	exec := f.begun(id, top, "Each", kindForEach, 1, pgtype.UUID{})
	snap, _ := json.Marshal(child)
	for i, answer := range []string{"Ok", "Done"} {
		cid, _ := newUUID()
		if _, err := f.store.InsertChildWorkflowRun(f.ctx, sqlc.InsertChildWorkflowRunParams{ID: cid, WorkflowName: child.Name, Inputs: []byte(`{"q":"i"}`), Snapshot: snap,
			ParentStepExecutionID: exec, ItemIndex: pgtype.Int4{Int32: int32(i), Valid: true}, ParentRunID: id, MaxChildren: maxTreeChildren}); err != nil {
			t.Fatal(err)
		}
		f.store.runs[cid].Status = RunFinished
		f.store.runs[cid].Output = []byte(`{"answer":"` + answer + `","output":{}}`)
	}
	if err := f.eng.Begin(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.eng.Wait()
	if r := f.status(id); r.Status != RunFinished {
		t.Fatalf("run is %s: %s", r.Status, r.Error)
	}
	if kids := f.childrenOf(id); len(kids) != 2 {
		t.Fatalf("%d children, want 2", len(kids))
	}
	if got := f.promptsOf("W"); len(got) != 0 {
		t.Fatalf("items ran after the restart: %v", got)
	}
	o := f.eachOutput(id, 1)
	eq(t, itemStatuses(o), []string{"finished", "finished", "skipped", "skipped"})
	if s := f.stopOf(id, 1); s.Output.StoppedAt == nil || *s.Output.StoppedAt != 1 {
		t.Fatalf("stop = %+v", s)
	}
}

func TestCleanStopAnswer(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"": "", "  ": "", " Done ": "Done", "done": "done"} {
		if got, err := cleanStopAnswer(in); err != nil || got != want {
			t.Errorf("cleanStopAnswer(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"Any", "any", strings.Repeat("x", 51), "a\x00b"} {
		_, err := cleanStopAnswer(bad)
		var se huma.StatusError
		if err == nil || !errors.As(err, &se) || se.GetStatus() != 422 {
			t.Errorf("cleanStopAnswer(%q) = %v, want 422", bad, err)
		}
	}
	for _, kind := range []string{kindPrompt, kindJoin, kindSubWorkflow, kindApproval} {
		answers := 0
		if kind == kindApproval {
			answers = 1
		}
		if err := checkKindFields(kind, "", "", stepAgent{}, runtime.Resources{}, stepKindFields{StopAnswer: "Done"}, answers); err == nil || !strings.Contains(err.Error(), "stop_answer") {
			t.Errorf("a %s step with a stop answer: %v", kind, err)
		}
	}
	if err := checkKindFields(kindForEach, "", "", stepAgent{}, runtime.Resources{}, stepKindFields{StopAnswer: "Done"}, 0); err != nil {
		t.Errorf("a for_each with a stop answer: %v", err)
	}
}

// The snapshot carries a for-each's stop answer, and nothing on a step without one.
func TestStopAnswerInTheRunSnapshot(t *testing.T) {
	t.Parallel()
	id := func() pgtype.UUID { u, _ := newUUID(); return u }
	w := sqlc.Workflow{ID: id(), Name: "w", Inputs: []byte(`[]`), Outputs: []byte(`[]`)}
	g := workflowGraph{Steps: []stepRow{
		{WorkflowStep: sqlc.WorkflowStep{ID: id(), WorkflowID: w.ID, Name: "A", Kind: kindForEach, Position: 0, Concurrency: 1, StopAnswer: "Done", JoinRule: joinAllSucceed}},
		{WorkflowStep: sqlc.WorkflowStep{ID: id(), WorkflowID: w.ID, Name: "B", Kind: kindForEach, Position: 1, Concurrency: 1, JoinRule: joinAllSucceed}},
	}}
	snap := snapshotOf(w, g)
	if snap.Steps[0].StopAnswer != "Done" || snap.Steps[1].StopAnswer != "" {
		t.Fatalf("snapshot = %+v", snap.Steps)
	}
	if b, _ := json.Marshal(snap.Steps[1]); strings.Contains(string(b), "stop_answer") {
		t.Fatalf("an empty stop answer is in the snapshot: %s", b)
	}
}

// unknown_stop_answer: a body for-each whose stop answer no direct body step
// declares; a call form is not checked.
func TestUnknownStopAnswerWarning(t *testing.T) {
	t.Parallel()
	steps := func(stop, label string) []graphStep {
		return []graphStep{
			{ID: "e", Name: "Each", Kind: kindForEach, ListPath: "steps.x.output.ids", StopAnswer: stop},
			{ID: "b", Name: "Observe", Kind: kindPrompt, Parent: "e", Answers: []graphAnswer{{ID: "a1", Label: label}}},
		}
	}
	has := func(ws []GraphWarning) bool {
		for _, w := range ws {
			if w.Kind == warnUnknownStopAnswer {
				return true
			}
		}
		return false
	}
	if !has(validateGraph(steps("Done", "Continue"), nil, nil)) {
		t.Error("no warning for a stop answer no body step declares")
	}
	if has(validateGraph(steps("done", "Done"), nil, nil)) {
		t.Error("a warning for a stop answer a body step declares (ignoring case)")
	}
	if has(validateGraph(steps("", "Continue"), nil, nil)) {
		t.Error("a warning without a stop answer")
	}
	call := []graphStep{{ID: "e", Name: "Each", Kind: kindForEach, ListPath: "steps.x.output.ids", StopAnswer: "Done", CallWorkflow: "w"}}
	if has(validateGraph(call, nil, nil)) {
		t.Error("a warning on a call form")
	}
}

// stop_answer over the step routes: stored and read back on a for-each, kept by
// a patch that does not send it, cleared by null or "", and 422 on another
// kind, for Any or for one too long.
func TestStopAnswerOverTheAPI(t *testing.T) {
	rig := newStepRig(t)
	fe := rig.add(rig.flowA, map[string]any{"name": "Passes", "kind": "for_each", "stop_answer": " Done "})
	if fe.StopAnswer != "Done" {
		t.Fatalf("stop_answer = %q", fe.StopAnswer)
	}
	p := rig.add(rig.flowA, map[string]any{"name": "Plan", "prompt": "plan it"})
	if p.StopAnswer != "" {
		t.Errorf("a prompt step's stop_answer = %q", p.StopAnswer)
	}
	post := func(body map[string]any) int {
		return rig.send(http.MethodPost, rig.path(rig.orgA, rig.flowA, ""), body).Code
	}
	for name, body := range map[string]map[string]any{
		"on a prompt step":   {"name": "x1", "stop_answer": "Done"},
		"on a join":          {"name": "x2", "kind": "join", "stop_answer": "Done"},
		"on a sub-workflow":  {"name": "x3", "kind": "sub_workflow", "stop_answer": "Done"},
		"Any":                {"name": "x4", "kind": "for_each", "stop_answer": "any"},
		"over 50 characters": {"name": "x5", "kind": "for_each", "stop_answer": strings.Repeat("d", 51)},
	} {
		if got := post(body); got != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d, want 422", name, got)
		}
	}
	patch := func(id string, body map[string]any) *httptest.ResponseRecorder {
		return rig.send(http.MethodPatch, rig.path(rig.orgA, rig.flowA, id), body)
	}
	rec := patch(fe.ID, map[string]any{"name": "Reconcile"})
	rig.want(rec, http.StatusOK)
	if got := decodeStep(t, rec.Body.String()); got.StopAnswer != "Done" {
		t.Errorf("a patch without stop_answer changed it to %q", got.StopAnswer)
	}
	rec = patch(fe.ID, map[string]any{"stop_answer": "Finished"})
	rig.want(rec, http.StatusOK)
	if got := decodeStep(t, rec.Body.String()); got.StopAnswer != "Finished" {
		t.Errorf("patched stop_answer = %q", got.StopAnswer)
	}
	for _, clear := range []any{nil, ""} {
		rig.want(patch(fe.ID, map[string]any{"stop_answer": "Finished"}), http.StatusOK)
		rec = patch(fe.ID, map[string]any{"stop_answer": clear})
		rig.want(rec, http.StatusOK)
		if got := decodeStep(t, rec.Body.String()); got.StopAnswer != "" {
			t.Errorf("stop_answer %v left %q", clear, got.StopAnswer)
		}
	}
	for name, c := range map[string]struct {
		id   string
		body map[string]any
	}{
		"on a prompt step": {p.ID, map[string]any{"stop_answer": "Done"}},
		"Any":              {fe.ID, map[string]any{"stop_answer": "ANY"}},
	} {
		if got := patch(c.id, c.body).Code; got != http.StatusUnprocessableEntity {
			t.Errorf("%s by patch: %d, want 422", name, got)
		}
	}
}

// stop_answer in YAML: exported on a for-each, round-tripped, and checked on
// import like the API.
func TestStopAnswerYAML(t *testing.T) {
	t.Parallel()
	w, steps, links, callee := yamlFixture()
	steps[1].StopAnswer = "Done"
	first, err := ExportWorkflowYAML(w, steps, links, callee, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), "stop_answer: Done") {
		t.Fatalf("export lacks the stop answer:\n%s", first)
	}
	doc, probs := ImportWorkflowYAML(first)
	if len(probs) > 0 {
		t.Fatalf("import refused its own export: %v\n%s", probs, first)
	}
	if doc.Steps[1].StopAnswer != "Done" {
		t.Fatalf("imported stop_answer = %q", doc.Steps[1].StopAnswer)
	}
	second, err := marshalDoc(*doc)
	if err != nil || string(first) != string(second) {
		t.Fatalf("export, import, marshal changed the file (%v):\n--- first\n%s--- second\n%s", err, first, second)
	}
	step := func(extra string) string {
		return "version: 1\nname: F\nsteps:\n  - key: a\n    name: A\n" + extra
	}
	for _, c := range []struct{ name, yaml, msg string }{
		{"on a prompt step", step("    stop_answer: Done\n"), "no stop_answer"},
		{"Any", step("    kind: for_each\n    list: steps.x.output.ids\n    stop_answer: Any\n"), "cannot be Any"},
	} {
		doc, probs := ImportWorkflowYAML([]byte(c.yaml))
		ok := false
		for _, p := range probs {
			ok = ok || (p.Path == "steps[0].stop_answer" && strings.Contains(p.Message, c.msg))
		}
		if doc != nil || !ok {
			t.Errorf("%s: want a problem at steps[0].stop_answer containing %q, got %v", c.name, c.msg, probs)
		}
	}
}
