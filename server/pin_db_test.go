package server

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// TestPinsOverPostgres runs the pin queries against Postgres (IMM-3299): a pin
// is per person, pinning twice is one row, unpinning what is not pinned is
// fine, the run pin goes through the run store (404 for another project's
// run), and a pin goes with its session or run.
func TestPinsOverPostgres(t *testing.T) {
	t.Parallel()
	f := newEngineFix(t, always("Ok"))
	ctx := context.Background()
	sid, _ := newUUID()
	if _, err := f.q.CreateSession(ctx, sqlc.CreateSessionParams{ID: sid, ProjectID: f.project, CreatedBy: "u", HarnessKind: LabHarnessClaude, ProviderName: "p", Model: "m", Status: "idle"}); err != nil {
		t.Fatal(err)
	}
	run := f.insertRun(f.snapshot(flowSpec{names: []string{"A"}}), nil, RunFinished)
	store := pgWorkflowRunStore{pool: f.pool, Queries: f.q}

	pinnedSessions := func(user string) int {
		t.Helper()
		ids, err := f.q.ListPinnedSessionIDs(ctx, sqlc.ListPinnedSessionIDsParams{UserID: user, Ids: []pgtype.UUID{sid}})
		if err != nil {
			t.Fatal(err)
		}
		return len(ids)
	}
	pinnedRuns := func(user string) int {
		t.Helper()
		ids, err := store.ListPinned(ctx, user, []pgtype.UUID{run})
		if err != nil {
			t.Fatal(err)
		}
		return len(ids)
	}

	for i := 0; i < 2; i++ {
		if err := f.q.PinSession(ctx, sqlc.PinSessionParams{UserID: "alice", SessionID: sid}); err != nil {
			t.Fatalf("pin session #%d: %v", i, err)
		}
		if err := store.Pin(ctx, f.project, run, "alice", true); err != nil {
			t.Fatalf("pin run #%d: %v", i, err)
		}
	}
	if pinnedSessions("alice") != 1 || pinnedRuns("alice") != 1 {
		t.Errorf("alice: session %d run %d, want 1 1", pinnedSessions("alice"), pinnedRuns("alice"))
	}
	if pinnedSessions("bob") != 0 || pinnedRuns("bob") != 0 {
		t.Error("bob sees alice's pins")
	}
	// Bob's unpin, and a second unpin, leave alice's pin and fail on nothing.
	if err := f.q.UnpinSession(ctx, sqlc.UnpinSessionParams{UserID: "bob", SessionID: sid}); err != nil {
		t.Fatal(err)
	}
	if err := store.Pin(ctx, f.project, run, "bob", false); err != nil {
		t.Fatal(err)
	}
	if pinnedSessions("alice") != 1 || pinnedRuns("alice") != 1 {
		t.Error("bob's unpin removed alice's pin")
	}
	// A run of another project is not found.
	otherProject, _ := newUUID()
	if err := store.Pin(ctx, otherProject, run, "alice", true); err != errRunNotFound {
		t.Errorf("pin through another project: %v, want errRunNotFound", err)
	}
	// Unpin works, twice.
	for i := 0; i < 2; i++ {
		if err := f.q.UnpinSession(ctx, sqlc.UnpinSessionParams{UserID: "alice", SessionID: sid}); err != nil {
			t.Fatal(err)
		}
		if err := store.Pin(ctx, f.project, run, "alice", false); err != nil {
			t.Fatal(err)
		}
	}
	if pinnedSessions("alice") != 0 || pinnedRuns("alice") != 0 {
		t.Error("still pinned after unpin")
	}
	// A pin goes with what it marks.
	if err := f.q.PinSession(ctx, sqlc.PinSessionParams{UserID: "alice", SessionID: sid}); err != nil {
		t.Fatal(err)
	}
	if err := store.Pin(ctx, f.project, run, "alice", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM workflow_runs WHERE id = $1`, run); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM session_pins) + (SELECT count(*) FROM workflow_run_pins)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("pins left after delete: %d, %v", n, err)
	}
}
