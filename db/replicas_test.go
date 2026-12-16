package db

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The replica registry's queries and the owner stamps (IMM-3450, migration
// 000145) against Postgres. Runs only where HUDDLE_TEST_DATABASE_URL is set
// (CI).

func TestReplicaRegistryQueries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := migratedPool(t)
	q := sqlc.New(pool)
	for _, id := range []string{"boot-a", "boot-b"} {
		if err := q.UpsertReplica(ctx, sqlc.UpsertReplicaParams{BootID: id, PodName: "pod-" + id, PodIp: "10.0.0.1"}); err != nil {
			t.Fatalf("UpsertReplica %s: %v", id, err)
		}
	}
	// A beat updates the row and keeps started_at.
	var started pgtype.Timestamptz
	if err := pool.QueryRow(ctx, `SELECT started_at FROM api_replicas WHERE boot_id = 'boot-a'`).Scan(&started); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE api_replicas SET heartbeat_at = now() - interval '20 seconds' WHERE boot_id = 'boot-a'`); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertReplica(ctx, sqlc.UpsertReplicaParams{BootID: "boot-a", PodName: "pod-boot-a", PodIp: "10.0.0.1", Address: "10.0.0.1:8080"}); err != nil {
		t.Fatal(err)
	}
	var again pgtype.Timestamptz
	var addr string
	var age float64
	if err := pool.QueryRow(ctx, `SELECT started_at, address, extract(epoch FROM now() - heartbeat_at) FROM api_replicas WHERE boot_id = 'boot-a'`).Scan(&again, &addr, &age); err != nil {
		t.Fatal(err)
	}
	if !again.Time.Equal(started.Time) || addr != "10.0.0.1:8080" || age > 5 {
		t.Errorf("after a beat: started %v->%v, address %q, heartbeat age %.1fs; want started kept, address set, heartbeat fresh", started.Time, again.Time, addr, age)
	}

	// 29 seconds old is alive, 31 is dead, missing is dead.
	if _, err := pool.Exec(ctx, `UPDATE api_replicas SET heartbeat_at = now() - interval '29 seconds' WHERE boot_id = 'boot-a'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE api_replicas SET heartbeat_at = now() - interval '31 seconds' WHERE boot_id = 'boot-b'`); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"boot-a": true, "boot-b": false, "boot-none": false} {
		got, err := q.ReplicaAlive(ctx, id)
		if err != nil || got != want {
			t.Errorf("ReplicaAlive(%s) = %v, %v; want %v", id, got, err, want)
		}
	}
	live, err := q.ListLiveReplicas(ctx)
	if err != nil || len(live) != 1 || live[0].BootID != "boot-a" {
		t.Fatalf("ListLiveReplicas = %+v, %v; want only boot-a", live, err)
	}

	// A clean stop deletes the row; a second delete finds nothing.
	if n, err := q.DeleteReplica(ctx, "boot-a"); err != nil || n != 1 {
		t.Errorf("DeleteReplica = %d, %v; want 1", n, err)
	}
	if n, err := q.DeleteReplica(ctx, "boot-a"); err != nil || n != 0 {
		t.Errorf("second DeleteReplica = %d, %v; want 0", n, err)
	}
	if got, _ := q.ReplicaAlive(ctx, "boot-a"); got {
		t.Error("boot-a alive after its delete")
	}
}

func TestSessionOwnerIsStampedAtTheClaim(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := conversationPool(t)
	q := sqlc.New(pool)
	project := testUUID(t, "99999999-9999-4999-8999-9999999999a1")
	newProject(t, pool, project, "owner-a")
	id := testUUID(t, "22222222-2222-4222-8222-2222222222a1")
	createConversation(t, q, pool, id, project, "idle")
	read := func() pgtype.Text {
		var s pgtype.Text
		if err := pool.QueryRow(ctx, `SELECT owner_boot_id FROM sessions WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got := read(); got.Valid {
		t.Fatalf("a session created with no owner has owner %q, want NULL", got.String)
	}
	claimed, err := q.ResumeSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// A stamp for another generation is refused; the claim's own lands.
	if n, err := q.SetSessionOwner(ctx, sqlc.SetSessionOwnerParams{ID: id, Generation: claimed.Generation + 1, OwnerBootID: pgtype.Text{String: "boot-x", Valid: true}}); err != nil || n != 0 {
		t.Errorf("stale-generation stamp = %d, %v; want 0 rows", n, err)
	}
	if n, err := q.SetSessionOwner(ctx, sqlc.SetSessionOwnerParams{ID: id, Generation: claimed.Generation, OwnerBootID: pgtype.Text{String: "boot-a", Valid: true}}); err != nil || n != 1 {
		t.Fatalf("stamp = %d, %v; want 1 row", n, err)
	}
	if got := read(); got.String != "boot-a" {
		t.Errorf("owner = %q, want boot-a", got.String)
	}
}

// TestSweepInterruptsOnlyDeadOwners (IMM-3455): the sweep interrupts the
// running sessions whose owner has no live lease or none recorded, bumps
// their generation (so the dead owner's late write is fenced), and spares a
// live replica's, whichever replica asks. Dead replica rows are pruned.
func TestSweepInterruptsOnlyDeadOwners(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := conversationPool(t)
	q := sqlc.New(pool)
	project := testUUID(t, "99999999-9999-4999-8999-9999999999b1")
	newProject(t, pool, project, "sweep-owners")
	for _, id := range []string{"boot-a", "boot-b", "boot-dead"} {
		if err := q.UpsertReplica(ctx, sqlc.UpsertReplicaParams{BootID: id, PodName: id}); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(id, owner string) sqlc.Session {
		s, err := q.CreateSession(ctx, sqlc.CreateSessionParams{
			ID: testUUID(t, id), ProjectID: project, CreatedBy: "u1", HarnessKind: "h", ProviderName: "p", Model: "m", Status: "running",
			OwnerBootID: pgtype.Text{String: owner, Valid: owner != ""},
		})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a := mk("22222222-2222-4222-8222-2222222222b1", "boot-a")
	dead := mk("22222222-2222-4222-8222-2222222222b2", "boot-dead")
	legacy := mk("22222222-2222-4222-8222-2222222222b3", "")
	// boot-dead stopped beating 31 seconds ago.
	if _, err := pool.Exec(ctx, `UPDATE api_replicas SET heartbeat_at = now() - interval '31 seconds' WHERE boot_id = 'boot-dead'`); err != nil {
		t.Fatal(err)
	}
	// B's sweep (any replica runs the same statement) takes the dead and the
	// legacy session, not A's.
	if n, err := q.MarkRunningSessionsInterrupted(ctx); err != nil || n != 2 {
		t.Fatalf("sweep = %d, %v; want 2 (the dead owner's and the unowned)", n, err)
	}
	state := func(id pgtype.UUID) (status string, gen int64) {
		if err := pool.QueryRow(ctx, `SELECT status, generation FROM sessions WHERE id = $1`, id).Scan(&status, &gen); err != nil {
			t.Fatal(err)
		}
		return
	}
	if st, g := state(a.ID); st != "running" || g != a.Generation {
		t.Errorf("A's session = %s at %d, want running at %d", st, g, a.Generation)
	}
	for name, s := range map[string]sqlc.Session{"dead": dead, "legacy": legacy} {
		if st, g := state(s.ID); st != "interrupted" || g != s.Generation+1 {
			t.Errorf("%s session = %s at %d, want interrupted at %d", name, st, g, s.Generation+1)
		}
	}
	// The fence: the dead owner's late status write at its old generation
	// matches no row; a live replica's claim at the new one does.
	if _, err := q.SetSessionStatus(ctx, sqlc.SetSessionStatusParams{ID: dead.ID, Generation: dead.Generation, Status: "idle", Summary: []byte(`{}`)}); err == nil {
		t.Error("a late status write from the dead owner landed")
	}
	if n, err := q.SetSessionOwner(ctx, sqlc.SetSessionOwnerParams{ID: dead.ID, Generation: dead.Generation + 1, OwnerBootID: pgtype.Text{String: "boot-b", Valid: true}}); err != nil || n != 1 {
		t.Errorf("claim at the new generation = %d, %v; want 1 row", n, err)
	}
	// A second sweep finds nothing: the sweep is idempotent.
	if n, err := q.MarkRunningSessionsInterrupted(ctx); err != nil || n != 0 {
		t.Errorf("second sweep = %d, %v; want 0", n, err)
	}

	// Pruning keeps a row 31 seconds dead and removes one 11 minutes dead.
	if _, err := pool.Exec(ctx, `UPDATE api_replicas SET heartbeat_at = now() - interval '11 minutes' WHERE boot_id = 'boot-b'`); err != nil {
		t.Fatal(err)
	}
	if n, err := q.DeleteDeadReplicas(ctx); err != nil || n != 1 {
		t.Errorf("DeleteDeadReplicas = %d, %v; want 1 (boot-b)", n, err)
	}
}
