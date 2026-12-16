package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"
)

// fakeBus is a NotifyBus with no database: Notify calls the handlers of the
// channel, as a notification does, and a test fires the resync callbacks.
type fakeBus struct {
	mu      sync.Mutex
	subs    map[string][]db.NotifyHandler
	resyncs []func(context.Context) error
	sent    []string
}

func (f *fakeBus) Subscribe(ch string, h db.NotifyHandler) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.subs == nil {
		f.subs = map[string][]db.NotifyHandler{}
	}
	f.subs[ch] = append(f.subs[ch], h)
}

func (f *fakeBus) OnResync(fn func(context.Context) error) {
	f.mu.Lock()
	f.resyncs = append(f.resyncs, fn)
	f.mu.Unlock()
}

func (f *fakeBus) Notify(ctx context.Context, ch, payload string) error {
	f.mu.Lock()
	hs := append([]db.NotifyHandler(nil), f.subs[ch]...)
	f.sent = append(f.sent, ch+":"+payload)
	f.mu.Unlock()
	for _, h := range hs {
		_ = h(ctx, []string{payload})
	}
	return nil
}

func (f *fakeBus) resync() {
	f.mu.Lock()
	fns := append([]func(context.Context) error(nil), f.resyncs...)
	f.mu.Unlock()
	for _, fn := range fns {
		_ = fn(context.Background())
	}
}

func streamWoke(s *streamSub, d time.Duration) bool {
	select {
	case <-s.C:
		return true
	case <-time.After(d):
		return false
	}
}

func TestEventBrokerAttachedPublishesAndWakes(t *testing.T) {
	t.Parallel()
	bus := &fakeBus{}
	b := newEventBroker()
	b.attach(bus, ChannelSessionEvents, zap.NewNop())
	mine, other := b.subscribe("s1"), b.subscribe("s2")
	b.notify("s1")
	if !streamWoke(mine, 2*time.Second) {
		t.Fatal("the stream of s1 was not woken")
	}
	if streamWoke(other, 100*time.Millisecond) {
		t.Fatal("the stream of s2 was woken by a notify of s1")
	}
	eventuallyTrue(t, func() bool {
		bus.mu.Lock()
		defer bus.mu.Unlock()
		return len(bus.sent) == 1 && bus.sent[0] == "session_events:s1"
	})
}

func TestEventBrokerResyncWakesEveryStream(t *testing.T) {
	t.Parallel()
	bus := &fakeBus{}
	b := newEventBroker()
	b.attach(bus, ChannelProjectFiles, nil)
	a, c := b.subscribe("p1"), b.subscribe("p2")
	bus.resync()
	if !streamWoke(a, 2*time.Second) || !streamWoke(c, 2*time.Second) {
		t.Fatal("a resync did not wake every local stream")
	}
}

func TestEventBrokerWithoutBusStaysLocal(t *testing.T) {
	t.Parallel()
	b := newEventBroker()
	s := b.subscribe("x")
	b.notify("x")
	if !streamWoke(s, time.Second) {
		t.Fatal("a local notify did not wake the stream")
	}
}

// memBlockedStore is a blocked table shared by two replicas.
type memBlockedStore struct {
	mu   sync.Mutex
	subs []string
}

func (m *memBlockedStore) ListBlockedSubjects(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.subs...), nil
}

func (m *memBlockedStore) put(sub string) { m.mu.Lock(); m.subs = append(m.subs, sub); m.mu.Unlock() }

func TestBlockedUsersRefreshOnNotifyAndResync(t *testing.T) {
	t.Parallel()
	bus := &fakeBus{}
	store := &memBlockedStore{}
	a, b := NewBlockedUsers(store, nil), NewBlockedUsers(store, nil)
	a.AttachNotify(bus)
	b.AttachNotify(bus)
	store.put("u1")
	a.add("u1")
	eventuallyTrue(t, func() bool { return b.IsBlocked("u1") })

	store.put("u2")
	bus.resync()
	if !b.IsBlocked("u2") {
		t.Fatal("a resync did not refresh the set")
	}
}

func eventuallyTrue(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in 5s")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
