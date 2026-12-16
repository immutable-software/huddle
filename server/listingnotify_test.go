package server

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/andrewmyhre/huddle/db"
)

func TestListingPayloadsSplit(t *testing.T) {
	t.Parallel()
	var users []string
	for i := range 100 {
		users = append(users, fmt.Sprintf("user-%036d", i))
	}
	out := listingPayloads("o1", listingKindStructure, "p1", users, 1000, 20)
	if len(out) < 4 {
		t.Fatalf("100 users in 1000 byte payloads should split, got %d", len(out))
	}
	seen := map[string]bool{}
	for _, p := range out {
		if len(p) > 1000 {
			t.Fatalf("payload of %d bytes is over the cap", len(p))
		}
		f := strings.Fields(p)
		if len(f) != 4 || f[0] != "o1" || f[1] != "s" || f[2] != "p1" {
			t.Fatalf("bad payload %q", p)
		}
		for _, u := range strings.Split(f[3], ",") {
			seen[u] = true
		}
	}
	if len(seen) != 100 {
		t.Fatalf("users across payloads = %d, want 100", len(seen))
	}
	// Too many chunks falls back to a wake-all.
	if out := listingPayloads("o1", listingKindStructure, "p1", users, 1000, 2); len(out) != 1 || out[0] != "o1 a - -" {
		t.Fatalf("fallback = %v", out)
	}
	// No users and no project still encodes.
	if out := listingPayloads("o1", listingKindEvents, "", nil, 1000, 2); len(out) != 1 || out[0] != "o1 e - -" {
		t.Fatalf("empty = %v", out)
	}
}

func TestListingReceiveWakesScopedAndSkipsOwn(t *testing.T) {
	t.Parallel()
	b := lsBroker()
	one := b.subscribe("u1", lsScope(false, nil, []string{lsProj1}))
	two := b.subscribe("u2", lsScope(false, nil, []string{lsProj2}))
	ctx := context.Background()
	if err := b.receive(ctx, []string{b.origin + " s p-x -", "other s " + lsProj1 + " -"}); err != nil {
		t.Fatal(err)
	}
	if !woke(one) || woke(two) {
		t.Fatal("a remote project wake must reach only the stream that reads it")
	}
	if one.peek() != listingStructure {
		t.Fatal("structure reason lost")
	}
	one.take()
	_ = b.receive(ctx, []string{"other e " + lsProj1 + " -"})
	if !woke(one) || one.peek() != listingEvents {
		t.Fatal("an events wake keeps its reason")
	}
	_ = b.receive(ctx, []string{"other s - u2"})
	if woke(one) || !woke(two) {
		t.Fatal("a remote user wake must reach only that user")
	}
	// Own origin: no wake. Garbage and "a": wake all.
	_ = b.receive(ctx, []string{b.origin + " s " + lsProj1 + " u1"})
	if woke(one) {
		t.Fatal("own payload woke the stream twice")
	}
	_ = b.receive(ctx, []string{"junk"})
	if !woke(one) || !woke(two) {
		t.Fatal("a payload that cannot be read wakes every stream")
	}
}

func TestListingResyncWakesAll(t *testing.T) {
	t.Parallel()
	b := lsBroker()
	one := b.subscribe("u1", lsScope(false, nil, []string{lsProj1}))
	two := b.subscribe("u2", lsScope(false, nil, nil))
	b.wakeAllLocal()
	if !woke(one) || !woke(two) || one.peek() != listingStructure {
		t.Fatal("a resync wakes every stream fully")
	}
}

// Two brokers on one database: a write through A wakes a stream on B (CI,
// HUDDLE_TEST_DATABASE_URL).
func TestListingBrokersWakeAcrossReplicas(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := func() *listingBroker {
		b := lsBroker()
		l := db.NewListener(pool, db.ListenerOptions{Coalesce: 5 * time.Millisecond})
		run := b.attach(l, nil)
		go run(ctx)
		go func() { _ = l.Run(ctx, nil) }()
		return b
	}
	a, b := start(), start()
	onB := b.subscribe("u1", lsScope(false, nil, []string{lsProj1}))
	other := b.subscribe("u2", lsScope(false, nil, []string{lsProj2}))
	onA := a.subscribe("u1", lsScope(false, nil, []string{lsProj1}))

	waitWake := func(s *listingSub) bool {
		select {
		case <-s.C:
			return true
		case <-time.After(5 * time.Second):
			return false
		}
	}
	// The listener's first resync wakes every stream; let that settle.
	time.Sleep(500 * time.Millisecond)
	for _, s := range []*listingSub{onA, onB, other} {
		woke(s)
		s.take()
	}
	a.notify(lsProj1)
	if !waitWake(onB) {
		t.Fatal("a write through A did not wake the stream on B")
	}
	if !woke(onA) {
		t.Fatal("the local stream on A is woken at once")
	}
	time.Sleep(200 * time.Millisecond)
	if woke(other) {
		t.Fatal("a stream outside the project was woken")
	}
	if woke(onA) {
		t.Fatal("A's own notification woke its stream a second time")
	}
	a.notify("", "u2")
	if !waitWake(other) {
		t.Fatal("a user wake through A did not reach u2 on B")
	}
}
