package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Provider slots in Postgres (IMM-3461) with two runners, each a providerSlots
// with its own boot id and listener over one database, as two API replicas
// are. Runs only where HUDDLE_TEST_DATABASE_URL is set (CI).

// slotRunner is one simulated replica.
type slotRunner struct {
	s *providerSlots
}

// newSlotRunner is a replica that is alive: its boot id has a heartbeat in
// api_replicas, as a running API process has. Without it the other runner's
// sweep (every 200ms here) finds the owner dead and deletes its holds, which
// frees slots that are in use and grants past the limit (IMM-3461).
func newSlotRunner(t *testing.T, pool *pgxpool.Pool, boot string) *slotRunner {
	t.Helper()
	if err := sqlc.New(pool).UpsertReplica(context.Background(), sqlc.UpsertReplicaParams{BootID: boot, PodName: boot, PodIp: "10.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	return newUnregisteredSlotRunner(t, pool, boot)
}

// newUnregisteredSlotRunner is a replica that is not alive (never registered).
func newUnregisteredSlotRunner(t *testing.T, pool *pgxpool.Pool, boot string) *slotRunner {
	t.Helper()
	alive := func(ctx context.Context, b string) (bool, error) { return sqlc.New(pool).ReplicaAlive(ctx, b) }
	s := newProviderSlots()
	l := db.NewListener(pool, db.ListenerOptions{})
	run := s.useDatabase(pool, l, boot, alive, nil)
	s.db.poll, s.db.sweep = 200*time.Millisecond, 200*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _ = l.Run(ctx, func(string, error) {}) }()
	go func() { defer wg.Done(); run(ctx) }()
	t.Cleanup(func() { cancel(); wg.Wait() })
	return &slotRunner{s: s}
}

func slotReady(p *providerSlot) bool {
	select {
	case <-p.ready:
		return true
	default:
		return false
	}
}

func waitSlot(t *testing.T, p *providerSlot, what string) {
	t.Helper()
	select {
	case <-p.ready:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: not granted within 10s", what)
	}
}

// The cap is exact: two runners asking alternately for a provider of limit 3
// are granted three slots between them, not three each.
func TestProviderSlotsDBCapIsExactAcrossRunners(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	a, b := newSlotRunner(t, pool, "boot-a"), newSlotRunner(t, pool, "boot-b")
	var slots []*providerSlot
	for i := 0; i < 8; i++ {
		r := a
		if i%2 == 1 {
			r = b
		}
		slots = append(slots, r.s.join("p", 3, true, time.Time{}))
	}
	granted := 0
	for _, p := range slots {
		if slotReady(p) {
			granted++
		}
	}
	if granted != 3 {
		t.Errorf("granted %d slots at limit 3, want exactly 3", granted)
	}
	if running, waiting := a.s.counts("p"); running != 3 || waiting != 5 {
		t.Errorf("counts = %d running %d waiting, want 3 and 5", running, waiting)
	}
	for _, p := range slots {
		p.release()
	}
	if running, waiting := a.s.counts("p"); running != 0 || waiting != 0 {
		t.Errorf("after every release counts = %d, %d, want 0, 0", running, waiting)
	}
}

// A slot freed on A wakes the waiter on B, in the order they asked.
func TestProviderSlotsDBFreedSlotWakesWaiterOnOtherRunner(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	a, b := newSlotRunner(t, pool, "boot-a"), newSlotRunner(t, pool, "boot-b")
	held := a.s.join("p", 1, true, time.Time{})
	if !slotReady(held) {
		t.Fatal("the first slot of an empty provider was not granted at once")
	}
	first := b.s.join("p", 1, true, time.Time{})
	second := a.s.join("p", 1, true, time.Time{})
	if slotReady(first) || slotReady(second) {
		t.Fatal("a waiter was granted over the limit")
	}
	if i := first.lineIndex(); i != 0 {
		t.Errorf("the first waiter's place = %d, want 0", i)
	}
	if i := second.lineIndex(); i != 1 {
		t.Errorf("the second waiter's place = %d, want 1", i)
	}
	held.release()
	waitSlot(t, first, "the waiter on the other runner")
	if slotReady(second) {
		t.Error("the second waiter was granted with the slot taken")
	}
	first.release()
	waitSlot(t, second, "the second waiter")
	second.release()
}

// The holds of a replica that is not alive are swept, and the waiter behind
// them is granted.
func TestProviderSlotsDBDeadOwnersHoldIsSwept(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	// boot-dead never registered, so it is not alive; boot-live is.
	if err := q.UpsertReplica(ctx, sqlc.UpsertReplicaParams{BootID: "boot-live", PodName: "live", PodIp: "10.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	dead := newUnregisteredSlotRunner(t, pool, "boot-dead")
	live := newSlotRunner(t, pool, "boot-live")
	held := dead.s.join("p", 1, true, time.Time{})
	if !slotReady(held) {
		t.Fatal("the dead replica's slot was not granted")
	}
	// The dead runner's own loop never deletes its hold (a crash); stop it
	// from sweeping by it being the one that is gone: nothing releases it.
	waiter := live.s.join("p", 1, true, time.Time{})
	if slotReady(waiter) {
		t.Fatal("the waiter was granted with the slot held")
	}
	waitSlot(t, waiter, "the waiter behind a dead owner's hold")
	if running, _ := live.s.counts("p"); running != 1 {
		t.Errorf("running = %d, want 1 (the waiter's, the dead hold swept)", running)
	}
	waiter.release()
}

// A sweep that runs between the joins of a live replica must not touch its
// holds: the cap stays exact however the sweeps interleave (IMM-3461). The
// sweeps are run by hand here, in between every join, instead of by timing.
func TestProviderSlotsDBSweepKeepsLiveHoldsAndCap(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	a, b := newSlotRunner(t, pool, "boot-a"), newSlotRunner(t, pool, "boot-b")
	ctx := context.Background()
	var slots []*providerSlot
	for i := 0; i < 8; i++ {
		r := a
		if i%2 == 1 {
			r = b
		}
		slots = append(slots, r.s.join("p", 3, true, time.Time{}))
		a.s.db.sweepOnce(ctx, a.s)
		b.s.db.sweepOnce(ctx, b.s)
	}
	if running, waiting := a.s.counts("p"); running != 3 || waiting != 5 {
		t.Errorf("counts = %d running %d waiting, want 3 and 5", running, waiting)
	}
	for _, p := range slots {
		p.release()
	}
}

// The other side of the same interleaving: a replica that is not alive has
// its granted holds swept, which is what made the cap test flaky when its
// runners were never registered.
func TestProviderSlotsDBSweepOfUnregisteredOwnerFreesItsSlots(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	a := newSlotRunner(t, pool, "boot-a")
	ghost := newUnregisteredSlotRunner(t, pool, "boot-ghost")
	held := ghost.s.join("p", 1, true, time.Time{})
	if !slotReady(held) {
		t.Fatal("the first slot was not granted")
	}
	waiter := a.s.join("p", 1, true, time.Time{})
	if slotReady(waiter) {
		t.Fatal("the waiter was granted over the limit")
	}
	a.s.db.sweepOnce(context.Background(), a.s)
	waitSlot(t, waiter, "the waiter after the unregistered owner's hold was swept")
	waiter.release()
}
