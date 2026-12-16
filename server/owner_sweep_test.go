// Copyright Immutable Software LLC
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestRunOwnerSweepsRunsStepsInOrderAndSurvivesAFailure (IMM-3455): every
// tick runs the sessions' sweep, then the pod cleanup, then the prune, in
// that order; a failing step does not stop the next one or the next tick.
func TestRunOwnerSweepsRunsStepsInOrderAndSurvivesAFailure(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var seen []string
	done := make(chan struct{})
	step := func(name string, err error) func(context.Context) error {
		return func(context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, name)
			if len(seen) == 6 {
				close(done)
			}
			return err
		}
	}
	go RunOwnerSweeps(ctx, time.Millisecond, nil, step("sessions", errors.New("db blip")), step("pods", nil), step("prune", nil))
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the sweep did not tick twice")
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"sessions", "pods", "prune", "sessions", "pods", "prune"}
	for i, w := range want {
		if seen[i] != w {
			t.Fatalf("steps = %v, want the order %v", seen[:6], want)
		}
	}
}

// TestRunOwnerSweepsStopsWithItsContext: the loop returns once ctx ends.
func TestRunOwnerSweepsStopsWithItsContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { RunOwnerSweeps(ctx, time.Hour, nil); close(stopped) }()
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("RunOwnerSweeps did not stop")
	}
}

// TestReplicaPruneAsksTheStore: Prune is the store's delete of long-dead rows.
func TestReplicaPruneAsksTheStore(t *testing.T) {
	t.Parallel()
	st := newMemReplicaStore()
	r := NewReplicaRegistry(st, ReplicaIdentity{}, nil)
	if _, err := r.Prune(context.Background()); err != nil {
		t.Fatal(err)
	}
}
