package server

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	harnessv1 "github.com/andrewmyhre/huddle/harness/gen/harnessv1"
)

// IMM-3453 (plan row P4): a change made through one replica reaches the runs
// of another, over one database. Runs only where HUDDLE_TEST_DATABASE_URL is
// set (CI).

// lockedRuleSink is a harness that keeps the rule lists it is given.
type lockedRuleSink struct {
	LabSession
	mu  sync.Mutex
	got [][]string
}

func (s *lockedRuleSink) SetPermissionRules(_ context.Context, rules []*harnessv1.PermissionRule) error {
	var l []string
	for _, r := range rules {
		l = append(l, ruleText(r.GetToolName(), r.GetRuleContent()))
	}
	slices.Sort(l)
	s.mu.Lock()
	s.got = append(s.got, l)
	s.mu.Unlock()
	return nil
}

// lastHas reports whether the latest push held rule. The effective list also
// holds the install rules a migration seeds (000072), so it is never empty:
// the tests look for one rule, not for an empty list.
func (s *lockedRuleSink) lastHas(rule string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.got) > 0 && slices.Contains(s.got[len(s.got)-1], rule)
}

func (s *lockedRuleSink) pushes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.got)
}

type replica struct {
	api  *SessionAPI
	l    *db.Listener
	sink *lockedRuleSink
}

// newReplica is one process: a SessionAPI over pool with its own Listener,
// hosting one run of project.
func newReplica(t *testing.T, _ any, run bool, project string, mk func() (*SessionAPI, *db.Listener)) *replica {
	t.Helper()
	api, l := mk()
	rep := &replica{api: api, l: l, sink: &lockedRuleSink{}}
	if run {
		id := uuidString(newTestUUID(t))
		r := &sessionRun{c: api.runner, idStr: id, projectID: project, session: rep.sink, log: zap.NewNop(),
			finished: make(chan struct{}), stopReq: make(chan struct{}), autoKick: make(chan struct{}, 1)}
		api.runner.mu.Lock()
		api.runner.active[id] = r
		api.runner.mu.Unlock()
	}
	return rep
}

func runPushEventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRunPushReachesRunsOfAnotherReplica(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	project := newTestUUID(t)
	if _, err := q.CreateProject(ctx, sqlc.CreateProjectParams{ID: project, Slug: "run-push", Name: "run push", CreatedBy: testSub, OrganizationID: db.DefaultOrganization()}); err != nil {
		t.Fatal(err)
	}
	rule, err := q.AddProjectPermissionRule(ctx, sqlc.AddProjectPermissionRuleParams{ID: newTestUUID(t), ProjectID: project, ToolName: "Bash", RuleContent: "make", CreatedBy: testSub})
	if err != nil {
		t.Fatal(err)
	}
	madeRule := ruleText("Bash", "make")
	mk := func() (*SessionAPI, *db.Listener) {
		l := db.NewListener(pool, db.ListenerOptions{Coalesce: 20 * time.Millisecond})
		return NewSessionAPI(pool, nil, zap.NewNop()).WithRunPushFanout(l), l
	}
	a := newReplica(t, nil, false, uuidString(project), mk) // takes the write, hosts no run
	b := newReplica(t, nil, true, uuidString(project), mk)  // hosts the run

	// A payload seen by a third subscriber on B's listener: kind and ids only.
	var seenMu sync.Mutex
	var seen []string
	b.l.Subscribe(RunPushChannel, func(_ context.Context, p []string) error {
		seenMu.Lock()
		seen = append(seen, p...)
		seenMu.Unlock()
		return nil
	})

	lctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, r := range []*replica{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); _ = r.l.Run(lctx, nil) }()
	}
	t.Cleanup(func() { cancel(); wg.Wait() })

	// The first resync gives B's run the current rules.
	runPushEventually(t, "the resync never gave the run its rules", func() bool { return b.sink.lastHas(madeRule) })
	base := b.sink.pushes()

	// A revoke through A: the rule is deleted, then A is told.
	if _, err := q.DeleteProjectPermissionRule(ctx, sqlc.DeleteProjectPermissionRuleParams{ID: rule.ID, ProjectID: project}); err != nil {
		t.Fatal(err)
	}
	a.api.ProjectRulesChanged(ctx, project, true)
	runPushEventually(t, "B's run never got the revocation", func() bool { return b.sink.pushes() > base && !b.sink.lastHas(madeRule) })

	// No rule content in the payload.
	seenMu.Lock()
	defer seenMu.Unlock()
	if len(seen) == 0 {
		t.Fatal("B saw no run_push notification")
	}
	for _, p := range seen {
		if strings.Contains(p, "make") || strings.Contains(p, "Bash") {
			t.Errorf("payload %q carries rule content", p)
		}
	}
}

// A resync (a reconnect, here a fresh Run) pushes the current state to every
// local run, even for a change whose notification was lost.
func TestRunPushResyncRepushesLocalRuns(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	project := newTestUUID(t)
	if _, err := q.CreateProject(ctx, sqlc.CreateProjectParams{ID: project, Slug: "run-push-resync", Name: "run push resync", CreatedBy: testSub, OrganizationID: db.DefaultOrganization()}); err != nil {
		t.Fatal(err)
	}
	mk := func() (*SessionAPI, *db.Listener) {
		l := db.NewListener(pool, db.ListenerOptions{Coalesce: 20 * time.Millisecond})
		return NewSessionAPI(pool, nil, zap.NewNop()).WithRunPushFanout(l), l
	}
	editRule := ruleText("Edit", "")
	b := newReplica(t, nil, true, uuidString(project), mk)
	// A rule written with no notification at all.
	if _, err := q.AddProjectPermissionRule(ctx, sqlc.AddProjectPermissionRuleParams{ID: newTestUUID(t), ProjectID: project, ToolName: "Edit", RuleContent: "", CreatedBy: testSub}); err != nil {
		t.Fatal(err)
	}
	lctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = b.l.Run(lctx, nil) }()
	t.Cleanup(func() { cancel(); <-done })
	runPushEventually(t, "the resync never re-pushed to the local run", func() bool { return b.sink.lastHas(editRule) })
}
