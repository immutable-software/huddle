package server

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// clusterState is the state the API replicas share (IMM-3462, epic IMM-3447,
// docs/design/multiple-replicas.md plan row P12): the sub-agent caps and the
// project-delete mark. Counted and kept in Postgres so a count taken on one
// replica sees the children and the deletes of the others. The runner holds
// no copy of either.
type clusterState interface {
	// AdmitChild checks the dispatch caps for one more child of parent (a
	// session of project) and runs create, which inserts the child's row,
	// while the project's dispatch lock is held: the count and the insert are
	// one step across replicas, so simultaneous requests cannot all pass a
	// check of four. The refusal is a *dispatchRefusal. create gets the
	// transaction's queries, or nil when the state has no transaction (the
	// caller then uses its own).
	AdmitChild(ctx context.Context, project, parent string, lim dispatchLimits, create func(ctx context.Context, q *sqlc.Queries) error) error
	// CheckChildCaps is AdmitChild's check without the lock and without a
	// create: an early answer for a request that would be refused, given
	// before the dispatching run gives its provider slot up (a refusal after
	// that would wait for the run's other dispatches). It can pass what
	// AdmitChild then refuses. The refusal is a *dispatchRefusal.
	CheckChildCaps(ctx context.Context, project, parent string, lim dispatchLimits) error
	// MarkProjectDeleting sets the project's delete mark; ClearProjectDeleting
	// ends it for a delete that failed (a delete that finished removes the
	// row, which reads as marked for good).
	MarkProjectDeleting(ctx context.Context, project string) error
	ClearProjectDeleting(ctx context.Context, project string) error
	// ProjectDeleting reports whether a launch in the project must be
	// refused: it is marked, or it is gone.
	ProjectDeleting(ctx context.Context, project string) (bool, error)
}

// dispatchRefusal is a dispatch refused by a cap. Its text is for the model.
type dispatchRefusal struct{ msg string }

func (e *dispatchRefusal) Error() string { return e.msg }

// dispatchCapRefusal is the cap check: depth is the parent's, fanOut its live
// children and inProject the live children of its whole project. nil when one
// more child is allowed.
func dispatchCapRefusal(lim dispatchLimits, depth, fanOut, inProject int) *dispatchRefusal {
	lim = lim.withDefaults()
	switch {
	case depth >= lim.depth:
		return &dispatchRefusal{fmt.Sprintf("dispatch refused: this agent is already %d levels below the session's first agent, the deepest a sub-agent may go. Do this work yourself", depth)}
	case fanOut >= lim.fanOut:
		return &dispatchRefusal{fmt.Sprintf("dispatch refused: %d sub-agents of this session are already running, the most allowed at once. Wait for one to finish, or do the work yourself", fanOut)}
	case inProject >= lim.perProject:
		return &dispatchRefusal{fmt.Sprintf("dispatch refused: the project already has %d sub-agents running, the most allowed at once (the cluster has a limited number of pods). Try again later, or do the work yourself", inProject)}
	}
	return nil
}

// pgClusterState is clusterState on the database.
type pgClusterState struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
}

func newPGClusterState(pool *pgxpool.Pool) *pgClusterState {
	return &pgClusterState{pool: pool, q: sqlc.New(pool)}
}

func (s *pgClusterState) AdmitChild(ctx context.Context, project, parent string, lim dispatchLimits, create func(ctx context.Context, q *sqlc.Queries) error) error {
	pid, err := parseUUID(project)
	if err != nil {
		return err
	}
	par, err := parseUUID(parent)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin the dispatch check: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := sqlc.New(tx)
	// The lock first: each statement after it reads what the replica before
	// us committed (read committed takes a snapshot per statement).
	if err := q.LockDispatchProject(ctx, uuidString(pid)); err != nil {
		return fmt.Errorf("lock the project's dispatch: %w", err)
	}
	n, err := q.CountDispatchChildren(ctx, sqlc.CountDispatchChildrenParams{ParentID: par, ProjectID: pid})
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("the parent conversation no longer exists")
	}
	if err != nil {
		return fmt.Errorf("count the sub-agents: %w", err)
	}
	if ref := dispatchCapRefusal(lim, int(n.Depth), int(n.FanOut), int(n.InProject)); ref != nil {
		return ref
	}
	if err := create(ctx, q); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("store the sub-agent: %w", err)
	}
	return nil
}

func (s *pgClusterState) CheckChildCaps(ctx context.Context, project, parent string, lim dispatchLimits) error {
	pid, err := parseUUID(project)
	if err != nil {
		return err
	}
	par, err := parseUUID(parent)
	if err != nil {
		return err
	}
	n, err := s.q.CountDispatchChildren(ctx, sqlc.CountDispatchChildrenParams{ParentID: par, ProjectID: pid})
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("the parent conversation no longer exists")
	}
	if err != nil {
		return fmt.Errorf("count the sub-agents: %w", err)
	}
	if ref := dispatchCapRefusal(lim, int(n.Depth), int(n.FanOut), int(n.InProject)); ref != nil {
		return ref
	}
	return nil
}

func (s *pgClusterState) MarkProjectDeleting(ctx context.Context, project string) error {
	id, err := parseUUID(project)
	if err != nil {
		return err
	}
	_, err = s.q.MarkProjectDeleting(ctx, id)
	return err
}

func (s *pgClusterState) ClearProjectDeleting(ctx context.Context, project string) error {
	id, err := parseUUID(project)
	if err != nil {
		return err
	}
	return s.q.ClearProjectDeleting(ctx, id)
}

func (s *pgClusterState) ProjectDeleting(ctx context.Context, project string) (bool, error) {
	id, err := parseUUID(project)
	if err != nil {
		return false, err
	}
	return s.q.ProjectDeleting(ctx, id)
}

// processClusterState is clusterState for one process with no database: the
// delete mark in a map, and no caps (a launcher that counts children, as the
// session tests' rig does, applies dispatchCapRefusal itself). A runner is
// built with it; NewSessionAPI replaces it with the database's.
type processClusterState struct {
	mu       sync.Mutex
	deleting map[string]bool
}

func (s *processClusterState) AdmitChild(ctx context.Context, _, _ string, _ dispatchLimits, create func(ctx context.Context, q *sqlc.Queries) error) error {
	return create(ctx, nil)
}

func (s *processClusterState) CheckChildCaps(context.Context, string, string, dispatchLimits) error {
	return nil
}

func (s *processClusterState) MarkProjectDeleting(_ context.Context, project string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleting == nil {
		s.deleting = map[string]bool{}
	}
	s.deleting[project] = true
	return nil
}

func (s *processClusterState) ClearProjectDeleting(_ context.Context, project string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.deleting, project)
	return nil
}

func (s *processClusterState) ProjectDeleting(_ context.Context, project string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleting[project], nil
}
