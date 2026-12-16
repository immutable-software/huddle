package server

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
)

// IMM-3462 (docs/design/multiple-replicas.md, P12): the dispatch caps and the
// project delete mark live in Postgres, so two replicas see each other.
// These tests need HUDDLE_TEST_DATABASE_URL (CI).

type clusterFix struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
	// a and b are two replicas' runners over one database.
	a, b    *sessionRunner
	project pgtype.UUID
}

func newClusterFix(t *testing.T) *clusterFix {
	t.Helper()
	ctx := context.Background()
	pool := testDBPool(t)
	f := &clusterFix{pool: pool, q: sqlc.New(pool)}
	f.a = newSessionRunner(f.q, nil)
	f.a.cluster = newPGClusterState(pool)
	f.b = newSessionRunner(f.q, nil)
	f.b.cluster = newPGClusterState(pool)
	f.project = f.newProject(t)
	// The children below are owned by this process; it has to be alive.
	if err := f.q.UpsertReplica(ctx, sqlc.UpsertReplicaParams{BootID: BootID(), PodName: "test"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *clusterFix) newProject(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO projects (id, slug, name, created_by, restrict_providers, organization_id) VALUES ($1, $2, 'P', 'x', false, $3)`,
		id, "p-"+uuidString(id)[:8], db.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	return id
}

// root stores a running root session in project.
func (f *clusterFix) root(t *testing.T, project pgtype.UUID) pgtype.UUID {
	t.Helper()
	id, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.CreateSession(context.Background(), sqlc.CreateSessionParams{ID: id, ProjectID: project, CreatedBy: "u", HarnessKind: LabHarnessClaude, ProviderName: "p", Model: "m", Status: SessionRunning}); err != nil {
		t.Fatal(err)
	}
	return id
}

// admit is one dispatchChild's admission: the caps, then the child's row.
func (f *clusterFix) admit(ctx context.Context, c *sessionRunner, project, parent pgtype.UUID, lim dispatchLimits) error {
	id, err := newUUID()
	if err != nil {
		return err
	}
	return c.cluster.AdmitChild(ctx, uuidString(project), uuidString(parent), lim, func(ctx context.Context, tx *sqlc.Queries) error {
		_, err := tx.CreateChildSession(ctx, sqlc.CreateChildSessionParams{
			ID: id, ProjectID: project, CreatedBy: "u", Title: "child", HarnessKind: LabHarnessClaude, ProviderName: "p", Model: "m",
			Status: SessionRunning, SingleReply: true, OwnerBootID: ownerBootID(), ParentID: parent,
		})
		return err
	})
}

// race runs n admissions at once, alternating between the two replicas, and
// returns how many were admitted and how many a cap refused.
func (f *clusterFix) race(t *testing.T, n int, project pgtype.UUID, parents []pgtype.UUID, lim dispatchLimits) (admitted, refused int) {
	t.Helper()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := f.a
			if i%2 == 1 {
				c = f.b
			}
			err := f.admit(context.Background(), c, project, parents[i%len(parents)], lim)
			var ref *dispatchRefusal
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				admitted++
			case errors.As(err, &ref):
				refused++
			default:
				t.Errorf("admit: %v", err)
			}
		}()
	}
	wg.Wait()
	return admitted, refused
}

// TestDispatchCapsAreExactAcrossTwoRunners: twelve requests of one parent,
// half through each replica's runner, admit exactly five children (the
// fan-out cap) and refuse seven; and with a per-project cap of 3, eight
// requests of two parents admit exactly three. An in-memory count per runner
// would admit up to the cap on each.
func TestDispatchCapsAreExactAcrossTwoRunners(t *testing.T) {
	t.Parallel()
	f := newClusterFix(t)
	parent := f.root(t, f.project)
	if ad, ref := f.race(t, 12, f.project, []pgtype.UUID{parent}, dispatchLimits{}); ad != DispatchMaxFanOut || ref != 12-DispatchMaxFanOut {
		t.Errorf("fan-out: %d admitted and %d refused, want %d and %d", ad, ref, DispatchMaxFanOut, 12-DispatchMaxFanOut)
	}
	// Another project, two parents, a cap of 3 for the project.
	project := f.newProject(t)
	p1, p2 := f.root(t, project), f.root(t, project)
	if ad, ref := f.race(t, 8, project, []pgtype.UUID{p1, p2}, dispatchLimits{perProject: 3}); ad != 3 || ref != 5 {
		t.Errorf("per project: %d admitted and %d refused, want 3 and 5", ad, ref)
	}
	// The early check agrees with the stored rows.
	err := f.a.cluster.CheckChildCaps(context.Background(), uuidString(project), uuidString(p1), dispatchLimits{perProject: 3})
	var ref *dispatchRefusal
	if !errors.As(err, &ref) {
		t.Errorf("CheckChildCaps at the cap = %v, want a refusal", err)
	}
}

// TestDispatchCapsIgnoreChildrenOfADeadReplica: a child counts only while its
// owner has a heartbeat, so the children of a replica that died free their
// places, and ended children never count.
func TestDispatchCapsIgnoreChildrenOfADeadReplica(t *testing.T) {
	t.Parallel()
	f := newClusterFix(t)
	ctx := context.Background()
	parent := f.root(t, f.project)
	for range DispatchMaxFanOut {
		if err := f.admit(ctx, f.a, f.project, parent, dispatchLimits{}); err != nil {
			t.Fatal(err)
		}
	}
	var ref *dispatchRefusal
	if err := f.admit(ctx, f.b, f.project, parent, dispatchLimits{}); !errors.As(err, &ref) {
		t.Fatalf("sixth child: %v, want a refusal", err)
	}
	// One ends: a place is free.
	if _, err := f.pool.Exec(ctx, `UPDATE sessions SET status = 'stopped' WHERE id = (SELECT id FROM sessions WHERE parent_session_id = $1 LIMIT 1)`, parent); err != nil {
		t.Fatal(err)
	}
	if err := f.admit(ctx, f.b, f.project, parent, dispatchLimits{}); err != nil {
		t.Fatalf("after one ended: %v", err)
	}
	// The owner dies: every place is free.
	if _, err := f.pool.Exec(ctx, `UPDATE api_replicas SET heartbeat_at = now() - interval '31 seconds'`); err != nil {
		t.Fatal(err)
	}
	if err := f.admit(ctx, f.b, f.project, parent, dispatchLimits{}); err != nil {
		t.Fatalf("after the owner died: %v", err)
	}
}

// TestProjectDeleteIsSeenByTheOtherReplica: a delete begun on one replica
// marks the project for the other, a failed delete lifts the mark, a finished
// one keeps the project refused, and a mark older than 15 minutes (a replica
// that died mid-delete) is ignored.
func TestProjectDeleteIsSeenByTheOtherReplica(t *testing.T) {
	t.Parallel()
	f := newClusterFix(t)
	ctx := context.Background()
	project := uuidString(f.project)
	if f.b.projectDeleting(ctx, project) {
		t.Fatal("marked before any delete")
	}
	if err := f.a.StopProject(ctx, project); err != nil {
		t.Fatal(err)
	}
	if !f.b.projectDeleting(ctx, project) {
		t.Fatal("replica B does not see the delete A began")
	}
	f.a.EndProjectDelete(project, false)
	if f.b.projectDeleting(ctx, project) {
		t.Fatal("replica B still sees the mark of a delete that failed")
	}
	// A launch on B during A's delete is refused by launchSession's own read.
	if err := f.a.StopProject(ctx, project); err != nil {
		t.Fatal(err)
	}
	if gone, err := f.b.cluster.ProjectDeleting(ctx, project); err != nil || !gone {
		t.Fatalf("B's read during the delete = %v, %v, want true", gone, err)
	}
	// The mark of a dead replica's delete expires.
	if _, err := f.pool.Exec(ctx, `UPDATE projects SET deleting_at = now() - interval '16 minutes' WHERE id = $1`, f.project); err != nil {
		t.Fatal(err)
	}
	if f.b.projectDeleting(ctx, project) {
		t.Error("a 16 minute old mark still refuses launches")
	}
	// A finished delete: the row is gone, which reads as refused for good.
	if _, err := f.pool.Exec(ctx, `DELETE FROM projects WHERE id = $1`, f.project); err != nil {
		t.Fatal(err)
	}
	f.a.EndProjectDelete(project, true)
	if !f.b.projectDeleting(ctx, project) {
		t.Error("B launches in a project that was deleted")
	}
}
