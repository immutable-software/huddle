package server

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// TestHideArchiveOverPostgres runs the hide and archive queries against
// Postgres (IMM-3326): a hide is per person and idempotent, an archive is
// everyone's and idempotent, every list query leaves out what it should and
// brings it back when asked, a single read is unaffected, and a hide or an
// archive goes with its session or run.
func TestHideArchiveOverPostgres(t *testing.T) {
	t.Parallel()
	f := newEngineFix(t, always("Ok"))
	ctx := context.Background()
	mk := func() pgtype.UUID {
		id, _ := newUUID()
		if _, err := f.q.CreateSession(ctx, sqlc.CreateSessionParams{ID: id, ProjectID: f.project, CreatedBy: "u", HarnessKind: LabHarnessClaude, ProviderName: "p", Model: "m", Status: "idle"}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	s1, s2 := mk(), mk()
	r1 := f.insertRun(f.snapshot(flowSpec{names: []string{"A"}}), nil, RunPending)
	r2 := f.insertRun(f.snapshot(flowSpec{names: []string{"A"}}), nil, RunPending)
	store := pgWorkflowRunStore{pool: f.pool, Queries: f.q}

	sessionList := func(viewer string, archived, hidden bool) int {
		t.Helper()
		rows, err := f.q.ListSessionsByProject(ctx, sqlc.ListSessionsByProjectParams{ProjectID: f.project, RowLimit: 50, Viewer: viewer, IncludeArchived: archived, IncludeHidden: hidden})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	activity := func(viewer string, archived, hidden bool) int {
		t.Helper()
		rows, err := f.q.ListActivity(ctx, sqlc.ListActivityParams{Viewer: viewer, Statuses: []string{SessionIdle}, AllProjects: true, ProjectID: f.project,
			IncludeArchived: archived, IncludeHidden: hidden, RowLimit: 50})
		if err != nil {
			t.Fatal(err)
		}
		open, err := f.q.ListOpenActivity(ctx, sqlc.ListOpenActivityParams{Viewer: viewer, AllProjects: true, ProjectID: f.project,
			IncludeArchived: archived, IncludeHidden: hidden, RowLimit: 50})
		if err != nil {
			t.Fatal(err)
		}
		if len(open) != len(rows) {
			t.Errorf("ListOpenActivity returned %d, ListActivity %d", len(open), len(rows))
		}
		counts, err := f.q.CountActivityByStatus(ctx, sqlc.CountActivityByStatusParams{Viewer: viewer, AllProjects: true, ProjectID: f.project,
			IncludeArchived: archived, IncludeHidden: hidden})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, c := range counts {
			n += int(c.Total)
		}
		if n != len(rows) {
			t.Errorf("CountActivityByStatus counted %d, ListActivity returned %d", n, len(rows))
		}
		live, err := f.q.ListLiveActivityIDs(ctx, sqlc.ListLiveActivityIDsParams{Viewer: viewer, AllProjects: true, ProjectID: f.project,
			IncludeArchived: archived, IncludeHidden: hidden})
		if err != nil {
			t.Fatal(err)
		}
		if len(live) != len(rows) {
			t.Errorf("ListLiveActivityIDs returned %d, ListActivity %d", len(live), len(rows))
		}
		return len(rows)
	}
	runList := func(viewer string, archived, hidden bool) int {
		t.Helper()
		rows, err := f.q.ListWorkflowRuns(ctx, sqlc.ListWorkflowRunsParams{ProjectID: f.project, RowLimit: 50, Viewer: viewer, IncludeArchived: archived, IncludeHidden: hidden})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	orgRunList := func(viewer string, archived, hidden bool) int {
		t.Helper()
		rows, err := f.q.ListOrganizationWorkflowRuns(ctx, sqlc.ListOrganizationWorkflowRunsParams{ProjectIds: []pgtype.UUID{f.project}, RowLimit: 50, Viewer: viewer, IncludeArchived: archived, IncludeHidden: hidden})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	// check asserts each list's size for alice and bob, as {default, +archived, +hidden}.
	check := func(what string, alice, bob [3]int) {
		t.Helper()
		for i, v := range []string{"alice", "bob"} {
			want := [3]int{alice[0], alice[1], alice[2]}
			if i == 1 {
				want = bob
			}
			for name, list := range map[string]func(string, bool, bool) int{"sessions": sessionList, "activity": activity, "runs": runList, "org runs": orgRunList} {
				got := [3]int{list(v, false, false), list(v, true, false), list(v, false, true)}
				if got != want {
					t.Errorf("%s: %s of %s = %v, want %v", what, name, v, got, want)
				}
			}
		}
	}
	check("nothing hidden", [3]int{2, 2, 2}, [3]int{2, 2, 2})

	// Hide s1 and r1 for alice, twice: one row each, and bob sees both.
	for i := 0; i < 2; i++ {
		if err := f.q.HideSession(ctx, sqlc.HideSessionParams{UserID: "alice", SessionID: s1}); err != nil {
			t.Fatal(err)
		}
		if err := store.Hide(ctx, f.project, r1, "alice", true); err != nil {
			t.Fatal(err)
		}
	}
	check("alice hid one", [3]int{1, 1, 2}, [3]int{2, 2, 2})
	if ids, _ := f.q.ListHiddenSessionIDs(ctx, sqlc.ListHiddenSessionIDsParams{UserID: "alice", Ids: []pgtype.UUID{s1, s2}}); len(ids) != 1 || ids[0] != s1 {
		t.Errorf("alice's hidden sessions = %v", ids)
	}
	if ids, _ := f.q.ListHiddenSessionIDs(ctx, sqlc.ListHiddenSessionIDsParams{UserID: "bob", Ids: []pgtype.UUID{s1, s2}}); len(ids) != 0 {
		t.Errorf("bob's hidden sessions = %v", ids)
	}
	if ids, _ := store.ListHidden(ctx, "alice", []pgtype.UUID{r1, r2}); len(ids) != 1 || ids[0] != r1 {
		t.Errorf("alice's hidden runs = %v", ids)
	}
	// Bob's unhide, and a second unhide, change nothing for alice.
	if err := f.q.UnhideSession(ctx, sqlc.UnhideSessionParams{UserID: "bob", SessionID: s1}); err != nil {
		t.Fatal(err)
	}
	if err := store.Hide(ctx, f.project, r1, "bob", false); err != nil {
		t.Fatal(err)
	}
	check("bob unhid", [3]int{1, 1, 2}, [3]int{2, 2, 2})
	// Another project's run is not found.
	otherProject, _ := newUUID()
	if err := store.Hide(ctx, otherProject, r1, "alice", true); err != errRunNotFound {
		t.Errorf("hide through another project: %v, want errRunNotFound", err)
	}
	if err := store.Archive(ctx, otherProject, r1, "alice", true); err != errRunNotFound {
		t.Errorf("archive through another project: %v, want errRunNotFound", err)
	}
	// Unhide brings it back.
	for i := 0; i < 2; i++ {
		if err := f.q.UnhideSession(ctx, sqlc.UnhideSessionParams{UserID: "alice", SessionID: s1}); err != nil {
			t.Fatal(err)
		}
		if err := store.Hide(ctx, f.project, r1, "alice", false); err != nil {
			t.Fatal(err)
		}
	}
	check("alice unhid", [3]int{2, 2, 2}, [3]int{2, 2, 2})

	// Archive s2 and r2 for everyone, twice: the first archiver is kept.
	for i, by := range []string{"alice", "bob"} {
		if err := f.q.ArchiveSession(ctx, sqlc.ArchiveSessionParams{SessionID: s2, ArchivedBy: by}); err != nil {
			t.Fatal(err)
		}
		if err := store.Archive(ctx, f.project, r2, by, true); err != nil {
			t.Fatal(err)
		}
		_ = i
	}
	check("archived one", [3]int{1, 2, 1}, [3]int{1, 2, 1})
	var by string
	if err := f.pool.QueryRow(ctx, `SELECT archived_by FROM session_archives WHERE session_id = $1`, s2).Scan(&by); err != nil || by != "alice" {
		t.Errorf("session archived_by = %q, %v, want alice", by, err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT archived_by FROM workflow_runs WHERE id = $1`, r2).Scan(&by); err != nil || by != "alice" {
		t.Errorf("run archived_by = %q, %v, want alice", by, err)
	}
	if ids, _ := f.q.ListArchivedSessionIDs(ctx, []pgtype.UUID{s1, s2}); len(ids) != 1 || ids[0] != s2 {
		t.Errorf("archived sessions = %v", ids)
	}
	// A single read is unaffected, and archiving left the status alone.
	if row, err := f.q.GetSession(ctx, s2); err != nil || row.Status != "idle" {
		t.Errorf("read of an archived session: %v %v", row.Status, err)
	}
	if r, err := store.Get(ctx, f.project, r2); err != nil || !r.Run.ArchivedAt.Valid || r.Run.Status != RunPending {
		t.Errorf("read of an archived run: %+v %v", r.Run, err)
	}
	// Unarchive, twice.
	for i := 0; i < 2; i++ {
		if err := f.q.UnarchiveSession(ctx, s2); err != nil {
			t.Fatal(err)
		}
		if err := store.Archive(ctx, f.project, r2, "bob", false); err != nil {
			t.Fatal(err)
		}
	}
	check("unarchived", [3]int{2, 2, 2}, [3]int{2, 2, 2})
	// The run's archive columns come and go together.
	if _, err := f.pool.Exec(ctx, `UPDATE workflow_runs SET archived_at = now() WHERE id = $1`, r2); err == nil {
		t.Error("archived_at without archived_by was accepted")
	}

	// A hide and an archive go with what they mark.
	if err := f.q.HideSession(ctx, sqlc.HideSessionParams{UserID: "alice", SessionID: s1}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.ArchiveSession(ctx, sqlc.ArchiveSessionParams{SessionID: s1, ArchivedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Hide(ctx, f.project, r1, "alice", true); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DELETE FROM sessions WHERE id = $1`} {
		if _, err := f.pool.Exec(ctx, q, s1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM workflow_runs WHERE id = $1`, r1); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM session_hidden WHERE session_id = $1) + (SELECT count(*) FROM session_archives WHERE session_id = $1) + (SELECT count(*) FROM workflow_run_hidden WHERE workflow_run_id = $2)`, s1, r1).Scan(&n); err != nil || n != 0 {
		t.Errorf("rows left after delete: %d, %v", n, err)
	}
}
