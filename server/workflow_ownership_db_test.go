package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Workflow run ownership over Postgres (IMM-3463, multiple replicas P13): the
// lease on workflow_runs, forwarding to the owner, the tree semaphore counted
// from the rows and the recovery of a dead owner's runs.

// replicaEngine is a second (third...) engine on the fixture's database,
// standing for another replica: its own boot id, registered live, its own base
// context so a test can stop it without touching the others.
func (f *engineFix) replicaEngine(boot string) (*WorkflowEngine, context.CancelFunc) {
	f.t.Helper()
	if err := f.q.UpsertReplica(f.ctx, sqlc.UpsertReplicaParams{BootID: boot, PodName: boot, PodIp: "10.0.0.1", Address: "10.0.0.1:8080"}); err != nil {
		f.t.Fatal(err)
	}
	e := NewWorkflowEngine(f.pool, f.fake, func(context.Context, string, pgtype.UUID, Permission) bool { return true }, nil)
	e.bootID = boot
	e.gatePollOverride = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(f.ctx)
	e.base = ctx
	f.t.Cleanup(func() { cancel(); e.Wait() })
	return e, cancel
}

func (f *engineFix) killReplica(boot string) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, `UPDATE api_replicas SET heartbeat_at = now() - interval '5 minutes' WHERE boot_id = $1`, boot); err != nil {
		f.t.Fatal(err)
	}
}

func (f *engineFix) ownerOf(id pgtype.UUID) string { return f.get(id).OwnerBootID.String }

func (e *WorkflowEngine) works(run pgtype.UUID) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.active[run]
	return ok
}

func (f *engineFix) gateSnapshot() WorkflowRunSnapshot {
	snap := f.snapshot(gateFlow())
	for i := range snap.Steps {
		if snap.Steps[i].Name == "G" {
			snap.Steps[i].OutputFields = []OutputField{{Name: "decision", Label: "Decision", Type: fieldText}}
		}
	}
	return snap
}

// Two engines on one database: only the one that claims the run advances it.
func TestWorkflowLeaseOnlyOwnerAdvancesOverPostgres(t *testing.T) {
	t.Parallel()
	f := newEngineFix(t, always("Ok"))
	a, _ := f.replicaEngine("repl-a")
	b, _ := f.replicaEngine("repl-b")
	id := f.insertRun(f.gateSnapshot(), map[string]string{"ticket": "T-1"}, RunPending)
	if err := a.Start(f.ctx, id); err != nil {
		t.Fatal(err)
	}
	// The run is leased to a live replica: b's start, and its sweep, leave it.
	if err := b.Start(f.ctx, id); err != nil {
		t.Fatal(err)
	}
	if n, err := b.recoverOrphans(f.ctx); err != nil || n != 0 {
		t.Fatalf("b took %d runs of a live replica (%v)", n, err)
	}
	f.waitTrail(id, "A:finished:Any", "G:waiting:")
	if b.works(id) || !a.works(id) {
		t.Fatalf("a works the run: %v, b works it: %v", a.works(id), b.works(id))
	}
	if got := f.ownerOf(id); got != "repl-a" {
		t.Fatalf("owner %q, want repl-a", got)
	}
	if n := f.fake.launchCount(); n != 1 {
		t.Fatalf("%d sessions launched, want 1 (one engine walks the run)", n)
	}
}

// Many replicas claiming one run at once: exactly one wins.
func TestWorkflowClaimIsExclusiveOverPostgres(t *testing.T) {
	t.Parallel()
	f := newEngineFix(t, always("Ok"))
	id := f.insertRun(f.gateSnapshot(), nil, RunPending)
	var engines []*WorkflowEngine
	for _, boot := range []string{"c1", "c2", "c3", "c4"} {
		e, _ := f.replicaEngine(boot)
		engines = append(engines, e)
	}
	var wg sync.WaitGroup
	won := make(chan string, len(engines))
	for _, e := range engines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := e.q.ClaimWorkflowRun(f.ctx, sqlc.ClaimWorkflowRunParams{ID: id, OwnerBootID: e.owner()})
			if err == nil && n == 1 {
				won <- e.bootID
			}
		}()
	}
	wg.Wait()
	close(won)
	var winners []string
	for w := range won {
		winners = append(winners, w)
	}
	if len(winners) != 1 {
		t.Fatalf("%d replicas claimed the run: %v, want 1", len(winners), winners)
	}
	if got := f.ownerOf(id); got != winners[0] {
		t.Fatalf("owner %q, winner %q", got, winners[0])
	}
}

// A gate answered through the replica that does not own the run reaches the
// owner, which finishes the run.
func TestWorkflowGateAnswerOnOtherReplicaReachesOwnerOverPostgres(t *testing.T) {
	t.Parallel()
	f := newEngineFix(t, always("Ok"))
	a, _ := f.replicaEngine("repl-a")
	b, _ := f.replicaEngine("repl-b")
	snap := f.gateSnapshot()
	id := f.insertRun(snap, map[string]string{"ticket": "T-1"}, RunPending)
	if err := a.Start(f.ctx, id); err != nil {
		t.Fatal(err)
	}
	f.waitTrail(id, "A:finished:Any", "G:waiting:")
	rows, _ := f.q.ListWorkflowRunStepsForEngine(f.ctx, id)
	gate := rows[1]
	// The request lands on b (its runner), not on the owner.
	api := NewWorkflowRunAPI(f.pool, nil).WithRunner(b)
	x := &AnswerWorkflowGateInput{ProjectID: uuidString(f.project), RunID: uuidString(id), ExecutionID: uuidString(gate.ID)}
	x.Body.AnswerID = answerIDOf(snap, "G", "Approve")
	if _, err := api.AnswerGate(noteRequestSession(f.ctx, &Session{UserID: testSub}), x); err != nil {
		t.Fatal(err)
	}
	f.waitFor("the owner finishing the run", func() bool { return f.get(id).Status == RunFinished })
	f.waitTrail(id, "A:finished:Any", "G:finished:Approve", "B:finished:Any")
	if b.works(id) {
		t.Fatal("the replica that took the answer walked the run")
	}
}

// A request for a run another live replica owns is forwarded there, and only
// there: a run owned here, a final run and a dead owner stay with the handler.
func TestWorkflowForwardRunOverPostgres(t *testing.T) {
	t.Parallel()
	f := newEngineFix(t, always("Ok"))
	a, _ := f.replicaEngine("repl-a")
	var mu sync.Mutex
	var got []string
	owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" hop="+r.Header.Get(HopHeader))
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(owner.Close)
	id := f.insertRun(f.gateSnapshot(), map[string]string{"ticket": "T-1"}, RunPending)
	if err := a.Start(f.ctx, id); err != nil {
		t.Fatal(err)
	}
	f.waitTrail(id, "A:finished:Any", "G:waiting:")

	dir := ownerDirectory{live: []Replica{{BootID: "repl-a", Address: strings.TrimPrefix(owner.URL, "http://")}}}
	fw := NewForwarder(f.q, &dir, nil, nil)
	fw.self = "repl-b"
	path := "/api/v1/projects/" + uuidString(f.project) + "/workflow-runs/" + uuidString(id) + "/cancel"
	do := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("Authorization", "Bearer x")
		fw.Middleware()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })).ServeHTTP(rec, req)
		return rec
	}
	if rec := do(); rec.Code != http.StatusAccepted {
		t.Fatalf("a request for a run another replica owns: %d, want 202 from the owner", rec.Code)
	}
	mu.Lock()
	if len(got) != 1 || !strings.HasSuffix(got[0], "hop=1") || !strings.Contains(got[0], "/workflow-runs/"+uuidString(id)+"/cancel") {
		t.Fatalf("the owner saw %v", got)
	}
	mu.Unlock()
	// The owner itself serves it.
	fw.self = "repl-a"
	if rec := do(); rec.Code != http.StatusTeapot {
		t.Fatalf("on the owner: %d, want the handler's", rec.Code)
	}
	// A dead owner: the handler writes the rows; the sweep recovers the run.
	fw.self = "repl-b"
	dir.live = nil
	if rec := do(); rec.Code != http.StatusTeapot {
		t.Fatalf("a dead owner: %d, want the handler's", rec.Code)
	}
}

type ownerDirectory struct{ live []Replica }

func (d *ownerDirectory) Live(context.Context) ([]Replica, error) { return d.live, nil }

// The tree semaphore is counted from the rows under one lock: replicas racing
// for the last slots take exactly the cap, and a slot frees when its step ends.
func TestWorkflowTreeSemaphoreIsExactOverPostgres(t *testing.T) {
	t.Parallel()
	f := newEngineFix(t, always("Ok"))
	id := f.insertRun(f.gateSnapshot(), nil, RunPending)
	const limit, racers = 3, 12
	slots := []pgTreeSlots{{pool: f.pool}, {pool: f.pool}}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var rows []sqlc.WorkflowRunStep
	full := 0
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			execID, _ := newUUID()
			stepID, _ := newUUID()
			row, err := slots[i%len(slots)].insertPrompt(f.ctx, sqlc.InsertWorkflowRunStepParams{
				ID: execID, RunID: id, Seq: int32(i), StepID: stepID, StepName: "S", StepKind: kindPrompt,
			}, id, limit)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				rows = append(rows, row)
			case errors.Is(err, errTreeFull):
				full++
			default:
				t.Errorf("insert: %v", err)
			}
		}()
	}
	wg.Wait()
	if len(rows) != limit || full != racers-limit {
		t.Fatalf("%d slots taken and %d refused, want %d and %d", len(rows), full, limit, racers-limit)
	}
	if n, err := f.q.CountWorkflowTreeSessions(f.ctx, id); err != nil || n != limit {
		t.Fatalf("counted %d (%v), want %d", n, err, limit)
	}
	// An ended step frees its slot for whichever replica asks next.
	if n, err := f.q.FinishWorkflowRunStep(f.ctx, sqlc.FinishWorkflowRunStepParams{ID: rows[0].ID, Status: RunFinished}); err != nil || n != 1 {
		t.Fatalf("finish: %d %v", n, err)
	}
	execID, _ := newUUID()
	stepID, _ := newUUID()
	if _, err := slots[1].insertPrompt(f.ctx, sqlc.InsertWorkflowRunStepParams{ID: execID, RunID: id, Seq: racers, StepID: stepID, StepName: "S", StepKind: kindPrompt}, id, limit); err != nil {
		t.Fatalf("the freed slot was not taken: %v", err)
	}
	if _, err := slots[0].insertPrompt(f.ctx, sqlc.InsertWorkflowRunStepParams{ID: execID, RunID: id, Seq: racers + 1, StepID: stepID, StepName: "S", StepKind: kindPrompt}, id, limit); !errors.Is(err, errTreeFull) {
		t.Fatalf("over the cap again: %v, want errTreeFull", err)
	}
}

// A run whose owner died is taken over by a live replica, which carries it on:
// the gate answered afterwards finishes it there.
func TestWorkflowDeadOwnerRunIsRecoveredOverPostgres(t *testing.T) {
	t.Parallel()
	f := newEngineFix(t, always("Ok"))
	a, stopA := f.replicaEngine("repl-a")
	b, _ := f.replicaEngine("repl-b")
	snap := f.gateSnapshot()
	id := f.insertRun(snap, map[string]string{"ticket": "T-1"}, RunPending)
	if err := a.Start(f.ctx, id); err != nil {
		t.Fatal(err)
	}
	f.waitTrail(id, "A:finished:Any", "G:waiting:")
	f.waitFor("the run waiting", func() bool { return f.get(id).Status == RunWaiting })
	// While a is alive b leaves the run alone.
	if n, err := b.recoverOrphans(f.ctx); err != nil || n != 0 {
		t.Fatalf("took %d runs of a live owner (%v)", n, err)
	}
	// a dies: its goroutines stop and its heartbeat goes stale.
	stopA()
	a.Wait()
	f.killReplica("repl-a")
	if n, err := b.recoverOrphans(f.ctx); err != nil || n != 1 {
		t.Fatalf("recovered %d runs (%v), want 1", n, err)
	}
	if got := f.ownerOf(id); got != "repl-b" {
		t.Fatalf("owner %q after the takeover, want repl-b", got)
	}
	f.waitFor("b waiting at the gate", func() bool { return b.works(id) })
	// The recovery did not start the first step's session again.
	if n := f.fake.launchCount(); n != 1 {
		t.Fatalf("%d sessions launched, want the 1 from before", n)
	}
	rows, _ := f.q.ListWorkflowRunStepsForEngine(f.ctx, id)
	x := &AnswerWorkflowGateInput{ProjectID: uuidString(f.project), RunID: uuidString(id), ExecutionID: uuidString(rows[1].ID)}
	x.Body.AnswerID = answerIDOf(snap, "G", "Approve")
	api := NewWorkflowRunAPI(f.pool, nil).WithRunner(b)
	if _, err := api.AnswerGate(noteRequestSession(f.ctx, &Session{UserID: testSub}), x); err != nil {
		t.Fatal(err)
	}
	f.waitFor("the run finished on b", func() bool { return f.get(id).Status == RunFinished })
}

// Begin resumes the runs no live replica holds, and leaves a live replica's.
func TestWorkflowBeginTakesOnlyOrphansOverPostgres(t *testing.T) {
	t.Parallel()
	f := newEngineFix(t, always("Ok"))
	a, _ := f.replicaEngine("repl-a")
	b, _ := f.replicaEngine("repl-b")
	mine := f.insertRun(f.gateSnapshot(), map[string]string{"ticket": "T-1"}, RunPending)
	if err := a.Start(f.ctx, mine); err != nil {
		t.Fatal(err)
	}
	orphan := f.insertRun(f.gateSnapshot(), map[string]string{"ticket": "T-2"}, RunRunning)
	if _, err := f.pool.Exec(f.ctx, `UPDATE workflow_runs SET owner_boot_id = 'gone' WHERE id = $1`, orphan); err != nil {
		t.Fatal(err)
	}
	// Begin replaces the engine's base with the context it is given: give it one
	// the cleanup cancels before replicaEngine's Wait, or the runs b took (their
	// context hangs off that base) would end only after the Wait that waits for them.
	bctx, bcancel := context.WithCancel(f.ctx)
	t.Cleanup(bcancel)
	if err := b.Begin(bctx); err != nil {
		t.Fatal(err)
	}
	f.waitFor("b working the orphan", func() bool { return b.works(orphan) })
	if b.works(mine) {
		t.Fatal("b took a run a live replica holds")
	}
	if got := f.ownerOf(orphan); got != "repl-b" {
		t.Fatalf("orphan owner %q", got)
	}
}
