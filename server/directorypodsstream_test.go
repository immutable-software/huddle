package server

import (
	"context"
	"strings"
	"testing"
	"time"
)

// IMM-3737: the Admin's pods stream is the listing stream with the `pods` event, one fixed all-reading scope and only
// structure wakes.
func startPodsStream(t *testing.T, gap time.Duration) (*syncBuffer, *listingBroker) {
	t.Helper()
	b := lsBroker()
	a := &SessionAPI{runner: &sessionRunner{listing: b, broker: newEventBroker()}}
	a.streamHeartbeat = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	done := make(chan struct{})
	all := func(context.Context) (listingScope, error) { return scopeOf(true, nil, nil), nil }
	go func() {
		defer close(done)
		a.serveListingWith(ctx, out, func() {}, "admin", scopeOf(true, nil, nil), func(context.Context) int { return 200 },
			listingServeOpts{scopeOf: all, structureOnly: true, event: adminPodsEvent, gap: gap})
	}()
	t.Cleanup(func() { cancel(); <-done })
	return out, b
}

func waitPods(t *testing.T, out *syncBuffer, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for strings.Count(out.String(), "event: pods\n") < want {
		if time.Now().After(deadline) {
			t.Fatalf("pods frames = %d, want %d: %q", strings.Count(out.String(), "event: pods\n"), want, out.String())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestPodsStreamSignalsAStructureChangeInAnyProject(t *testing.T) {
	out, b := startPodsStream(t, 20*time.Millisecond)
	waitPods(t, out, 1) // at once, so a client reads on connect
	if strings.Contains(out.String(), "event: listing") {
		t.Fatalf("wrong event name: %q", out.String())
	}
	b.notify(lsProj1) // a run started or ended in some project
	waitPods(t, out, 2)
	b.notify(lsProj2)
	waitPods(t, out, 3)
	b.notifyAll() // a release
	waitPods(t, out, 4)
}

func TestPodsStreamIgnoresEventsOnlyWakes(t *testing.T) {
	out, b := startPodsStream(t, 20*time.Millisecond)
	waitPods(t, out, 1)
	for i := 0; i < 5; i++ {
		b.notifyEvents(lsProj1)
	}
	settle()
	if n := strings.Count(out.String(), "event: pods\n"); n != 1 {
		t.Fatalf("events-only wakes signalled: %d frames: %q", n, out.String())
	}
}

func TestPodsStreamCoalescesABurst(t *testing.T) {
	out, b := startPodsStream(t, 200*time.Millisecond)
	waitPods(t, out, 1)
	for i := 0; i < 20; i++ {
		b.notify(lsProj1)
	}
	waitPods(t, out, 2)
	time.Sleep(450 * time.Millisecond)
	if n := strings.Count(out.String(), "event: pods\n"); n != 2 {
		t.Fatalf("a burst became %d frames, want 2", n)
	}
}

// A wake published by another replica reaches the stream through receive, as for the listing stream.
func TestPodsStreamWakesOnAnotherReplicasChange(t *testing.T) {
	out, b := startPodsStream(t, 20*time.Millisecond)
	waitPods(t, out, 1)
	if err := b.receive(context.Background(), []string{"otherorigin s " + lsProj1 + " -"}); err != nil {
		t.Fatal(err)
	}
	waitPods(t, out, 2)
}
