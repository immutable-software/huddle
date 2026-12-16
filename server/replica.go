package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The replica registry (IMM-3450, epic IMM-3447, docs/design/multiple-replicas.md
// part 1a, plan row P1). Each API process draws a boot id at start, registers it
// in api_replicas, refreshes the row every replicaHeartbeatEvery and deletes it
// on a clean stop. A replica is dead once its heartbeat is older than
// replicaDeadAfter, judged on the database clock (the SQL holds the same 30
// seconds: db/query/replicas.sql). Later work uses it: owner-scoped sweeps (P6),
// forwarding to the owner (P5), workflow leases (P13). This file only keeps the
// table and answers who is alive; it forwards nothing and sweeps nothing.
const (
	// replicaHeartbeatEvery is how often a process refreshes its row.
	replicaHeartbeatEvery = 10 * time.Second
	// replicaDeadAfter is the heartbeat age past which a replica is dead:
	// three missed beats. Keep it equal to the interval in replicas.sql.
	replicaDeadAfter = 30 * time.Second
	// replicaDeleteTimeout bounds the delete a clean stop makes once its
	// context is gone.
	replicaDeleteTimeout = 5 * time.Second
)

// processBootID is this process's boot id: random, drawn once at start, never
// reused. It stamps the sessions and workflow runs the process claims
// (owner_boot_id).
var processBootID = newBootID()

func newBootID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// No entropy is a broken host: a boot id shared between processes
		// would make two replicas look like one.
		panic(fmt.Sprintf("replica: draw a boot id: %v", err))
	}
	return hex.EncodeToString(b)
}

// BootID is this process's boot id.
func BootID() string { return processBootID }

// ownerBootID is BootID as the nullable column the claim queries take.
func ownerBootID() pgtype.Text { return pgtype.Text{String: processBootID, Valid: true} }

// Replica is one live API process, as ListLive reports it.
type Replica struct {
	BootID  string
	PodName string
	PodIP   string
	// Address is where another replica reaches this one: host:port of its
	// HTTP API, the pod IP and the API port (forward.go dials it).
	Address     string
	StartedAt   time.Time
	HeartbeatAt time.Time
}

// replicaStore is the part of the database the registry uses; *sqlc.Queries
// is the real one.
type replicaStore interface {
	UpsertReplica(ctx context.Context, arg sqlc.UpsertReplicaParams) error
	DeleteReplica(ctx context.Context, bootID string) (int64, error)
	ReplicaAlive(ctx context.Context, bootID string) (bool, error)
	ListLiveReplicas(ctx context.Context) ([]sqlc.ApiReplica, error)
	DeleteDeadReplicas(ctx context.Context) (int64, error)
}

// ReplicaIdentity says how others find this process.
type ReplicaIdentity struct {
	PodName string
	PodIP   string
	// Address is the host:port other replicas forward run requests to: the
	// pod IP and the API's HTTP port (IMM-3456). Empty when the pod has no
	// IP (the local driver), which makes the replica unreachable to
	// forwards: its sessions answer 409 as before.
	Address string
}

// ReplicaIdentityFromEnv reads the pod's name (HOSTNAME), its IP (POD_IP, set
// by the chart, IMM-3454) and the API's port (HUDDLE_ADDR, default 8080), and
// registers the pod IP with that port as the address forwarding dials.
func ReplicaIdentityFromEnv() ReplicaIdentity {
	name := os.Getenv("HOSTNAME")
	if name == "" {
		name, _ = os.Hostname()
	}
	return replicaIdentity(name, os.Getenv("POD_IP"), os.Getenv("HUDDLE_ADDR"))
}

// replicaIdentity builds the identity from the pod's name and IP and the
// API's listen address (":8080" or "host:port"; empty is :8080).
func replicaIdentity(name, ip, listen string) ReplicaIdentity {
	id := ReplicaIdentity{PodName: name, PodIP: ip}
	if ip == "" {
		return id
	}
	port := "8080"
	if _, p, err := net.SplitHostPort(listen); err == nil && p != "" {
		port = p
	}
	id.Address = net.JoinHostPort(ip, port)
	return id
}

// ReplicaRegistry registers this process and answers who is alive.
type ReplicaRegistry struct {
	store    replicaStore
	id       ReplicaIdentity
	log      *zap.Logger
	interval time.Duration
}

// NewReplicaRegistry builds the registry. Start it with Start.
func NewReplicaRegistry(store replicaStore, id ReplicaIdentity, log *zap.Logger) *ReplicaRegistry {
	if log == nil {
		log = zap.NewNop()
	}
	return &ReplicaRegistry{store: store, id: id, log: log, interval: replicaHeartbeatEvery}
}

// BootID is this process's boot id.
func (r *ReplicaRegistry) BootID() string { return processBootID }

// Alive reports whether the replica with this boot id has a heartbeat younger
// than 30 seconds. An empty id (a row never claimed) is not alive.
func (r *ReplicaRegistry) Alive(ctx context.Context, bootID string) (bool, error) {
	if bootID == "" {
		return false, nil
	}
	return r.store.ReplicaAlive(ctx, bootID)
}

// Live lists the replicas with a heartbeat younger than 30 seconds, oldest
// first. This process is in it once Start has registered it.
func (r *ReplicaRegistry) Live(ctx context.Context) ([]Replica, error) {
	rows, err := r.store.ListLiveReplicas(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Replica, 0, len(rows))
	for _, row := range rows {
		out = append(out, Replica{
			BootID: row.BootID, PodName: row.PodName, PodIP: row.PodIp, Address: row.Address,
			StartedAt: row.StartedAt.Time, HeartbeatAt: row.HeartbeatAt.Time,
		})
	}
	return out, nil
}

// Prune deletes the rows of replicas that died without a clean stop (no
// heartbeat for ten minutes) and reports how many. Liveness is unchanged by
// it: a missing row already reads as dead.
func (r *ReplicaRegistry) Prune(ctx context.Context) (int64, error) {
	return r.store.DeleteDeadReplicas(ctx)
}

func (r *ReplicaRegistry) beat(ctx context.Context) error {
	return r.store.UpsertReplica(ctx, sqlc.UpsertReplicaParams{
		BootID: processBootID, PodName: r.id.PodName, PodIp: r.id.PodIP, Address: r.id.Address,
	})
}

// Start registers this process (an error when it cannot, so a replica that
// cannot be seen does not serve), then refreshes the row every 10 seconds
// until ctx ends. The returned stop ends the loop and deletes the row, so a
// clean stop leaves nothing for the others to wait out.
func (r *ReplicaRegistry) Start(ctx context.Context) (stop func(), err error) {
	if err := r.beat(ctx); err != nil {
		return nil, fmt.Errorf("register the replica: %w", err)
	}
	r.log.Info("replica registered", zap.String("boot_id", processBootID), zap.String("pod", r.id.PodName))
	loopCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	// replica-safe: every replica heartbeats its own row.
	go func() {
		defer wg.Done()
		t := time.NewTicker(r.interval)
		defer t.Stop()
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-t.C:
				// A missed beat is logged, not fatal: the next one
				// re-creates the row and the lease allows three misses.
				if err := r.beat(loopCtx); err != nil && !errors.Is(err, context.Canceled) {
					r.log.Warn("replica heartbeat failed", zap.Error(err))
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			wg.Wait()
			dctx, dcancel := context.WithTimeout(context.WithoutCancel(ctx), replicaDeleteTimeout)
			defer dcancel()
			if _, err := r.store.DeleteReplica(dctx, processBootID); err != nil {
				r.log.Warn("replica deregister failed; the lease will expire", zap.Error(err))
			}
		})
	}, nil
}

// OwnerSweepEvery is how often serve repeats the owner-scoped sweep
// (IMM-3455): a replica's lease is 30 seconds, so a dead replica's sessions
// and pods are recovered 30 to 45 seconds after its last heartbeat.
const OwnerSweepEvery = 15 * time.Second

// RunOwnerSweeps calls each step in order every interval until ctx ends: the
// sessions' sweep first (it fences the dead owner's runs), then the hub's
// Cleanup (it kills their pods), then the registry's prune. A failed step is
// logged and the next step still runs; every step is safe to run on every
// replica at once (each statement is idempotent). It blocks; run it in a
// goroutine.
func RunOwnerSweeps(ctx context.Context, interval time.Duration, log *zap.Logger, steps ...func(context.Context) error) {
	if log == nil {
		log = zap.NewNop()
	}
	// replica-safe: every step only acts on dead owners and is idempotent, so all replicas may run it at once (IMM-3455)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, step := range steps {
				if err := step(ctx); err != nil && !errors.Is(err, context.Canceled) {
					log.Warn("owner sweep step failed", zap.Error(err))
				}
			}
		}
	}
}
