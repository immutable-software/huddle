package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/harness/runtime"
)

// A step's time limit (IMM-3530) over the in-memory store, with a fake clock
// that both the engine's timers and the store's started_at read.

type stepFakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*stepFakeTimer
}

type stepFakeTimer struct {
	at      time.Time
	f       func()
	stopped bool
	fired   bool
}

func newStepFakeClock() *stepFakeClock {
	return &stepFakeClock{now: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}
}

func (c *stepFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *stepFakeClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &stepFakeTimer{at: c.now.Add(d), f: f}
	c.timers = append(c.timers, t)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := !t.stopped && !t.fired
		t.stopped = true
		return was
	}
}

// pending is how many timers are armed and not yet due.
func (c *stepFakeClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.timers {
		if !t.stopped && !t.fired {
			n++
		}
	}
	return n
}

// advance moves the clock on and fires every timer now due, earliest first.
func (c *stepFakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*stepFakeTimer
	for _, t := range c.timers {
		if !t.stopped && !t.fired && !t.at.After(c.now) {
			t.fired = true
			due = append(due, t)
		}
	}
	c.mu.Unlock()
	sort.Slice(due, func(i, j int) bool { return due[i].at.Before(due[j].at) })
	for _, t := range due {
		t.f()
	}
}

// timedFix is a noticeFix whose engine and store run on a fake clock.
func timedFix(t *testing.T, script func(step string, n int) StepResult) (*noticeFix, *stepFakeClock) {
	f := newNoticeFix(t, script)
	c := newStepFakeClock()
	f.eng.clock = c
	f.store.now = c.Now
	return f, c
}

func limitStep(s *WorkflowRunSnapshot, step string, seconds int) {
	for i := range s.Steps {
		if s.Steps[i].Name == step {
			s.Steps[i].TimeLimit = seconds
			return
		}
	}
	panic("no step " + step)
}

func (f *noticeFix) awaited(step string, n int) {
	f.t.Helper()
	f.waitUntil(step+" was awaited", func() bool {
		f.sess.mu.Lock()
		defer f.sess.mu.Unlock()
		return f.sess.calls[step] >= n
	})
}

func (f *noticeFix) stoppedSession(id pgtype.UUID) bool {
	f.sess.mu.Lock()
	defer f.sess.mu.Unlock()
	for _, s := range f.sess.stopped {
		if s == id {
			return true
		}
	}
	return false
}

func (f *noticeFix) rowOf(run pgtype.UUID, seq int) sqlc.WorkflowRunStep {
	f.t.Helper()
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if seq >= len(f.store.steps[run]) {
		f.t.Fatalf("no execution %d", seq)
	}
	return f.store.steps[run][seq]
}

func (f *noticeFix) open(run pgtype.UUID) bool {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	return isOpen(f.store.runs[run].Status)
}

// waitArmed waits until n timers are armed: the step's helper has begun.
func waitArmed(f *noticeFix, c *stepFakeClock, n int) {
	f.t.Helper()
	f.waitUntil("the time limit was armed", func() bool { return c.pending() >= n })
}

func TestTimeLimitStopsAPromptStepAndFailsTheRun(t *testing.T) {
	t.Parallel()
	f, c := timedFix(t, answers(nil))
	f.sess.block = "A"
	spec := flowSpec{names: []string{"A", "B"}, links: []string{"A:*>B"}}
	snap := (&engineFix{}).snapshot(spec)
	limitStep(&snap, "A", 90)
	id := f.insertSnap(snap, nil, RunPending)
	if err := f.eng.Start(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	f.awaited("A", 1)
	waitArmed(f, c, 1)
	c.advance(89 * time.Second)
	time.Sleep(20 * time.Millisecond)
	if !f.open(id) {
		t.Fatalf("the run ended before its step's limit: %+v", f.status(id))
	}
	c.advance(time.Second)
	f.eng.Wait()
	r := f.status(id)
	want := `step "A" ran past its time limit of 1 minute 30 seconds`
	if r.Status != RunFailed || r.Error != want {
		t.Fatalf("run is %s: %q, want failed: %q", r.Status, r.Error, want)
	}
	eq(t, f.rowsOf(id), []string{"A@:failed:"})
	if row := f.rowOf(id, 0); row.Error != want {
		t.Fatalf("the step's row says %q", row.Error)
	}
	if !f.stoppedSession(f.session(id, 0)) {
		t.Fatal("the timed-out step's session was not stopped")
	}
	f.sess.mu.Lock()
	defer f.sess.mu.Unlock()
	if f.sess.calls["B"] != 0 {
		t.Fatal("the step after the timed-out one ran")
	}
}

// A step that answers within its limit is untouched, and its timer is freed.
func TestTimeLimitLeavesAStepThatAnswersInTime(t *testing.T) {
	t.Parallel()
	f, c := timedFix(t, answers(nil))
	snap := (&engineFix{}).snapshot(flowSpec{names: []string{"A", "B"}, links: []string{"A:*>B"}})
	limitStep(&snap, "A", 60)
	id := f.insertSnap(snap, nil, RunPending)
	f.run(id)
	if r := f.status(id); r.Status != RunFinished {
		t.Fatalf("run is %s: %q", r.Status, r.Error)
	}
	if n := c.pending(); n != 0 {
		t.Fatalf("%d timers left armed", n)
	}
}

func TestTimeLimitCancelsASubWorkflowStepsChildRun(t *testing.T) {
	t.Parallel()
	f, c := timedFix(t, answers(nil))
	f.sess.block = "C1"
	top, _ := parentAndChild()
	limitStep(&top, "S", 120)
	id := f.insertSnap(top, nil, RunPending)
	if err := f.eng.Start(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	f.awaited("C1", 1)
	waitArmed(f, c, 1)
	c.advance(2 * time.Minute)
	f.eng.Wait()
	r := f.status(id)
	want := `step "S" ran past its time limit of 2 minutes`
	if r.Status != RunFailed || r.Error != want {
		t.Fatalf("run is %s: %q, want %q", r.Status, r.Error, want)
	}
	eq(t, f.rowsOf(id), []string{"P1@:finished:Any", "S@:failed:"})
	kids := f.childrenOf(id)
	if len(kids) != 1 || kids[0].Status != RunCancelled {
		t.Fatalf("child runs %+v, want one cancelled", kids)
	}
	f.store.mu.Lock()
	for _, s := range f.store.steps[kids[0].ID] {
		if isOpen(s.Status) {
			t.Errorf("the child's step %s is still %s", s.StepName, s.Status)
		}
	}
	sid := f.store.steps[kids[0].ID][0].SessionID
	f.store.mu.Unlock()
	if !f.stoppedSession(sid) {
		t.Fatal("the child's session was not stopped")
	}
}

func TestTimeLimitCancelsAForEachStepsItems(t *testing.T) {
	t.Parallel()
	f, c := timedFix(t, splitWith(itemNames(3), answers(nil)))
	f.sess.block = "W"
	top, _ := forEachFlow(2)
	limitStep(&top, "Each", 600)
	id := f.insertSnap(top, nil, RunPending)
	if err := f.eng.Start(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	f.awaited("W", 2)
	waitArmed(f, c, 1)
	c.advance(10 * time.Minute)
	f.eng.Wait()
	r := f.status(id)
	want := `step "Each" ran past its time limit of 10 minutes`
	if r.Status != RunFailed || r.Error != want {
		t.Fatalf("run is %s: %q, want %q", r.Status, r.Error, want)
	}
	eq(t, f.rowsOf(id), []string{"Split@:finished:Any", "Each@:failed:"})
	kids := f.childrenOf(id)
	if len(kids) != 2 {
		t.Fatalf("%d item runs, want 2 (concurrency 2, none started after the limit)", len(kids))
	}
	for _, k := range kids {
		if k.Status != RunCancelled {
			t.Errorf("item run %d is %s", k.ItemIndex.Int32, k.Status)
		}
	}
}

// Each execution has its own deadline from its own started_at: the second
// round of a loop, begun 50 seconds in, outlives the first round's deadline
// and times out on its own.
func TestTimeLimitIsFreshForEachExecution(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	var f *noticeFix
	f, c := timedFix(t, func(step string, n int) StepResult {
		if step == "A" && n == 1 {
			<-release
			return answerWith("Again")
		}
		return answerWith("Done")
	})
	snap := (&engineFix{}).snapshot(flowSpec{names: []string{"A"}, answers: map[string][]string{"A": {"Again", "Done"}}, links: []string{"A:Again>A"}})
	limitStep(&snap, "A", 60)
	id := f.insertSnap(snap, nil, RunPending)
	if err := f.eng.Start(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	f.awaited("A", 1)
	waitArmed(f, c, 1)
	c.advance(50 * time.Second)
	// The second round blocks until its context ends.
	f.sess.mu.Lock()
	f.sess.block = "A"
	f.sess.mu.Unlock()
	close(release)
	f.awaited("A", 2)
	waitArmed(f, c, 1)
	if got := f.rowOf(id, 1).StartedAt.Time; !got.Equal(c.Now()) {
		t.Fatalf("the second round started at %v, want %v", got, c.Now())
	}
	// Past the first round's deadline (60s) but not the second's (110s).
	c.advance(20 * time.Second)
	time.Sleep(20 * time.Millisecond)
	if !f.open(id) {
		t.Fatalf("the second round timed out on the first round's deadline: %+v", f.status(id))
	}
	c.advance(40 * time.Second)
	f.eng.Wait()
	r := f.status(id)
	if r.Status != RunFailed || r.Error != `step "A" ran past its time limit of 1 minute` {
		t.Fatalf("run is %s: %q", r.Status, r.Error)
	}
	eq(t, f.rowsOf(id), []string{"A@:finished:Again", "A@:failed:"})
}

// A simulated API restart: the first engine stops with the step in flight 30
// seconds in, and a second engine over the same rows (another replica, or the
// API back up) resumes it and enforces the original deadline, not a new one.
func TestTimeLimitHoldsAcrossAnAPIRestart(t *testing.T) {
	t.Parallel()
	f, c := timedFix(t, answers(nil))
	f.sess.block = "A"
	snap := (&engineFix{}).snapshot(flowSpec{names: []string{"A", "B"}, links: []string{"A:*>B"}})
	limitStep(&snap, "A", 60)
	id := f.insertSnap(snap, nil, RunPending)
	if err := f.eng.Start(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	f.awaited("A", 1)
	waitArmed(f, c, 1)
	c.advance(30 * time.Second)
	// The API goes down: the engine's context ends and nothing is written.
	f.stop()
	f.eng.Wait()
	if !f.open(id) || f.rowOf(id, 0).Status != RunRunning {
		t.Fatalf("the stop wrote the run: %+v", f.status(id))
	}
	if f.stoppedSession(f.session(id, 0)) {
		t.Fatal("a restart stopped the step's session")
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e2 := &WorkflowEngine{
		q: f.store, steps: f.sess, log: zap.NewNop(), active: map[pgtype.UUID]context.CancelCauseFunc{}, noticed: map[pgtype.UUID]struct{}{},
		may: func(context.Context, string, pgtype.UUID, Permission) bool { return true }, clock: c, bootID: "second",
	}
	t.Cleanup(func() { cancel(); e2.Wait() })
	if err := e2.Begin(ctx); err != nil {
		t.Fatal(err)
	}
	f.awaited("A", 2)
	waitArmed(f, c, 1)
	c.advance(29 * time.Second)
	time.Sleep(20 * time.Millisecond)
	if !f.open(id) {
		t.Fatalf("the resumed step timed out early: %+v", f.status(id))
	}
	c.advance(time.Second)
	e2.Wait()
	r := f.status(id)
	if r.Status != RunFailed || r.Error != `step "A" ran past its time limit of 1 minute` {
		t.Fatalf("run is %s: %q", r.Status, r.Error)
	}
	if !f.stoppedSession(f.session(id, 0)) {
		t.Fatal("the session was not stopped")
	}
	f.sess.mu.Lock()
	defer f.sess.mu.Unlock()
	if len(f.sess.launches) != 1 {
		t.Fatalf("%d launches: the resumed step was started again", len(f.sess.launches))
	}
}

// A deadline that passed while the API was down fails the step as soon as the
// run is resumed.
func TestTimeLimitPassedWhileDownFailsOnResume(t *testing.T) {
	t.Parallel()
	f, c := timedFix(t, answers(nil))
	f.sess.block = "A"
	snap := (&engineFix{}).snapshot(flowSpec{names: []string{"A"}})
	limitStep(&snap, "A", 300)
	id := f.insertSnap(snap, nil, RunRunning)
	sid, _ := newUUID()
	f.begun(id, snap, "A", kindPrompt, 0, sid)
	f.sess.started[sid] = true
	f.sess.title[sid] = "A"
	c.advance(time.Hour)
	if err := f.eng.Begin(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.eng.Wait()
	r := f.status(id)
	if r.Status != RunFailed || r.Error != `step "A" ran past its time limit of 5 minutes` {
		t.Fatalf("run is %s: %q", r.Status, r.Error)
	}
	if !f.stoppedSession(sid) {
		t.Fatal("the session was not stopped")
	}
}

// A timed-out step inside a branch fails its branch like any failed step: an
// all_finish join carries on.
func TestTimeLimitFailsOnlyItsBranch(t *testing.T) {
	t.Parallel()
	f, c := timedFix(t, answers(nil))
	f.sess.block = "B"
	spec := diamond()
	spec.joinRules = map[string]string{"J": joinAllFinish}
	snap := (&engineFix{}).snapshot(spec)
	limitStep(&snap, "B", 60)
	id := f.insertSnap(snap, nil, RunPending)
	if err := f.eng.Start(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	f.awaited("B", 1)
	waitArmed(f, c, 1)
	c.advance(time.Minute)
	f.eng.Wait()
	if r := f.status(id); r.Status != RunFinished {
		t.Fatalf("run is %s: %q", r.Status, r.Error)
	}
}

func TestFormatTimeLimit(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{60: "1 minute", 61: "1 minute 1 second", 90: "1 minute 30 seconds", 600: "10 minutes", 3600: "1 hour", 5400: "1 hour 30 minutes", 86400: "24 hours", 3725: "1 hour 2 minutes 5 seconds"} {
		if got := formatTimeLimit(n); got != want {
			t.Errorf("formatTimeLimit(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestTimeLimitBoundsAndKinds(t *testing.T) {
	t.Parallel()
	for _, n := range []int{60, 3600, 86400} {
		if err := checkTimeLimit(n); err != nil {
			t.Errorf("checkTimeLimit(%d): %v", n, err)
		}
	}
	for _, n := range []int{-1, 0, 59, 86401} {
		if err := checkTimeLimit(n); err == nil || !strings.Contains(err.Error(), "time_limit must be from 60 to 86400 seconds") {
			t.Errorf("checkTimeLimit(%d) = %v, want 422", n, err)
		}
	}
	if timeLimitOf(0).Valid || timeLimitOf(120).Int32 != 120 || timeLimitValue(timeLimitOf(120)) != 120 || timeLimitOut(timeLimitOf(0)) != nil {
		t.Fatal("time limit storage")
	}
	for _, k := range []string{kindPrompt, kindSubWorkflow, kindForEach} {
		answers := 0
		if err := checkKindFields(k, "", "", stepAgent{}, runtime.Resources{}, stepKindFields{TimeLimit: 60}, answers); err != nil {
			t.Errorf("%s with a time limit: %v", k, err)
		}
	}
	for k, answers := range map[string]int{kindApproval: 1, kindJoin: 0} {
		if err := checkKindFields(k, "", "", stepAgent{}, runtime.Resources{}, stepKindFields{TimeLimit: 60}, answers); err == nil || !strings.Contains(err.Error(), "has no time_limit") {
			t.Errorf("%s with a time limit: %v, want 422", k, err)
		}
	}
	// A snapshot carries the limit only on a kind that has one, and an old
	// snapshot has none.
	var old RunSnapshotStep
	if err := json.Unmarshal([]byte(`{"id":"x","name":"A","prompt":"","skill":"","profile":"","position":0,"answers":[]}`), &old); err != nil || old.TimeLimit != 0 {
		t.Fatalf("old snapshot: %v %d", err, old.TimeLimit)
	}
	e := &WorkflowEngine{}
	if _, ok := e.stepDeadline(&RunSnapshotStep{Kind: kindApproval, TimeLimit: 60}, sqlc.WorkflowRunStep{}); ok {
		t.Fatal("a gate has a deadline")
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if d, ok := e.stepDeadline(&RunSnapshotStep{TimeLimit: 60}, sqlc.WorkflowRunStep{StartedAt: pgtype.Timestamptz{Time: start, Valid: true}}); !ok || !d.Equal(start.Add(time.Minute)) {
		t.Fatalf("deadline %v %v", d, ok)
	}
}

func TestTimeLimitInTheRunSnapshot(t *testing.T) {
	t.Parallel()
	id := func() pgtype.UUID { u, _ := newUUID(); return u }
	w := sqlc.Workflow{ID: id(), Name: "w", Inputs: []byte(`[]`), Outputs: []byte(`[]`)}
	mk := func(name string, limit int, pos int32) stepRow {
		return stepRow{WorkflowStep: sqlc.WorkflowStep{ID: id(), WorkflowID: w.ID, Name: name, Kind: kindPrompt, JoinRule: joinAllSucceed, Position: pos, Concurrency: 1, MaxRuns: 3, TimeLimit: timeLimitOf(limit)}}
	}
	snap := snapshotOf(w, workflowGraph{Steps: []stepRow{mk("A", 0, 0), mk("B", 900, 1)}})
	if snap.Steps[0].TimeLimit != 0 || snap.Steps[1].TimeLimit != 900 {
		t.Fatalf("snapshot time limits %d %d", snap.Steps[0].TimeLimit, snap.Steps[1].TimeLimit)
	}
	b, _ := json.Marshal(snap.Steps[0])
	if strings.Contains(string(b), "time_limit") {
		t.Fatalf("no limit is in the snapshot: %s", b)
	}
}

// time_limit over the step routes: null by default, stored when sent, kept by
// a patch that leaves it out, cleared by null, and 422 out of range or on a
// gate or a join.
func TestTimeLimitOverTheAPI(t *testing.T) {
	rig := newStepRig(t)
	p := rig.add(rig.flowA, map[string]any{"name": "Plan", "prompt": "plan it"})
	if p.TimeLimit != nil {
		t.Errorf("a new step's time_limit = %v, want null", *p.TimeLimit)
	}
	r := rig.add(rig.flowA, map[string]any{"name": "Review", "prompt": "review", "time_limit": 1800})
	if r.TimeLimit == nil || *r.TimeLimit != 1800 {
		t.Errorf("time_limit sent 1800, stored %v", r.TimeLimit)
	}
	post := func(body map[string]any) int {
		return rig.send(http.MethodPost, rig.path(rig.orgA, rig.flowA, ""), body).Code
	}
	for name, body := range map[string]map[string]any{
		"under a minute": {"name": "x0", "time_limit": 59},
		"over a day":     {"name": "x1", "time_limit": 86401},
		"zero":           {"name": "x2", "time_limit": 0},
		"a gate":         {"name": "x3", "kind": "approval", "prompt": "ok?", "answers": []map[string]any{{"label": "Yes"}}, "time_limit": 600},
		"a join":         {"name": "x4", "kind": "join", "time_limit": 600},
	} {
		if got := post(body); got != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d, want 422", name, got)
		}
	}
	if got := post(map[string]any{"name": "x5", "time_limit": nil}); got != http.StatusOK && got != http.StatusCreated {
		t.Errorf("a null time_limit on create: %d", got)
	}
	patch := func(id string, body map[string]any) *httptest.ResponseRecorder {
		return rig.send(http.MethodPatch, rig.path(rig.orgA, rig.flowA, id), body)
	}
	rec := patch(p.ID, map[string]any{"time_limit": 3600})
	rig.want(rec, http.StatusOK)
	if got := decodeStep(t, rec.Body.String()); got.TimeLimit == nil || *got.TimeLimit != 3600 {
		t.Errorf("patched time_limit = %v", got.TimeLimit)
	}
	rec = patch(p.ID, map[string]any{"name": "Plan it"})
	rig.want(rec, http.StatusOK)
	if got := decodeStep(t, rec.Body.String()); got.TimeLimit == nil || *got.TimeLimit != 3600 {
		t.Errorf("a patch without time_limit changed it to %v", got.TimeLimit)
	}
	for name, body := range map[string]map[string]any{
		"zero":       {"time_limit": 0},
		"over a day": {"time_limit": 100000},
	} {
		if got := patch(p.ID, body).Code; got != http.StatusUnprocessableEntity {
			t.Errorf("%s by patch: %d, want 422", name, got)
		}
	}
	rec = patch(p.ID, map[string]any{"time_limit": nil})
	rig.want(rec, http.StatusOK)
	if got := decodeStep(t, rec.Body.String()); got.TimeLimit != nil {
		t.Errorf("a null patch left time_limit %v", *got.TimeLimit)
	}
	j := rig.add(rig.flowA, map[string]any{"name": "Wait", "kind": "join"})
	if got := patch(j.ID, map[string]any{"time_limit": 600}).Code; got != http.StatusUnprocessableEntity {
		t.Errorf("a join's time limit by patch: %d, want 422", got)
	}
}

func TestTimeLimitYAMLRoundTrip(t *testing.T) {
	t.Parallel()
	w, steps, links, callee := yamlFixture()
	steps[0].TimeLimit = timeLimitOf(900)
	first, err := ExportWorkflowYAML(w, steps, links, callee, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), "time_limit: 900") {
		t.Fatalf("export lacks time_limit:\n%s", first)
	}
	doc, probs := ImportWorkflowYAML(first)
	if len(probs) > 0 {
		t.Fatalf("import refused its own export: %v\n%s", probs, first)
	}
	if tl := doc.Steps[0].TimeLimit; tl == nil || *tl != 900 {
		t.Fatalf("imported time_limit = %v", tl)
	}
	second, err := marshalDoc(*doc)
	if err != nil || string(first) != string(second) {
		t.Fatalf("export, import, marshal changed the file (%v):\n--- first\n%s--- second\n%s", err, first, second)
	}
	steps[0].TimeLimit = pgtype.Int4{}
	plain, err := ExportWorkflowYAML(w, steps, links, callee, nil)
	if err != nil || strings.Contains(string(plain), "time_limit") {
		t.Fatalf("no limit is in the export (%v):\n%s", err, plain)
	}
}

func TestTimeLimitYAMLImport(t *testing.T) {
	t.Parallel()
	step := func(extra string) string {
		return "version: 1\nname: F\nsteps:\n  - key: a\n    name: A\n" + extra
	}
	doc, probs := ImportWorkflowYAML([]byte(step("    time_limit: 86400\n")))
	if len(probs) > 0 || doc.Steps[0].TimeLimit == nil || *doc.Steps[0].TimeLimit != 86400 {
		t.Fatalf("time_limit 86400: %v %+v", probs, doc)
	}
	for y, msg := range map[string]string{
		"    time_limit: 30\n":                 "time_limit must be from 60 to 86400 seconds",
		"    time_limit: 90000\n":              "time_limit must be from 60 to 86400 seconds",
		"    kind: join\n    time_limit: 60\n": "has no time_limit",
	} {
		doc, probs := ImportWorkflowYAML([]byte(step(y)))
		ok := false
		for _, p := range probs {
			ok = ok || (p.Path == "steps[0].time_limit" && strings.Contains(p.Message, msg))
		}
		if doc != nil || !ok {
			t.Errorf("%q: want a problem at steps[0].time_limit, got %v", y, probs)
		}
	}
}
