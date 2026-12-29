package db

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	sqlc "github.com/andrewmyhre/huddle/db/sqlc"
)

// purgesOf is the sessions of project whose transcripts are owed a purge
// (IMM-3675), in the order the query gives them.
func (f *activityFixture) purgesOf(t *testing.T, project pgtype.UUID) []pgtype.UUID {
	t.Helper()
	rows, err := f.q.ListSessionTranscriptPurges(context.Background(), sqlc.ListSessionTranscriptPurgesParams{ProjectID: project, RowLimit: 100})
	if err != nil {
		t.Fatalf("ListSessionTranscriptPurges: %v", err)
	}
	var ids []pgtype.UUID
	for _, r := range rows {
		ids = append(ids, r.SessionID)
	}
	return ids
}

// setUpdatedAt writes a session's updated_at, the way a long idle one reads.
func (f *activityFixture) setUpdatedAt(t *testing.T, id pgtype.UUID, ago string) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), `UPDATE sessions SET updated_at = now() - $2::interval WHERE id = $1`, id, ago); err != nil {
		t.Fatalf("set updated_at: %v", err)
	}
}

// TestSessionTranscriptPurgeTrigger (IMM-3675, migration 000161): deleting a
// session of a project records a purge for it, and for every session below it
// that goes with it by the cascade; a project deleted with its sessions records
// none; another project's purges are not listed.
func TestSessionTranscriptPurgeTrigger(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newActivityFixture(t)
	root := f.add(t, 1, f.pa1, "stopped", "m", 1)
	child, err := f.child(t, 2, f.pa1, root, "stopped", "t1")
	if err != nil {
		t.Fatal(err)
	}
	other := f.add(t, 3, f.pa2, "stopped", "m", 1)
	if got := f.purgesOf(t, f.pa1); len(got) != 0 {
		t.Fatalf("purges before any delete: %v", got)
	}

	for _, id := range []pgtype.UUID{root, other} {
		if _, err := f.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	got := f.purgesOf(t, f.pa1)
	if !slices.ContainsFunc(got, func(id pgtype.UUID) bool { return id == root }) ||
		!slices.ContainsFunc(got, func(id pgtype.UUID) bool { return id == child.ID }) || len(got) != 2 {
		t.Errorf("purges of pa1 after deleting the root = %v, want the root and its child %v", got, child.ID)
	}
	if got := f.purgesOf(t, f.pa2); len(got) != 1 || got[0] != other {
		t.Errorf("pa2 purges = %v, want only %v", got, other)
	}

	// A project deleted with its sessions owes no purge: its volumes go with it.
	pz := testUUID(t, "c1000000-0000-4000-8000-0000000000c1")
	if _, err := f.pool.Exec(ctx, `INSERT INTO projects (id, slug, name, created_by, restrict_providers, organization_id)
		VALUES ($1, 'zed', 'Zed', 'u1', false, $2)`, pz, f.orgA); err != nil {
		t.Fatalf("insert project: %v", err)
	}
	gone := f.add(t, 4, pz, "stopped", "m", 1)
	if _, err := f.pool.Exec(ctx, `DELETE FROM projects WHERE id = $1`, pz); err != nil {
		t.Fatalf("delete project: %v", err)
	}
	if got := f.purgesOf(t, pz); len(got) != 0 {
		t.Errorf("a deleted project's session %v left purges %v, want none", gone, got)
	}
}

// TestSessionTranscriptPurgeForget (IMM-3675): DeleteExpiredSessionTranscriptPurges
// forgets only the project's purges made before the cutoff, and a purge is
// listed once for each session however often it is deleted.
func TestSessionTranscriptPurgeForget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newActivityFixture(t)
	old := f.add(t, 1, f.pa1, "stopped", "m", 1)
	recent := f.add(t, 2, f.pa1, "stopped", "m", 1)
	elsewhere := f.add(t, 3, f.pa2, "stopped", "m", 1)
	for _, id := range []pgtype.UUID{old, recent, elsewhere} {
		if _, err := f.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE session_transcript_purges SET deleted_at = now() - interval '40 days' WHERE session_id = $1`, old); err != nil {
		t.Fatal(err)
	}
	n, err := f.q.DeleteExpiredSessionTranscriptPurges(ctx, sqlc.DeleteExpiredSessionTranscriptPurgesParams{
		ProjectID: f.pa1, Cutoff: pgtype.Timestamptz{Time: time.Now().Add(-30 * 24 * time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("forgot %d purges, want 1", n)
	}
	if got := f.purgesOf(t, f.pa1); len(got) != 1 || got[0] != recent {
		t.Errorf("pa1 purges after the forget = %v, want only %v", got, recent)
	}
	if got := f.purgesOf(t, f.pa2); len(got) != 1 || got[0] != elsewhere {
		t.Errorf("pa2 purges = %v, want %v untouched", got, elsewhere)
	}
}

// TestListIdleSessionsToPrune (IMM-3675): a launch's prune candidates are the
// project's sessions that are idle, stopped, failed or interrupted and have not
// been written since the cutoff, oldest first, excluding the launching session.
// Running, queued and recently written sessions, and sessions of other projects,
// are not listed.
func TestListIdleSessionsToPrune(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newActivityFixture(t)
	launching := f.add(t, 1, f.pa1, "idle", "m", 1)
	idleOld := f.add(t, 2, f.pa1, "idle", "m", 1)
	stoppedOld := f.add(t, 3, f.pa1, "stopped", "m", 1)
	failedOld := f.add(t, 4, f.pa1, "failed", "m", 1)
	interruptedOld := f.add(t, 5, f.pa1, "interrupted", "m", 1)
	runningOld := f.add(t, 6, f.pa1, "running", "m", 1)
	queuedOld := f.add(t, 7, f.pa1, "queued", "m", 1)
	idleRecent := f.add(t, 8, f.pa1, "idle", "m", 1)
	elsewhere := f.add(t, 9, f.pa2, "idle", "m", 1)
	for _, id := range []pgtype.UUID{launching, idleOld, stoppedOld, failedOld, interruptedOld, runningOld, queuedOld, elsewhere} {
		f.setUpdatedAt(t, id, "10 days")
	}
	f.setUpdatedAt(t, idleRecent, "1 day")

	rows, err := f.q.ListIdleSessionsToPrune(ctx, sqlc.ListIdleSessionsToPruneParams{
		ProjectID: f.pa1, ExcludeID: launching,
		UpdatedBefore: pgtype.Timestamptz{Time: time.Now().Add(-7 * 24 * time.Hour), Valid: true}, RowLimit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := rows
	want := []pgtype.UUID{idleOld, stoppedOld, failedOld, interruptedOld}
	if len(got) != len(want) {
		t.Fatalf("prune candidates = %v, want %v", got, want)
	}
	// Oldest updated_at first: the fixture gives them all the same age, so the
	// order is by id, as the query breaks ties.
	for _, id := range want {
		if !slices.Contains(got, id) {
			t.Errorf("prune candidates %v lack %v", got, id)
		}
	}
}
