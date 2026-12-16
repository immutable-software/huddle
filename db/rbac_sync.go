package db

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

// Policy sync across API pods (IMM-2194).
//
// The policy is held in memory in every API pod and stored in casbin_rule.
// During a rollout two pods serve at once, and a binding written through one
// was missing from the other until it restarted. The table now announces
// every change itself, and each pod listens:
//
//   - A trigger on casbin_rule (migration 000030) sends NOTIFY on
//     PolicyChannel once per statement that inserts, updates, deletes or
//     truncates a rule, in the same transaction as the change. Postgres
//     delivers it only if the transaction commits. Because it sits on the
//     table, no write site can forget it: the casbin adapter, the
//     organization store's SQL and a hand edit all notify.
//   - WatchPolicy holds one connection (a Listener, notify.go) that LISTENs and reloads the whole
//     policy from the table on each notification. The pod that made the
//     change hears itself too, and reloads what it already has.
//   - A burst of notifications is merged into one reload, and the policy is
//     reloaded every minute with none, so a LISTEN connection that went
//     silent without failing costs at most a minute of staleness.
//   - When the connection drops, WatchPolicy reconnects with a doubling
//     delay and reloads once LISTEN is in place again, because a
//     notification sent while it was away is lost for good. LISTEN comes
//     before the reload so nothing written between the two is missed.
//
// Revocation reaches another pod within a notification, normally a few
// milliseconds, and within the reconnect delay at worst. A pod that cannot
// reach the database at all keeps the policy it last loaded.
//
// LISTEN needs a connection that stays on one backend: a direct one or a
// session-mode pooler. A transaction-mode pgbouncer would hand the
// notification to whichever client held the backend, or none.
//
// A reload reads the table off the enforcer's lock and bounds the read
// (Enforcer.LoadPolicy), so a slow or hung database never stalls Enforce.

// PolicyChannel is the Postgres channel the casbin_rule trigger notifies.
const PolicyChannel = "casbin_policy_changed"

// policyLockKey is the advisory lock key of compound binding changes
// (Enforcer.Atomically), arbitrary but fixed: "hudl" and "rbac" in ASCII.
const policyLockKey int64 = 0x6875646c_72626163

// bindingLockTimeout bounds waiting for the advisory lock. A holder runs a
// few queries, so a wait this long means the database is wedged.
const bindingLockTimeout = 30 * time.Second

// lockRetry is how long Atomically waits before trying the advisory lock
// again while another pod holds it.
const lockRetry = 15 * time.Millisecond

// ErrBindingLock is returned by Atomically when the database half of the
// binding lock cannot be taken, and also when it was lost while the change
// ran. In the second case fn has already RUN and its writes are committed,
// so the error means "not guaranteed to have been exclusive", not "nothing
// happened": a caller must not retry blindly. A fault, not a refusal.
var ErrBindingLock = errors.New("take the binding lock")

// policySync is the state of WatchPolicy, read by the tests.
type policySync struct {
	// listenStats holds listenerPID, notified and lastPayload (notify.go).
	listenStats
	// reloads counts the reloads WatchPolicy made.
	reloads atomic.Int64
	// reloadedPayload is the latest notification payload a finished reload
	// covered. A test sends a notification of its own with a payload of its
	// choosing and waits for it to be reloaded, which means every change
	// committed before it was.
	reloadedPayload atomic.Value // string

	// The following override the defaults when set: the reconnect delays, the
	// wait that merges a burst of notifications into one reload, the safety
	// net reload interval, and the bound on a read of the policy.
	backoffMin, backoffMax time.Duration
	coalesce, resync       time.Duration
	loadTimeout            time.Duration
	// beforeSwap, when set, runs after a read of the policy and before its
	// swap, with the read's number. A test pauses a read there.
	beforeSwap func(seq uint64)
}

// AttachPolicy registers the policy channel and resync on l, so one Listener
// (one LISTEN connection per process) can serve the policy and the other
// cross-replica wake-ups: the caller runs l. WatchPolicy is AttachPolicy on a
// Listener of its own.
func (e *Enforcer) AttachPolicy(l *Listener) {
	l.stats = &e.sync.listenStats
	reload := func(seen string) error {
		if err := e.LoadPolicy(); err != nil {
			return err
		}
		e.sync.reloads.Add(1)
		e.sync.reloadedPayload.Store(seen)
		return nil
	}
	l.Subscribe(PolicyChannel, func(_ context.Context, payloads []string) error {
		return reload(payloads[len(payloads)-1])
	})
	l.OnResync(func(context.Context) error {
		seen, _ := e.sync.lastPayload.Load().(string)
		return reload(seen)
	})
}

// WatchPolicy keeps the enforcer's policy equal to the stored one: see the
// comment above. It blocks until ctx is done and returns nil then; run it in
// its own goroutine. log, when not nil, is told of each connection that
// failed and is about to be retried. It refuses an enforcer with no pool.
//
// It is a Listener (notify.go) with one channel, PolicyChannel, whose
// handler and resync both reload the whole policy.
func (e *Enforcer) WatchPolicy(ctx context.Context, log func(msg string, err error)) error {
	if e.pool == nil {
		return errors.New("watch policy: the enforcer has no database")
	}
	l := NewListener(e.pool, ListenerOptions{
		BackoffMin: e.sync.backoffMin, BackoffMax: e.sync.backoffMax,
		Coalesce: e.sync.coalesce, Resync: e.sync.resync,
	})
	e.AttachPolicy(l)
	return l.Run(ctx, log)
}
