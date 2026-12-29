package server

import (
	"context"
	"testing"
	"time"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/harness/state"
)

// IMM-3641: an idle session's harness pod is released after
// runner.idleRelease, leaving the session idle and resumable. It never goes
// while a turn runs or waits, a prompt or question waits for a person, a
// sub-agent or a shell is live; 0 disables it.

// fastIdleRelease gives rig's runner a short idle window, looked at every 10ms.
func (rig *convRig) fastIdleRelease(d time.Duration) {
	rig.runner.idleRelease, rig.runner.idleCheck = d, 10*time.Millisecond
}

// setView makes s's live view v.
func (s *fakeLabSession) setView(v state.View) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.view = v
}

// stays fails t if r ends within d.
func stays(t *testing.T, r *sessionRun, d time.Duration, what string) {
	t.Helper()
	select {
	case <-r.finished:
		t.Fatalf("%s: the session was released", what)
	case <-time.After(d):
	}
}

func TestIdleReleaseEndsIdleAndResumes(t *testing.T) {
	t.Parallel()
	rig := newConvRig(t, &sessionPlan{})
	rig.fastIdleRelease(60 * time.Millisecond)
	r := rig.start(t, "hi")
	rig.waitCompleted(t, 1)
	start := time.Now()
	waitDone(t, r)
	if time.Since(start) < 30*time.Millisecond {
		t.Errorf("released after %s, before the idle window", time.Since(start))
	}
	rig.assertStatuses(t, SessionRunning, SessionIdle, SessionIdle)
	sum := rig.store.lastSummary(t)
	if sum.EndReason != SessionEndIdleRelease || sum.ErrorCount != 0 {
		t.Errorf("end reason %q, errors %v; want %q and none", sum.EndReason, sum.Errors, SessionEndIdleRelease)
	}
	if keepsPermissionMode(sumJSON(t, sum)) != SessionEndIdleRelease {
		t.Error("a relaunch after an idle release does not keep the permission mode")
	}
	// Resumable: the next message starts a fresh harness.
	rig.store.mu.Lock()
	last := rig.store.statuses[len(rig.store.statuses)-1]
	rig.store.mu.Unlock()
	if !sessionResumable(last.Status) {
		t.Fatalf("status %s is not resumable", last.Status)
	}
	row := sqlc.Session{ID: r.id, ProjectID: rig.project, Status: last.Status, Summary: last.Summary, Generation: r.gen}
	rig.runner.idleRelease = 0
	r2, _, err := rig.resume(t, row, "again")
	if err != nil {
		t.Fatal(err)
	}
	rig.waitCompleted(t, 2)
	if n := len(rig.launcher.all()); n != 2 {
		t.Errorf("harnesses launched = %d, want 2", n)
	}
	r2.requestStop()
	waitDone(t, r2)
}

func TestIdleReleaseNotMidTurn(t *testing.T) {
	t.Parallel()
	rig := newConvRig(t, &sessionPlan{hang: map[int]bool{1: true}})
	rig.fastIdleRelease(40 * time.Millisecond)
	r := rig.start(t, "hi")
	rig.waitTurnStarted(t)
	stays(t, r, 300*time.Millisecond, "mid-turn")
	if !r.requestStop() {
		t.Fatal("stop refused")
	}
	waitDone(t, r)
}

func TestIdleReleaseZeroDisables(t *testing.T) {
	t.Parallel()
	rig := newConvRig(t, &sessionPlan{})
	rig.runner.idleRelease, rig.runner.idleCheck = 0, 10*time.Millisecond
	r := rig.start(t, "hi")
	rig.waitCompleted(t, 1)
	stays(t, r, 300*time.Millisecond, "disabled")
	r.requestStop()
	waitDone(t, r)
}

// A held prompt, a live sub-agent node, a live child run or a shell each keep
// the pod; once it clears the pod goes.
func TestIdleReleaseHeldBy(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		hold  func(rig *convRig, r *sessionRun, s *fakeLabSession)
		clear func(rig *convRig, r *sessionRun, s *fakeLabSession)
	}{
		"permission prompt": {
			hold: func(_ *convRig, _ *sessionRun, s *fakeLabSession) {
				s.setView(state.View{Roots: []*state.Node{{ID: "root", PermissionRequests: []state.PermissionRequest{{RequestID: "p1"}}}}})
			},
			clear: func(_ *convRig, _ *sessionRun, s *fakeLabSession) { s.setView(state.View{}) },
		},
		"question": {
			hold: func(_ *convRig, _ *sessionRun, s *fakeLabSession) {
				s.setView(state.View{Roots: []*state.Node{{ID: "root", QuestionRequests: []state.QuestionRequest{{RequestID: "q1"}}}}})
			},
			clear: func(_ *convRig, _ *sessionRun, s *fakeLabSession) { s.setView(state.View{}) },
		},
		"running sub-agent": {
			hold: func(_ *convRig, _ *sessionRun, s *fakeLabSession) {
				s.setView(state.View{Roots: []*state.Node{{ID: "root", Children: []*state.Node{{ID: "bg", Background: true}}}}})
			},
			clear: func(_ *convRig, _ *sessionRun, s *fakeLabSession) {
				s.setView(state.View{Roots: []*state.Node{{ID: "root", Children: []*state.Node{{ID: "bg", Terminal: true}}}}})
			},
		},
		"dispatched child": {
			hold: func(rig *convRig, r *sessionRun, _ *fakeLabSession) {
				rig.runner.mu.Lock()
				rig.runner.active["child-x"] = &sessionRun{parentID: r.idStr, idStr: "child-x"}
				rig.runner.mu.Unlock()
			},
			clear: func(rig *convRig, _ *sessionRun, _ *fakeLabSession) {
				rig.runner.mu.Lock()
				delete(rig.runner.active, "child-x")
				rig.runner.mu.Unlock()
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rig := newConvRig(t, &sessionPlan{})
			rig.fastIdleRelease(150 * time.Millisecond)
			r := rig.start(t, "hi")
			rig.waitCompleted(t, 1)
			s := rig.sessionOf(t, r)
			tc.hold(rig, r, s)
			stays(t, r, 450*time.Millisecond, name)
			tc.clear(rig, r, s)
			waitDone(t, r)
			if got := rig.store.lastSummary(t).EndReason; got != SessionEndIdleRelease {
				t.Errorf("end reason %q, want %q", got, SessionEndIdleRelease)
			}
		})
	}
}

func TestIdleReleaseHeldByShell(t *testing.T) {
	t.Parallel()
	rig := newConvRig(t, &sessionPlan{})
	open := make(chan struct{})
	rig.runner.shellLive = func(_ context.Context, id string) bool {
		select {
		case <-open:
			return false
		default:
			return true
		}
	}
	rig.fastIdleRelease(150 * time.Millisecond)
	r := rig.start(t, "hi")
	rig.waitCompleted(t, 1)
	stays(t, r, 450*time.Millisecond, "shell open")
	close(open)
	waitDone(t, r)
}

// requestRelease (the shared path of IMM-3640) refuses a busy run, naming why,
// and releases an idle one at once.
func TestRequestRelease(t *testing.T) {
	t.Parallel()
	rig := newConvRig(t, &sessionPlan{hang: map[int]bool{1: true}})
	r := rig.start(t, "hi")
	rig.waitTurnStarted(t)
	ok, why, err := r.requestRelease(context.Background(), "released")
	if err != nil || ok || why != blockTurn {
		t.Fatalf("mid-turn: released=%v why=%q err=%v", ok, why, err)
	}
	r.requestStop()
	waitDone(t, r)

	rig2 := newConvRig(t, &sessionPlan{})
	r2 := rig2.start(t, "hi")
	rig2.waitCompleted(t, 1)
	waitUntil(t, "idle", func() bool { st, _ := r2.live(); return st == SessionIdle })
	ok, _, err = r2.requestRelease(context.Background(), "released")
	if err != nil || !ok {
		t.Fatalf("idle: released=%v err=%v", ok, err)
	}
	waitDone(t, r2)
	rig2.assertStatuses(t, SessionRunning, SessionIdle, SessionIdle)
}

func sumJSON(t *testing.T, s LabRunSummary) []byte { return mustJSON(t, s) }
