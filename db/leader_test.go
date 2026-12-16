package db

import (
	"context"
	"testing"
	"time"
)

const testLeaderKey int64 = 0x1eade2

func shortLeaderTimings(t *testing.T) {
	oldR, oldC := leaderRetryInterval, leaderCheckInterval
	leaderRetryInterval, leaderCheckInterval = 100*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { leaderRetryInterval, leaderCheckInterval = oldR, oldC })
}

// Two contenders on one database: exactly one leads, the standby takes over
// when the leader's connection is killed, and the old leader's context is
// cancelled.
func TestRunAsLeaderTwoContenders(t *testing.T) {
	// Not parallel: it changes the package timings.
	shortLeaderTimings(t)
	pool := seededPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	type start struct {
		who string
		ctx context.Context
	}
	started := make(chan start, 4)
	run := func(who string) (stop func()) {
		c, cc := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = RunAsLeader(c, pool, testLeaderKey, func(lc context.Context) error {
				started <- start{who, lc}
				<-lc.Done()
				return nil
			})
		}()
		return func() { cc(); <-done }
	}
	stopA := run("a")
	defer stopA()
	stopB := run("b")
	defer stopB()

	var first start
	select {
	case first = <-started:
	case <-ctx.Done():
		t.Fatal("nobody became leader")
	}
	select {
	case s := <-started:
		t.Fatalf("%s also led while %s held the lock", s.who, first.who)
	case <-time.After(500 * time.Millisecond):
	}

	// Kill the leader's lock connection.
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(pg_terminate_backend(pid)) FROM pg_locks
		WHERE locktype = 'advisory' AND granted AND classid::bigint = ($1::bigint >> 32) AND objid::bigint = ($1::bigint & 4294967295)`, testLeaderKey).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("terminated %d lock holders, want 1", n)
	}
	select {
	case <-first.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("leader context not cancelled after connection loss")
	}
	// Either contender may win the retry (the old leader goes standby too).
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("no new leader after connection loss")
	}
}

// Cancelling the parent context returns nil and releases the lock.
func TestRunAsLeaderReleasesOnCancel(t *testing.T) {
	shortLeaderTimings(t)
	pool := seededPool(t)
	c, cancel := context.WithCancel(context.Background())
	running := make(chan struct{})
	errc := make(chan error, 1)
	go func() {
		errc <- RunAsLeader(c, pool, testLeaderKey, func(lc context.Context) error {
			close(running)
			<-lc.Done()
			return nil
		})
	}()
	<-running
	cancel()
	if err := <-errc; err != nil {
		t.Fatalf("RunAsLeader: %v", err)
	}
	raw, err := tryAdvisoryLock(context.Background(), pool, testLeaderKey)
	if err != nil || raw == nil {
		t.Fatalf("lock not released: %v", err)
	}
	_ = raw.Close(context.Background())
}
