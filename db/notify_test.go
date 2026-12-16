package db

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// The shared LISTEN helper (IMM-3451): see notify.go. The tests that need a
// database run in CI; the policy sync tests in rbac_sync_test.go also cover
// the Listener end to end.

func TestListenerNeedsADatabase(t *testing.T) {
	t.Parallel()
	if err := NewListener(nil, ListenerOptions{}).Run(context.Background(), nil); err == nil {
		t.Error("Run with no pool returned nil, want an error")
	}
}

func TestNotifyRejectsBadInput(t *testing.T) {
	t.Parallel()
	if err := Notify(context.Background(), nil, "", ""); err == nil {
		t.Error("empty channel: want an error")
	}
	err := Notify(context.Background(), nil, "c", strings.Repeat("x", maxNotifyPayload+1))
	if err == nil || !strings.Contains(err.Error(), "over the limit") {
		t.Errorf("oversized payload: err = %v, want the limit error", err)
	}
}

func TestListenerDelivers(t *testing.T) {
	pool := testPool(t, testSchema(t))
	var mu sync.Mutex
	var got [][]string
	resyncs := 0
	l := NewListener(pool, ListenerOptions{Coalesce: 100 * time.Millisecond})
	l.stats = &listenStats{}
	l.Subscribe("imm3451_a", func(_ context.Context, p []string) error {
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
		return nil
	})
	l.OnResync(func(context.Context) error { mu.Lock(); resyncs++; mu.Unlock(); return nil })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = l.Run(ctx, nil) }()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, "listener never came up", func() bool { return l.stats.listenerPID.Load() != 0 })

	// A burst coalesces into one call with the distinct payloads in order.
	for _, p := range []string{"1", "2", "1", "3"} {
		if err := l.Notify(ctx, "imm3451_a", p); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "burst never handled", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) > 0 })
	mu.Lock()
	first := strings.Join(got[0], ",")
	mu.Unlock()
	if first != "1,2,3" && first != "1" && first != "1,2" {
		t.Errorf("first batch = %q, want a distinct in-order prefix of 1,2,3", first)
	}

	// A channel subscribed while running is listened on after one reconnect,
	// which resyncs.
	late := make(chan []string, 4)
	l.Subscribe("imm3451_b", func(_ context.Context, p []string) error { late <- p; return nil })
	mu.Lock()
	before := resyncs
	mu.Unlock()
	eventually(t, "late subscription never resynced", func() bool { mu.Lock(); defer mu.Unlock(); return resyncs > before })
	eventually(t, "listener not back up", func() bool { return l.stats.listenerPID.Load() != 0 })
	if err := l.Notify(ctx, "imm3451_b", "x"); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-late:
		if len(p) != 1 || p[0] != "x" {
			t.Errorf("late payloads = %v, want [x]", p)
		}
	case <-time.After(syncWait):
		t.Fatal("late channel never delivered")
	}
}
