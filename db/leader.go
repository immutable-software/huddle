package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Leader election timings. They are variables so tests can shorten them.
var (
	// leaderRetryInterval is how often a standby retries the lock.
	leaderRetryInterval = 15 * time.Second
	// leaderCheckInterval is how often the leader probes its lock connection.
	leaderCheckInterval = 5 * time.Second
)

// tryAdvisoryLock takes the session-level advisory lock key on a connection
// taken out of pool. It returns a nil connection and a nil error when another
// session holds the lock. The caller closes the connection, which ends the
// session and drops the lock even if an unlock failed.
func tryAdvisoryLock(ctx context.Context, pool *pgxpool.Pool, key int64) (*pgx.Conn, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire a connection: %w", err)
	}
	raw := conn.Hijack()
	var got bool
	if err := raw.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&got); err != nil {
		_ = raw.Close(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("take advisory lock: %w", err)
	}
	if !got {
		_ = raw.Close(context.WithoutCancel(ctx))
		return nil, nil
	}
	return raw, nil
}

// RunAsLeader runs fn while this process holds the advisory lock lockKey, on
// a connection of its own, and blocks until ctx is cancelled. A standby
// retries the lock every 15 seconds. Leadership is lost when the lock
// connection drops: fn's context is then cancelled, RunAsLeader waits for fn
// to return and goes back to standby. When fn returns by itself the lock is
// released and RunAsLeader returns fn's error (nil for a clean return), so a
// caller that wants to stay leader loops inside fn. RunAsLeader returns nil
// when ctx is cancelled.
func RunAsLeader(ctx context.Context, pool *pgxpool.Pool, lockKey int64, fn func(ctx context.Context) error) error {
	for {
		raw, err := tryAdvisoryLock(ctx, pool, lockKey)
		if err != nil && ctx.Err() == nil {
			// A database error is not fatal: stay standby and retry.
			raw = nil
		}
		if raw != nil {
			lost, err := lead(ctx, raw, fn)
			if !lost {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(leaderRetryInterval):
		}
	}
}

// lead runs fn as leader and closes raw. It reports whether leadership was
// lost (the connection failed) rather than fn returning on its own.
func lead(ctx context.Context, raw *pgx.Conn, fn func(ctx context.Context) error) (lost bool, err error) {
	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- fn(lctx) }()
	t := time.NewTicker(leaderCheckInterval)
	defer t.Stop()
	defer func() { _ = raw.Close(context.WithoutCancel(ctx)) }()
	for {
		select {
		case err := <-done:
			return false, err
		case <-t.C:
			var one int
			if perr := raw.QueryRow(lctx, `SELECT 1`).Scan(&one); perr != nil && !errors.Is(perr, context.Canceled) {
				cancel()
				<-done
				return true, nil
			}
		}
	}
}

// WithAdvisoryXactLock runs fn in a transaction that holds the advisory
// lock key (pg_advisory_xact_lock, waiting for it), so work that must be
// exact across replicas (a count and the create it guards) is serialised.
// The lock is released when fn returns; fn's own error is returned wrapped,
// so errors.As and errors.Is still see it.
func WithAdvisoryXactLock(ctx context.Context, pool *pgxpool.Pool, key int64, fn func(ctx context.Context) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, key); err != nil {
		return fmt.Errorf("take advisory lock: %w", err)
	}
	if err := fn(ctx); err != nil {
		return fmt.Errorf("under advisory lock: %w", err)
	}
	return tx.Commit(ctx)
}
