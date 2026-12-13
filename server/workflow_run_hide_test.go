package server

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Hide and Archive on workflow runs (IMM-3326) through the handlers over an
// in-memory store. The SQL is exercised against Postgres in
// TestHideArchiveOverPostgres. Who may archive is the route's permission
// (AgentConversations: Delete), tested in cmd/huddle-go over the real policy.

// hideRunStore is a pinRunStore that also keeps hides and the archive, and
// lists as the SQL does.
type hideRunStore struct {
	*pinRunStore
	hides    map[string]map[pgtype.UUID]bool
	archived map[pgtype.UUID]string
}

func (s *hideRunStore) List(_ context.Context, p sqlc.ListWorkflowRunsParams) ([]sqlc.ListWorkflowRunsRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []sqlc.ListWorkflowRunsRow
	for id, proj := range s.runs {
		if proj != p.ProjectID {
			continue
		}
		_, arch := s.archived[id]
		if (arch && !p.IncludeArchived) || (s.hides[p.Viewer][id] && !p.IncludeHidden) {
			continue
		}
		row := sqlc.ListWorkflowRunsRow{ID: id, ProjectID: proj, Status: "finished", Inputs: []byte(`{}`)}
		row.ArchivedAt = pgtype.Timestamptz{Valid: arch}
		out = append(out, row)
	}
	return out, nil
}

func (s *hideRunStore) Get(ctx context.Context, project, id pgtype.UUID) (runRow, error) {
	r, err := s.pinRunStore.Get(ctx, project, id)
	if err == nil {
		s.mu.Lock()
		_, arch := s.archived[id]
		s.mu.Unlock()
		r.Run.ArchivedAt = pgtype.Timestamptz{Valid: arch}
	}
	return r, err
}

func (s *hideRunStore) Hide(_ context.Context, project, id pgtype.UUID, user string, hidden bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if proj, ok := s.runs[id]; !ok || proj != project {
		return errRunNotFound
	}
	if s.hides == nil {
		s.hides = map[string]map[pgtype.UUID]bool{}
	}
	if s.hides[user] == nil {
		s.hides[user] = map[pgtype.UUID]bool{}
	}
	if hidden {
		s.hides[user][id] = true
	} else {
		delete(s.hides[user], id)
	}
	return nil
}

func (s *hideRunStore) ListHidden(_ context.Context, user string, ids []pgtype.UUID) ([]pgtype.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []pgtype.UUID
	for _, id := range ids {
		if s.hides[user][id] {
			out = append(out, id)
		}
	}
	return out, nil
}

func (s *hideRunStore) Archive(_ context.Context, project, id pgtype.UUID, by string, archived bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if proj, ok := s.runs[id]; !ok || proj != project {
		return errRunNotFound
	}
	if s.archived == nil {
		s.archived = map[pgtype.UUID]string{}
	}
	if archived {
		if _, ok := s.archived[id]; !ok {
			s.archived[id] = by
		}
	} else {
		delete(s.archived, id)
	}
	return nil
}

func TestWorkflowRunHideAndArchive(t *testing.T) {
	proj, other := mustUUID(t, "a0000000-0000-4000-8000-000000000001"), mustUUID(t, "a0000000-0000-4000-8000-000000000002")
	r1, r2, foreign := mustUUID(t, "b0000000-0000-4000-8000-000000000001"), mustUUID(t, "b0000000-0000-4000-8000-000000000002"), mustUUID(t, "b0000000-0000-4000-8000-000000000003")
	store := &hideRunStore{pinRunStore: &pinRunStore{project: proj, other: other, runs: map[pgtype.UUID]pgtype.UUID{r1: proj, r2: proj, foreign: other}}}
	api := NewWorkflowRunAPI(nil, nil)
	api.store = store
	alice := noteRequestSession(context.Background(), &Session{UserID: "alice"})
	bob := noteRequestSession(context.Background(), &Session{UserID: "bob"})
	pid := uuidString(proj)
	in := func(run pgtype.UUID) *WorkflowRunInput {
		return &WorkflowRunInput{ProjectID: pid, RunID: uuidString(run)}
	}

	// flags lists the runs and returns each one's (hidden, archived).
	flags := func(ctx context.Context, archived, hidden bool) map[string][2]bool {
		t.Helper()
		out, err := api.List(ctx, &WorkflowRunsInput{ProjectID: pid, Archived: archived, Hidden: hidden})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][2]bool{}
		for _, r := range out.Body.Runs {
			got[r.ID] = [2]bool{r.Hidden, r.Archived}
		}
		return got
	}

	// Hide twice: idempotent. Only alice's list changes.
	for i := 0; i < 2; i++ {
		if out, err := api.Hide(alice, in(r1)); err != nil || !out.Body.Hidden {
			t.Fatalf("hide #%d: %v %v", i, out, err)
		}
	}
	if got := flags(alice, false, false); len(got) != 1 {
		t.Errorf("alice's list = %v, want only r2", got)
	} else if _, ok := got[uuidString(r2)]; !ok {
		t.Errorf("alice's list = %v, want r2", got)
	}
	if got := flags(bob, false, false); len(got) != 2 {
		t.Errorf("bob's list = %v, want both", got)
	}
	if got := flags(alice, false, true); len(got) != 2 || !got[uuidString(r1)][0] || got[uuidString(r2)][0] {
		t.Errorf("alice with hidden=true = %v", got)
	}
	if got := flags(bob, false, true); got[uuidString(r1)][0] {
		t.Errorf("bob sees alice's hide: %v", got)
	}
	// The read still works, flagged for alice only.
	if out, err := api.Get(alice, in(r1)); err != nil || !out.Body.Run.Hidden {
		t.Errorf("alice's read: %v %v", out, err)
	}
	if out, err := api.Get(bob, in(r1)); err != nil || out.Body.Run.Hidden {
		t.Errorf("bob's read: %v %v", out, err)
	}
	// Bob's unhide leaves alice's hide; alice's unhide, twice, brings it back.
	if _, err := api.Unhide(bob, in(r1)); err != nil {
		t.Fatal(err)
	}
	if got := flags(alice, false, false); len(got) != 1 {
		t.Errorf("bob's unhide changed alice's list: %v", got)
	}
	for i := 0; i < 2; i++ {
		if out, err := api.Unhide(alice, in(r1)); err != nil || out.Body.Hidden {
			t.Fatalf("unhide #%d: %v %v", i, out, err)
		}
	}
	if got := flags(alice, false, false); len(got) != 2 {
		t.Errorf("after unhide: %v", got)
	}
	// Another project's run is 404 for every verb, and stores nothing.
	for name, call := range map[string]func() error{
		"hide":      func() error { _, err := api.Hide(alice, in(foreign)); return err },
		"unhide":    func() error { _, err := api.Unhide(alice, in(foreign)); return err },
		"archive":   func() error { _, err := api.Archive(alice, in(foreign)); return err },
		"unarchive": func() error { _, err := api.Unarchive(alice, in(foreign)); return err },
	} {
		if err := call(); err == nil {
			t.Errorf("%s of another project's run succeeded", name)
		}
	}
	if len(store.hides["alice"]) != 0 || len(store.archived) != 0 {
		t.Error("a refused call stored something")
	}

	// Archive is everyone's: left out of both lists, in with archived=true, still read.
	for i := 0; i < 2; i++ {
		if out, err := api.Archive(alice, in(r2)); err != nil || !out.Body.Archived {
			t.Fatalf("archive #%d: %v %v", i, out, err)
		}
	}
	if store.archived[r2] != "alice" {
		t.Errorf("archived_by = %q", store.archived[r2])
	}
	for name, ctx := range map[string]context.Context{"alice": alice, "bob": bob} {
		if got := flags(ctx, false, false); len(got) != 1 {
			t.Errorf("%s's list = %v, want only r1", name, got)
		}
		if got := flags(ctx, true, false); len(got) != 2 || !got[uuidString(r2)][1] || got[uuidString(r1)][1] {
			t.Errorf("%s with archived=true = %v", name, got)
		}
		if out, err := api.Get(ctx, in(r2)); err != nil || !out.Body.Run.Archived {
			t.Errorf("%s's read of the archived run: %v %v", name, out, err)
		}
	}
	// Unarchive, twice.
	for i := 0; i < 2; i++ {
		if out, err := api.Unarchive(bob, in(r2)); err != nil || out.Body.Archived {
			t.Fatalf("unarchive #%d: %v %v", i, out, err)
		}
	}
	if got := flags(alice, false, false); len(got) != 2 {
		t.Errorf("after unarchive: %v", got)
	}
	// Hide and archive are a person's: no session, no call.
	if _, err := api.Hide(context.Background(), in(r1)); err == nil {
		t.Error("hide without a signed-in person succeeded")
	}
	if _, err := api.Archive(context.Background(), in(r1)); err == nil {
		t.Error("archive without a signed-in person succeeded")
	}
}
