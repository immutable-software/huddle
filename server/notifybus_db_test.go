package server

import (
	"context"
	"testing"
	"time"

	"github.com/andrewmyhre/huddle/db"
)

// Two replicas over one database (IMM-3452): each has its own Listener and
// its own brokers, and a change on one reaches the streams of the other
// through Postgres. These need the test Postgres and run in CI.

func startListener(t *testing.T, l *db.Listener) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = l.Run(ctx, nil) }()
	t.Cleanup(func() { cancel(); <-done })
}

func TestEventBrokersFanOutOverPostgres(t *testing.T) {
	for _, ch := range []string{ChannelSessionEvents, ChannelProjectFiles} {
		t.Run(ch, func(t *testing.T) {
			pool := testDBPool(t)
			la, lb := db.NewListener(pool, db.ListenerOptions{}), db.NewListener(pool, db.ListenerOptions{})
			a, b := newEventBroker(), newEventBroker()
			a.attach(la, ch, nil)
			b.attach(lb, ch, nil)
			startListener(t, la)
			startListener(t, lb)

			// The listeners resync once LISTEN is in place, which wakes every
			// stream: wait that out, then drain, so the wake below is the NOTIFY.
			time.Sleep(500 * time.Millisecond)
			onB, otherB := b.subscribe("run-1"), b.subscribe("run-2")
			var got bool
			deadline := time.Now().Add(10 * time.Second)
			for !got && time.Now().Before(deadline) {
				a.notify("run-1")
				got = streamWoke(onB, 300*time.Millisecond)
			}
			if !got {
				t.Fatal("a notify on replica A never woke the stream on replica B")
			}
			select {
			case <-otherB.C:
				t.Fatal("the stream of another id was woken")
			default:
			}
		})
	}
}

func TestBlockedChangedFansOutOverPostgres(t *testing.T) {
	pool := testDBPool(t)
	la, lb := db.NewListener(pool, db.ListenerOptions{}), db.NewListener(pool, db.ListenerOptions{})
	store := &memBlockedStore{}
	a, b := NewBlockedUsers(store, nil), NewBlockedUsers(store, nil)
	a.AttachNotify(la)
	b.AttachNotify(lb)
	startListener(t, la)
	startListener(t, lb)

	store.put("u1")
	a.add("u1")
	// Well inside BlockedRefresh (15s): the NOTIFY, not the timer, refreshed b.
	deadline := time.Now().Add(10 * time.Second)
	for !b.IsBlocked("u1") {
		if time.Now().After(deadline) {
			t.Fatal("replica B did not see the block")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
