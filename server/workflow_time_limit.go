package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// A step's time limit (IMM-3530, docs/workflows.md "Time limits").
//
// A prompt, sub_workflow or for_each step may set time_limit, in seconds. The
// deadline of one execution is its row's started_at plus the limit: derived
// from a stored time, so it is the same deadline after an API restart and on
// whichever replica holds the run's lease (the only one that walks it). The
// helper goroutine of the execution runs under a context the deadline
// cancels with a stepTimeout cause. On expiry a prompt step's session is
// stopped, a sub_workflow or for_each step's child runs are cancelled with
// their trees, and then the row ends failed with the reason, which fails the
// branch (and the run) as any failed step does. A step that finished just as
// the deadline came keeps its answer: only a step still waiting fails.
//
// Each execution has its own row and started_at, so a step that runs again
// (a loop's next round, a new run) gets a fresh deadline.

// stepClock is the engine's time: the wall clock, or a fake in tests.
type stepClock interface {
	Now() time.Time
	// AfterFunc calls f after d on its own goroutine; stop cancels it.
	AfterFunc(d time.Duration, f func()) (stop func() bool)
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func (wallClock) AfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, f).Stop
}

func (e *WorkflowEngine) clockOf() stepClock {
	if e.clock != nil {
		return e.clock
	}
	return wallClock{}
}

// timeLimited is whether a kind may have a time limit: a gate waits for a
// person and a join for its branches, so neither has one.
func timeLimited(kind string) bool {
	switch kind {
	case "", kindPrompt, kindSubWorkflow, kindForEach:
		return true
	}
	return false
}

// stepTimeout is the cause of a step's context when its time limit passed.
type stepTimeout struct {
	step  string
	limit int
}

func (t stepTimeout) Error() string { return t.reason() }

// reason is the failure as the run reads it.
func (t stepTimeout) reason() string {
	return fmt.Sprintf("step %q ran past its time limit of %s", t.step, formatTimeLimit(t.limit))
}

// formatTimeLimit writes seconds as hours, minutes and seconds: 90 is
// "1 minute 30 seconds", 3600 is "1 hour".
func formatTimeLimit(seconds int) string {
	if seconds <= 0 {
		return "0 seconds"
	}
	unit := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	var parts []string
	if h := seconds / 3600; h > 0 {
		parts = append(parts, unit(h, "hour"))
	}
	if m := seconds % 3600 / 60; m > 0 {
		parts = append(parts, unit(m, "minute"))
	}
	if s := seconds % 60; s > 0 {
		parts = append(parts, unit(s, "second"))
	}
	return strings.Join(parts, " ")
}

// stepDeadline is the deadline of one execution: its started_at plus the
// step's limit. ok is false when the step has none. A row with no started_at
// (none the engine writes) counts from now.
func (e *WorkflowEngine) stepDeadline(step *RunSnapshotStep, exec sqlc.WorkflowRunStep) (time.Time, bool) {
	if step.TimeLimit <= 0 || !timeLimited(step.Kind) {
		return time.Time{}, false
	}
	start := e.clockOf().Now()
	if exec.StartedAt.Valid {
		start = exec.StartedAt.Time
	}
	return start.Add(time.Duration(step.TimeLimit) * time.Second), true
}

// withTimeLimit is ctx cancelled at the execution's deadline with a
// stepTimeout cause; a deadline already past (a resume after it) cancels it
// at once. release frees the timer. A step with no limit gets ctx itself.
func (e *WorkflowEngine) withTimeLimit(ctx context.Context, step *RunSnapshotStep, exec sqlc.WorkflowRunStep) (context.Context, func()) {
	deadline, ok := e.stepDeadline(step, exec)
	if !ok {
		return ctx, func() {}
	}
	tctx, cancel := context.WithCancelCause(ctx)
	cause := stepTimeout{step: step.Name, limit: step.TimeLimit}
	left := deadline.Sub(e.clockOf().Now())
	if left <= 0 {
		cancel(cause)
		return tctx, func() { cancel(nil) }
	}
	stop := e.clockOf().AfterFunc(left, func() { cancel(cause) })
	return tctx, func() {
		stop()
		cancel(nil)
	}
}

// timedOut says whether a step's helper ended because its time limit passed:
// the step returned its context's error, the cause is a stepTimeout, and the
// branch's own context (outer) is still live, so it was not a cancel or a
// shutdown. A step that finished, or failed on its own, is not timed out.
func timedOut(err error, tctx, outer context.Context) (stepTimeout, bool) {
	if err == nil || outer.Err() != nil || !errors.Is(err, context.Canceled) {
		return stepTimeout{}, false
	}
	var t stepTimeout
	if errors.As(context.Cause(tctx), &t) {
		return t, true
	}
	return stepTimeout{}, false
}

// failTimedOut ends an execution whose time limit passed: what it runs is
// stopped first (its session, or its child runs with their trees), then its
// row ends failed with the reason. In that order so a crash between the two
// leaves a running row, which a restart resumes past its deadline and ends the
// same way. It returns the branch's failure, or errRunClosed when the row had
// already ended (a cancel).
func (w *runWalk) failTimedOut(outer context.Context, x sqlc.WorkflowRunStep, t stepTimeout) error {
	e := w.e
	ctx, cancel := context.WithTimeout(context.WithoutCancel(outer), 30*time.Second)
	defer cancel()
	if x.SessionID.Valid {
		if err := e.steps.StopStep(ctx, x.SessionID); err != nil {
			e.log.Warn("workflow run: stop a timed-out step's session failed", zap.String("run", uuidString(w.run.ID)), zap.Error(err))
		}
	}
	if x.StepKind == kindSubWorkflow || x.StepKind == kindForEach {
		w.cancelChildren(ctx, x)
	}
	reason := t.reason()
	n, err := e.q.FinishWorkflowRunStep(ctx, sqlc.FinishWorkflowRunStepParams{ID: x.ID, Status: RunFailed, Error: reason})
	if err != nil {
		return fmt.Errorf("record the timed-out step: %w", err)
	}
	if n == 0 {
		return errRunClosed
	}
	e.log.Info("workflow step ran past its time limit", zap.String("run", uuidString(w.run.ID)), zap.String("step", t.step), zap.Int("time_limit", t.limit))
	return stepFailure{reason}
}

// timeLimitAnswer is the helper's result after a time-out check: a timed-out
// step's failure in place of the context error it returned.
func (w *runWalk) timeLimitAnswer(answer pgtype.UUID, err error, tctx, outer context.Context, x sqlc.WorkflowRunStep) (pgtype.UUID, error) {
	t, ok := timedOut(err, tctx, outer)
	if !ok {
		return answer, err
	}
	return pgtype.UUID{}, w.failTimedOut(outer, x, t)
}
