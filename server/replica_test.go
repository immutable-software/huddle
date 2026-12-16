package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// memReplicaStore is replicaStore in memory. Liveness is stamped by the test.
type memReplicaStore struct {
	mu      sync.Mutex
	rows    map[string]sqlc.ApiReplica
	beats   int
	failOn  int // the beat number that fails, 0 for none
	deletes int
}

func newMemReplicaStore() *memReplicaStore {
	return &memReplicaStore{rows: map[string]sqlc.ApiReplica{}}
}

func (m *memReplicaStore) UpsertReplica(_ context.Context, a sqlc.UpsertReplicaParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.beats++
	if m.failOn == m.beats {
		return errors.New("db down")
	}
	m.rows[a.BootID] = sqlc.ApiReplica{
		BootID: a.BootID, PodName: a.PodName, PodIp: a.PodIp, Address: a.Address,
		StartedAt:   pgtype.Timestamptz{Time: time.Unix(1, 0), Valid: true},
		HeartbeatAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}
	return nil
}

func (m *memReplicaStore) DeleteReplica(_ context.Context, id string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletes++
	_, ok := m.rows[id]
	delete(m.rows, id)
	if ok {
		return 1, nil
	}
	return 0, nil
}

func (m *memReplicaStore) fresh(r sqlc.ApiReplica) bool {
	return time.Since(r.HeartbeatAt.Time) < replicaDeadAfter
}

func (m *memReplicaStore) ReplicaAlive(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	return ok && m.fresh(r), nil
}

func (m *memReplicaStore) ListLiveReplicas(context.Context) ([]sqlc.ApiReplica, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []sqlc.ApiReplica
	for _, r := range m.rows {
		if m.fresh(r) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memReplicaStore) DeleteDeadReplicas(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for id, r := range m.rows {
		if time.Since(r.HeartbeatAt.Time) > 10*time.Minute {
			delete(m.rows, id)
			n++
		}
	}
	return n, nil
}

func (m *memReplicaStore) beatCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.beats
}

func TestBootIDIsStableAndUnique(t *testing.T) {
	t.Parallel()
	if BootID() == "" || BootID() != BootID() {
		t.Fatalf("BootID = %q, want one stable non-empty value", BootID())
	}
	if a, b := newBootID(), newBootID(); a == b || len(a) != 32 {
		t.Errorf("two fresh ids = %q, %q; want distinct 32-char values", a, b)
	}
	if got := ownerBootID(); !got.Valid || got.String != BootID() {
		t.Errorf("ownerBootID = %+v, want the boot id, valid", got)
	}
}

func TestReplicaRegistryRegistersBeatsAndDeregisters(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := newMemReplicaStore()
	r := NewReplicaRegistry(st, ReplicaIdentity{PodName: "api-0", PodIP: "10.0.0.7"}, nil)
	r.interval = 5 * time.Millisecond
	if ok, _ := r.Alive(ctx, r.BootID()); ok {
		t.Fatal("alive before Start")
	}
	stop, err := r.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Alive(ctx, r.BootID()); err != nil || !ok {
		t.Fatalf("Alive after Start = %v, %v", ok, err)
	}
	live, err := r.Live(ctx)
	if err != nil || len(live) != 1 || live[0].BootID != BootID() || live[0].PodName != "api-0" || live[0].PodIP != "10.0.0.7" || live[0].Address != "" {
		t.Fatalf("Live = %+v, %v; want this replica with an empty address", live, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for st.beatCount() < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if st.beatCount() < 3 {
		t.Fatalf("beats = %d, want the heartbeat to repeat", st.beatCount())
	}
	stop()
	stop() // idempotent
	if ok, _ := r.Alive(ctx, r.BootID()); ok {
		t.Error("alive after a clean stop; the row should be deleted")
	}
	if st.deletes != 1 {
		t.Errorf("deletes = %d, want 1", st.deletes)
	}
}

func TestReplicaAliveRules(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := newMemReplicaStore()
	r := NewReplicaRegistry(st, ReplicaIdentity{}, nil)
	st.rows["old"] = sqlc.ApiReplica{BootID: "old", HeartbeatAt: pgtype.Timestamptz{Time: time.Now().Add(-31 * time.Second), Valid: true}}
	st.rows["new"] = sqlc.ApiReplica{BootID: "new", HeartbeatAt: pgtype.Timestamptz{Time: time.Now().Add(-5 * time.Second), Valid: true}}
	for id, want := range map[string]bool{"old": false, "new": true, "missing": false, "": false} {
		if got, err := r.Alive(ctx, id); err != nil || got != want {
			t.Errorf("Alive(%q) = %v, %v; want %v", id, got, err, want)
		}
	}
	live, _ := r.Live(ctx)
	if len(live) != 1 || live[0].BootID != "new" {
		t.Errorf("Live = %+v, want only the fresh replica", live)
	}
}

func TestReplicaStartFailsWhenItCannotRegister(t *testing.T) {
	t.Parallel()
	st := newMemReplicaStore()
	st.failOn = 1
	if _, err := NewReplicaRegistry(st, ReplicaIdentity{}, nil).Start(context.Background()); err == nil {
		t.Fatal("Start succeeded though the first write failed")
	}
}

func TestReplicaHeartbeatSurvivesAMissedBeat(t *testing.T) {
	t.Parallel()
	st := newMemReplicaStore()
	st.failOn = 2
	r := NewReplicaRegistry(st, ReplicaIdentity{}, nil)
	r.interval = 5 * time.Millisecond
	stop, err := r.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	deadline := time.Now().Add(5 * time.Second)
	for st.beatCount() < 4 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if st.beatCount() < 4 {
		t.Fatalf("beats = %d, want the loop to go on after a failed one", st.beatCount())
	}
}
