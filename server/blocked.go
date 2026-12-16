package server

import (
	"context"
	"sync"
	"time"

	"go.uber.org/zap"
)

// The set of blocked users (IMM-2256, docs/self-service-organizations.md
// 2.3). Sessions are Redis values with no index by user, so a block cannot
// delete them: the guard asks this set instead, on every route a session
// reaches, Authenticated ones included. The set is in memory so the check
// costs no query per request. It is refreshed on every block and unblock
// made through this process and on a timer, which is how another replica's
// block reaches this one (BlockedRefresh). With a NotifyBus (AttachNotify) a
// block or unblock also publishes blocked_changed, and every replica
// refreshes at once; the timer stays as the backstop.

// BlockedRefresh is how often the set is re-read from the database. A block
// made on another replica takes at most this long to refuse a live session
// here; sign-in asks the database directly and has no such delay.
const BlockedRefresh = 15 * time.Second

// BlockedStore reads who is blocked (*sqlc.Queries in production).
type BlockedStore interface {
	ListBlockedSubjects(ctx context.Context) ([]string, error)
}

// BlockedChecker is the guard's question.
type BlockedChecker interface {
	IsBlocked(sub string) bool
}

// BlockedUsers is the in-memory set of blocked subjects.
type BlockedUsers struct {
	store BlockedStore
	log   *zap.Logger
	mu    sync.RWMutex
	set   map[string]struct{}
	// reading counts the Refreshes between their read and their swap, and
	// changes holds the add and remove calls made while any is, so a swap
	// does not undo a change newer than its read.
	reading int
	changes []blockedChange
	bus     NotifyBus
}

type blockedChange struct {
	sub     string
	blocked bool
}

// NewBlockedUsers returns an empty set over store. Call Refresh before
// serving: until it has succeeded once nobody is blocked.
func NewBlockedUsers(store BlockedStore, log *zap.Logger) *BlockedUsers {
	if log == nil {
		log = zap.NewNop()
	}
	return &BlockedUsers{store: store, log: log, set: map[string]struct{}{}}
}

// IsBlocked implements BlockedChecker. A nil set blocks nobody.
func (b *BlockedUsers) IsBlocked(sub string) bool {
	if b == nil {
		return false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	_, ok := b.set[sub]
	return ok
}

// Refresh replaces the set with what the database holds, then re-applies
// every add and remove made while it was reading, so a block made here in
// that window is not lost until the next timer. On an error the old set
// stays: a database blip must neither lock everyone out nor let a blocked
// user back in.
func (b *BlockedUsers) Refresh(ctx context.Context) error {
	b.mu.Lock()
	b.reading++
	start := len(b.changes)
	b.mu.Unlock()
	subs, err := b.store.ListBlockedSubjects(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reading--
	defer func() {
		if b.reading == 0 {
			b.changes = nil
		}
	}()
	if err != nil {
		return err
	}
	set := make(map[string]struct{}, len(subs))
	for _, s := range subs {
		set[s] = struct{}{}
	}
	for _, c := range b.changes[start:] {
		if c.blocked {
			set[c.sub] = struct{}{}
		} else {
			delete(set, c.sub)
		}
	}
	b.set = set
	return nil
}

// add and remove apply a block or an unblock this process just wrote, so it
// takes effect here without waiting for the timer.
func (b *BlockedUsers) add(sub string)    { b.apply(sub, true) }
func (b *BlockedUsers) remove(sub string) { b.apply(sub, false) }

func (b *BlockedUsers) apply(sub string, blocked bool) {
	if b == nil {
		return
	}
	defer publish(b.bus, b.log, ChannelBlockedChanged, "")
	b.mu.Lock()
	defer b.mu.Unlock()
	if blocked {
		b.set[sub] = struct{}{}
	} else {
		delete(b.set, sub)
	}
	if b.reading > 0 {
		b.changes = append(b.changes, blockedChange{sub, blocked})
	}
}

// AttachNotify makes a block or unblock on any replica refresh the set here at
// once instead of at the next timer (IMM-3452, channel blocked_changed). The
// payload is empty: the set is re-read from the database. The timer stays as
// the backstop, and a (re)connect of the listener refreshes too. Call it
// before the set is shared with requests.
func (b *BlockedUsers) AttachNotify(bus NotifyBus) {
	if b == nil || bus == nil {
		return
	}
	b.bus = bus
	refresh := func(ctx context.Context) error {
		if err := b.Refresh(ctx); err != nil {
			// A failed read keeps the old set; the timer retries.
			b.log.Warn("refresh the blocked users on a wake-up", zap.Error(err))
		}
		return nil
	}
	bus.Subscribe(ChannelBlockedChanged, func(ctx context.Context, _ []string) error { return refresh(ctx) })
	bus.OnResync(refresh)
}

// Run refreshes the set every interval until ctx ends. A failed refresh is
// logged and the old set kept.
func (b *BlockedUsers) Run(ctx context.Context, interval time.Duration) {
	// replica-safe: each replica refreshes its own copy; a block made on another replica lands within 15 seconds (accepted)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rctx, cancel := context.WithTimeout(ctx, interval)
			if err := b.Refresh(rctx); err != nil {
				b.log.Warn("refresh the blocked users", zap.Error(err))
			}
			cancel()
		}
	}
}

// SignInBlocklist is the sign-in gate's question, answered by the database
// itself (sqlc IsSubjectBlocked), not the cached set.
type SignInBlocklist interface {
	IsSubjectBlocked(ctx context.Context, subject string) (bool, error)
}
