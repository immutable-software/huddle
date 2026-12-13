package server

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Workflow run pins (IMM-3299) through the handlers over an in-memory store.
// The SQL is exercised against Postgres in TestPinsOverPostgres.

// pinRunStore is a workflowRunStore with a project, its runs and the pins.
type pinRunStore struct {
	workflowRunStore
	mu      sync.Mutex
	project pgtype.UUID
	other   pgtype.UUID
	runs    map[pgtype.UUID]pgtype.UUID // run -> its project
	pins    map[string]map[pgtype.UUID]bool
}

func (s *pinRunStore) GetProject(_ context.Context, id pgtype.UUID) (sqlc.Project, error) {
	if id != s.project && id != s.other {
		return sqlc.Project{}, pgx.ErrNoRows
	}
	return sqlc.Project{ID: id}, nil
}

func (s *pinRunStore) List(_ context.Context, p sqlc.ListWorkflowRunsParams) ([]sqlc.ListWorkflowRunsRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []sqlc.ListWorkflowRunsRow
	for id, proj := range s.runs {
		if proj == p.ProjectID {
			out = append(out, sqlc.ListWorkflowRunsRow{ID: id, ProjectID: proj, Status: "finished", Inputs: []byte(`{}`)})
		}
	}
	return out, nil
}

func (s *pinRunStore) Get(_ context.Context, project, id pgtype.UUID) (runRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if proj, ok := s.runs[id]; !ok || proj != project {
		return runRow{}, errRunNotFound
	}
	return runRow{Run: sqlc.WorkflowRun{ID: id, ProjectID: project, Status: "finished", Inputs: []byte(`{}`), Snapshot: []byte(`{}`)}}, nil
}

func (s *pinRunStore) Pin(_ context.Context, project, id pgtype.UUID, user string, pinned bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if proj, ok := s.runs[id]; !ok || proj != project {
		return errRunNotFound
	}
	if s.pins == nil {
		s.pins = map[string]map[pgtype.UUID]bool{}
	}
	if s.pins[user] == nil {
		s.pins[user] = map[pgtype.UUID]bool{}
	}
	if pinned {
		s.pins[user][id] = true
	} else {
		delete(s.pins[user], id)
	}
	return nil
}

func (s *pinRunStore) ListPinned(_ context.Context, user string, ids []pgtype.UUID) ([]pgtype.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []pgtype.UUID
	for _, id := range ids {
		if s.pins[user][id] {
			out = append(out, id)
		}
	}
	return out, nil
}

// ListHidden: this store hides nothing (IMM-3326); hideRunStore does.
func (s *pinRunStore) ListHidden(context.Context, string, []pgtype.UUID) ([]pgtype.UUID, error) {
	return nil, nil
}

func TestWorkflowRunPinsArePerPerson(t *testing.T) {
	proj, other := mustUUID(t, "a0000000-0000-4000-8000-000000000001"), mustUUID(t, "a0000000-0000-4000-8000-000000000002")
	r1, r2, foreign := mustUUID(t, "b0000000-0000-4000-8000-000000000001"), mustUUID(t, "b0000000-0000-4000-8000-000000000002"), mustUUID(t, "b0000000-0000-4000-8000-000000000003")
	store := &pinRunStore{project: proj, other: other, runs: map[pgtype.UUID]pgtype.UUID{r1: proj, r2: proj, foreign: other}}
	api := NewWorkflowRunAPI(nil, nil)
	api.store = store
	alice := noteRequestSession(context.Background(), &Session{UserID: "alice"})
	bob := noteRequestSession(context.Background(), &Session{UserID: "bob"})
	pid := uuidString(proj)

	pin := func(ctx context.Context, run pgtype.UUID, on bool) (bool, error) {
		in := &WorkflowRunInput{ProjectID: pid, RunID: uuidString(run)}
		var out *WorkflowRunPinOutput
		var err error
		if on {
			out, err = api.Pin(ctx, in)
		} else {
			out, err = api.Unpin(ctx, in)
		}
		if err != nil {
			return false, err
		}
		return out.Body.Pinned, nil
	}
	listed := func(ctx context.Context) map[string]bool {
		t.Helper()
		out, err := api.List(ctx, &WorkflowRunsInput{ProjectID: pid})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, r := range out.Body.Runs {
			got[r.ID] = r.Pinned
		}
		return got
	}
	read := func(ctx context.Context, run pgtype.UUID) bool {
		t.Helper()
		out, err := api.Get(ctx, &WorkflowRunInput{ProjectID: pid, RunID: uuidString(run)})
		if err != nil {
			t.Fatal(err)
		}
		return out.Body.Run.Pinned
	}

	// Pin twice: idempotent.
	for i := 0; i < 2; i++ {
		if on, err := pin(alice, r1, true); err != nil || !on {
			t.Fatalf("pin #%d = %v, %v", i, on, err)
		}
	}
	if got := listed(alice); !got[uuidString(r1)] || got[uuidString(r2)] || len(got) != 2 {
		t.Errorf("alice's list: %v", got)
	}
	if !read(alice, r1) || read(alice, r2) {
		t.Error("alice's read disagrees with her list")
	}
	// Bob sees nothing of it, and his pin is his.
	if got := listed(bob); got[uuidString(r1)] || got[uuidString(r2)] || read(bob, r1) {
		t.Errorf("bob sees alice's pin: %v", got)
	}
	if _, err := pin(bob, r2, true); err != nil {
		t.Fatal(err)
	}
	if got := listed(alice); got[uuidString(r2)] {
		t.Errorf("bob's pin leaked to alice: %v", got)
	}
	// Bob's unpin of r1 leaves alice's pin.
	if on, err := pin(bob, r1, false); err != nil || on {
		t.Fatalf("bob unpin = %v, %v", on, err)
	}
	if !read(alice, r1) {
		t.Error("bob's unpin removed alice's pin")
	}
	// Unpin twice: idempotent.
	for i := 0; i < 2; i++ {
		if on, err := pin(alice, r1, false); err != nil || on {
			t.Fatalf("unpin #%d = %v, %v", i, on, err)
		}
	}
	if read(alice, r1) {
		t.Error("still pinned after unpin")
	}

	// A run of another project, or none at all, is 404 and stores nothing.
	for _, on := range []bool{true, false} {
		if _, err := pin(alice, foreign, on); wrStatus(err) != http.StatusNotFound {
			t.Errorf("pin=%v of another project's run: %v, want 404", on, err)
		}
	}
	if _, err := pin(alice, mustUUID(t, "b0000000-0000-4000-8000-0000000000ff"), true); wrStatus(err) != http.StatusNotFound {
		t.Errorf("unknown run: %v, want 404", err)
	}
	if len(store.pins["alice"]) != 0 {
		t.Errorf("a refused pin was stored: %v", store.pins["alice"])
	}

	// A token and a caller with no session are refused.
	tok := noteRequestSession(context.WithValue(context.Background(), tokenKey{}, &Token{ID: "t1", Name: "bot", ProjectID: pid}), &Session{UserID: "alice"})
	for name, ctx := range map[string]context.Context{"token": tok, "no session": context.Background()} {
		if _, err := pin(ctx, r1, true); wrStatus(err) != http.StatusForbidden {
			t.Errorf("%s: %v, want 403", name, err)
		}
	}
}
