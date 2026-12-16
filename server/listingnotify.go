package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andrewmyhre/huddle/db"
	"go.uber.org/zap"
)

// The listing broker over Postgres LISTEN/NOTIFY (IMM-3449,
// docs/design/multiple-replicas.md, plan row IMM-3449).
//
// A write wakes this replica's streams at once (the local fast path) and
// publishes a contentless wake-up on ListingChannel; every other replica's
// handler wakes its own streams the same way. The publisher's own copy of
// the notification is skipped by its origin id, so a write wakes a stream
// once on the replica that made it.
//
// A payload is "origin kind project users": the broker's random id, the
// category (s structure, e events, a all streams), the project uuid ("-" for
// none, an id, not content: it keeps a scope from waking everyone) and
// comma-joined user ids ("-" for none). Postgres caps a payload at 8000
// bytes, so many users are split over several payloads, and a fan-out that
// would need more than listingMaxChunks falls back to one "wake all"
// payload. NOTIFY is lossy: after every (re)connect of the listener, and at
// its 60 second safety net, every local stream is woken fully, because a
// wake-up sent while the connection was down is gone.

// ListingChannel is the Postgres channel the listing wake-ups travel on.
const ListingChannel = "listing_wake"

const (
	listingKindStructure = "s"
	listingKindEvents    = "e"
	listingKindAll       = "a"
	listingNone          = "-"
)

// listingPayloadMax is the largest payload published, under the 7999 byte
// cap of db.Notify; listingMaxChunks the most payloads one wake may split
// into before it becomes a wake-all.
var (
	listingPayloadMax = 7000
	listingMaxChunks  = 8
)

// listingPayloads encodes a wake as payloads of at most max bytes each.
func listingPayloads(origin, kind, project string, users []string, max, maxChunks int) []string {
	if kind == listingKindAll {
		return []string{origin + " a - -"}
	}
	if project == "" {
		project = listingNone
	}
	head := origin + " " + kind + " " + project + " "
	var out []string
	var cur []string
	size := len(head)
	flush := func() {
		if len(cur) == 0 {
			return
		}
		out = append(out, head+strings.Join(cur, ","))
		cur, size = nil, len(head)
	}
	for _, u := range users {
		if u == "" {
			continue
		}
		if len(cur) > 0 && size+1+len(u) > max {
			flush()
		}
		cur = append(cur, u)
		size += len(u) + 1
	}
	flush()
	if len(out) == 0 {
		out = []string{head + listingNone}
	}
	if len(out) > maxChunks {
		return []string{origin + " a - -"}
	}
	return out
}

// listingPublisher sends a broker's wake-ups. Publishing never blocks a
// write: payloads wait in a set (equal ones merge) that one goroutine
// drains.
type listingPublisher struct {
	send    func(ctx context.Context, payload string) error
	mu      sync.Mutex
	pending []string
	kick    chan struct{}
}

func (p *listingPublisher) add(payloads []string) {
	p.mu.Lock()
	for _, s := range payloads {
		if !slices.Contains(p.pending, s) {
			p.pending = append(p.pending, s)
		}
	}
	p.mu.Unlock()
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

func (p *listingPublisher) drain(ctx context.Context, log *zap.Logger) {
	p.mu.Lock()
	batch := p.pending
	p.pending = nil
	p.mu.Unlock()
	for i, s := range batch {
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := p.send(sctx, s)
		cancel()
		if err != nil {
			// Other replicas miss this wake until their next event or
			// resync; the local one already happened.
			log.Warn("listing wake-up not published", zap.Error(err), zap.Int("dropped", len(batch)-i))
			return
		}
	}
}

func (p *listingPublisher) run(ctx context.Context, log *zap.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.kick:
			p.drain(ctx, log)
		}
	}
}

func newListingOrigin() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// publish tells the other replicas of a wake. A no-op until attach.
func (b *listingBroker) publish(kind, project string, users []string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	p := b.pub
	b.mu.Unlock()
	if p == nil {
		return
	}
	p.add(listingPayloads(b.origin, kind, project, users, listingPayloadMax, listingMaxChunks))
}

// wakeAllLocal wakes every local stream as structure.
func (b *listingBroker) wakeAllLocal() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.subs {
		s.wakeStructure()
	}
}

// receive handles the payloads of a burst from the listener: the other
// replicas' wake-ups, woken locally without publishing again.
func (b *listingBroker) receive(_ context.Context, payloads []string) error {
	for _, p := range payloads {
		f := strings.Fields(p)
		if len(f) != 4 {
			b.wakeAllLocal() // not ours to understand: wake, never miss
			continue
		}
		if f[0] == b.origin {
			continue // this broker's own, already woken locally
		}
		switch f[1] {
		case listingKindStructure, listingKindEvents:
			project := f[2]
			if project == listingNone {
				project = ""
			}
			var users []string
			if f[3] != listingNone {
				users = strings.Split(f[3], ",")
			}
			reason := listingStructure
			if f[1] == listingKindEvents {
				reason = listingEvents
			}
			b.wake(reason, project, users)
		default:
			b.wakeAllLocal()
		}
	}
	return nil
}

// attach wires the broker to l: wake-ups arrive on ListingChannel, a resync
// wakes every local stream, and the returned function publishes this
// broker's wake-ups until ctx is done. The caller runs l (once per process,
// shared with the policy sync).
func (b *listingBroker) attach(l *db.Listener, log *zap.Logger) (run func(ctx context.Context)) {
	if log == nil {
		log = zap.NewNop()
	}
	p := &listingPublisher{
		send: func(ctx context.Context, payload string) error { return l.Notify(ctx, ListingChannel, payload) },
		kick: make(chan struct{}, 1),
	}
	b.mu.Lock()
	b.pub = p
	b.mu.Unlock()
	l.Subscribe(ListingChannel, b.receive)
	l.OnResync(func(context.Context) error { b.wakeAllLocal(); return nil })
	return func(ctx context.Context) { p.run(ctx, log) }
}
