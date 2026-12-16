package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A shared Postgres LISTEN/NOTIFY helper (IMM-3451, plan row P2 of
// docs/design/multiple-replicas.md), extracted from the policy sync of
// rbac_sync.go so the casbin policy, the listing broker and the other
// cross-replica wake-ups do not each copy it.
//
// A Listener holds one connection per process, hijacked from the pool, that
// LISTENs on every channel subscribed to. What it guarantees:
//
//   - Contentless wake-ups. A payload is a hint, never the data: send
//     nothing, or an id, and let the handler re-read the table. NOTIFY is
//     lossy (a notification sent while the connection is down is gone for
//     good, and Postgres caps a payload at 8000 bytes), so the table stays
//     the source of truth.
//   - Coalescing. After a notification the listener waits a short interval
//     for the rest of a burst, then calls each affected channel's handlers
//     once with the distinct payloads of the burst, in arrival order. A
//     notification that arrives during a handler gives one more call.
//   - Reconnect with a doubling delay (250ms up to 10s) when the connection
//     fails or a handler returns an error, and a resync after every
//     (re)connect: LISTEN is in place first, then each OnResync callback
//     runs, so a change committed between the two is not missed.
//   - A safety net: the OnResync callbacks also run every 60 seconds with no
//     notification, for a connection that stopped delivering without
//     failing (a proxy that dropped it silently).
//
// LISTEN needs a connection that stays on one backend: a direct one or a
// session-mode pooler, not a transaction-mode pgbouncer.
//
// A notification is delivered to this process too, including the one it sent
// itself with Notify, so a handler must be idempotent.

// Timings of a Listener: the first reconnect delay and the cap it doubles to,
// how long a burst of notifications is given to finish before the handlers
// run, and the interval of the safety net resync.
const (
	watchBackoffMin = 250 * time.Millisecond
	watchBackoffMax = 10 * time.Second
	watchCoalesce   = 50 * time.Millisecond
	watchResync     = 60 * time.Second
)

// maxNotifyPayload is Postgres's limit on a NOTIFY payload, in bytes.
const maxNotifyPayload = 7999

// NotifyHandler is called with the distinct payloads, in arrival order, of a
// coalesced burst of notifications on one channel. An error makes the
// Listener drop the connection and reconnect (and so resync): return one
// only when the process cannot be left stale.
type NotifyHandler func(ctx context.Context, payloads []string) error

// ListenerOptions overrides the default timings; zero values keep them.
type ListenerOptions struct {
	BackoffMin, BackoffMax time.Duration
	Coalesce, Resync       time.Duration
}

// listenStats is what a test reads off a Listener.
type listenStats struct {
	// listenerPID is the backend pid of the LISTEN connection while it is up
	// and resynced, and 0 while it is down.
	listenerPID atomic.Int64
	// notified counts the notifications received, before any are coalesced.
	notified atomic.Int64
	// lastPayload is the payload of the latest notification received.
	lastPayload atomic.Value // string
}

// Listener multiplexes the channels of one process over one LISTEN
// connection. Create it with NewListener, Subscribe and OnResync, then run
// it with Run in its own goroutine.
type Listener struct {
	pool *pgxpool.Pool
	opts ListenerOptions
	// stats, when set, is updated by the listener (tests).
	stats *listenStats

	mu      sync.Mutex
	subs    map[string][]NotifyHandler
	pending map[string][]string // payloads received, not yet handled
	resyncs []func(ctx context.Context) error
	kick    chan struct{} // a channel was subscribed while running
	dirty   chan struct{} // pending is not empty
	running bool
}

// NewListener returns a Listener over pool's database. It does nothing until
// Run.
func NewListener(pool *pgxpool.Pool, opts ListenerOptions) *Listener {
	return &Listener{
		pool:    pool,
		opts:    opts,
		subs:    map[string][]NotifyHandler{},
		pending: map[string][]string{},
		kick:    make(chan struct{}, 1),
		dirty:   make(chan struct{}, 1),
	}
}

// Subscribe registers h for notifications on channel. Several handlers may
// share a channel. It may be called before or after Run: a channel added
// while running makes the listener reconnect once to LISTEN on it, which
// also resyncs.
func (l *Listener) Subscribe(channel string, h NotifyHandler) {
	l.mu.Lock()
	l.subs[channel] = append(l.subs[channel], h)
	running := l.running
	l.mu.Unlock()
	if running {
		select {
		case l.kick <- struct{}{}:
		default:
		}
	}
}

// OnResync registers fn to run after every (re)connect, once LISTEN is in
// place, and every 60 seconds as the safety net. It re-reads whatever the
// process caches from the database. An error makes the listener reconnect.
func (l *Listener) OnResync(fn func(ctx context.Context) error) {
	l.mu.Lock()
	l.resyncs = append(l.resyncs, fn)
	l.mu.Unlock()
}

// Notify sends payload on channel through the pool, as pg_notify does. Use
// it when the change has no table trigger of its own; to notify in the same
// transaction as a write, run pg_notify in that transaction instead, so the
// notification goes out only if it commits. payload should be empty or an id.
func (l *Listener) Notify(ctx context.Context, channel, payload string) error {
	return Notify(ctx, l.pool, channel, payload)
}

// Notify is Notify on a Listener without needing one.
func Notify(ctx context.Context, pool *pgxpool.Pool, channel, payload string) error {
	if channel == "" {
		return errors.New("notify: empty channel")
	}
	if len(payload) > maxNotifyPayload {
		return fmt.Errorf("notify %s: payload of %d bytes is over the limit of %d", channel, len(payload), maxNotifyPayload)
	}
	if _, err := pool.Exec(ctx, "SELECT pg_notify($1, $2)", channel, payload); err != nil {
		return fmt.Errorf("notify %s: %w", channel, err)
	}
	return nil
}

// errResubscribe ends a connection to add a channel; Run reconnects at once.
var errResubscribe = errors.New("channels changed")

// Run keeps the connection up until ctx is done and returns nil then. It
// refuses a Listener with no pool, and a second concurrent Run. log, when
// not nil, is told of each connection that failed and is about to be retried.
func (l *Listener) Run(ctx context.Context, log func(msg string, err error)) error {
	if l.pool == nil {
		return errors.New("listen: no database")
	}
	l.mu.Lock()
	if l.running {
		l.mu.Unlock()
		return errors.New("listen: already running")
	}
	l.running = true
	l.mu.Unlock()
	defer func() { l.mu.Lock(); l.running = false; l.mu.Unlock() }()

	lo, hi := l.opts.BackoffMin, l.opts.BackoffMax
	if lo <= 0 {
		lo = watchBackoffMin
	}
	if hi <= 0 {
		hi = watchBackoffMax
	}
	delay := lo
	for ctx.Err() == nil {
		loaded, err := l.listenOnce(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, errResubscribe) {
			continue
		}
		if log != nil {
			log("listener lost, reconnecting", err)
		}
		if loaded {
			delay = lo // it was healthy for a while: start over
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(delay*2, hi)
	}
	return nil
}

// channels is the sorted names subscribed to.
func (l *Listener) channels() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, 0, len(l.subs))
	for c := range l.subs {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

func (l *Listener) resync(ctx context.Context) error {
	l.mu.Lock()
	fns := slices.Clone(l.resyncs)
	l.mu.Unlock()
	for _, fn := range fns {
		if err := fn(ctx); err != nil {
			return err
		}
	}
	return nil
}

// listenOnce runs one LISTEN connection until it fails or ctx is done. It
// reports whether the connection got as far as resyncing.
//
// One goroutine reads notifications and only records them; this one runs
// the handlers. A burst is merged: after the first notification it waits the
// coalesce interval for the rest, then calls the handlers once.
func (l *Listener) listenOnce(ctx context.Context) (loaded bool, err error) {
	pc, err := l.pool.Acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("acquire a connection: %w", err)
	}
	// The listener holds its connection for as long as the process runs, so
	// it leaves the pool rather than taking one of its slots for good.
	conn := pc.Hijack()
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if l.stats != nil {
		defer l.stats.listenerPID.Store(0)
	}

	listening := l.channels()
	for _, c := range listening {
		if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{c}.Sanitize()); err != nil {
			return false, fmt.Errorf("listen %s: %w", c, err)
		}
	}
	// After LISTEN, so a change committed from here on notifies this
	// connection and one committed before is in what the resync reads.
	if err := l.resync(ctx); err != nil {
		return false, err
	}
	if l.stats != nil {
		l.stats.listenerPID.Store(int64(conn.PgConn().PID()))
	}

	rctx, stop := context.WithCancel(ctx)
	readErr := make(chan error, 1)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			n, err := conn.WaitForNotification(rctx)
			if err != nil {
				readErr <- fmt.Errorf("wait for a notification: %w", err)
				return
			}
			if l.stats != nil {
				l.stats.notified.Add(1)
				l.stats.lastPayload.Store(n.Payload)
			}
			l.mu.Lock()
			l.pending[n.Channel] = append(l.pending[n.Channel], n.Payload)
			l.mu.Unlock()
			select {
			case l.dirty <- struct{}{}:
			default: // already marked
			}
		}
	}()
	// The reader must be gone before the deferred Close touches the conn.
	defer func() { stop(); <-readDone }()

	coalesce, resync := l.opts.Coalesce, l.opts.Resync
	if coalesce <= 0 {
		coalesce = watchCoalesce
	}
	if resync <= 0 {
		resync = watchResync
	}
	tick := time.NewTicker(resync)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case err := <-readErr:
			return true, err
		case <-l.kick:
			if !slices.Equal(listening, l.channels()) {
				return true, errResubscribe
			}
		case <-tick.C:
			if err := l.resync(ctx); err != nil {
				return true, err
			}
		case <-l.dirty:
			select { // let the rest of a burst arrive
			case <-time.After(coalesce):
			case <-ctx.Done():
				return true, ctx.Err()
			}
			select {
			case <-l.dirty:
			default:
			}
			if err := l.dispatch(ctx); err != nil {
				return true, err
			}
		}
	}
}

// dispatch hands the pending payloads to their channels' handlers.
func (l *Listener) dispatch(ctx context.Context) error {
	l.mu.Lock()
	batch := l.pending
	l.pending = map[string][]string{}
	l.mu.Unlock()
	chans := make([]string, 0, len(batch))
	for c := range batch {
		chans = append(chans, c)
	}
	slices.Sort(chans)
	for _, c := range chans {
		var distinct []string
		for _, p := range batch[c] {
			if !slices.Contains(distinct, p) {
				distinct = append(distinct, p)
			}
		}
		l.mu.Lock()
		hs := slices.Clone(l.subs[c])
		l.mu.Unlock()
		for _, h := range hs {
			if err := h(ctx, distinct); err != nil {
				return err
			}
		}
	}
	return nil
}
