// Copyright Immutable Software LLC
// SPDX-License-Identifier: AGPL-3.0-only

package kube

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/andrewmyhre/huddle/harness/runtime"
)

func ownerDriver(t *testing.T, cs *fake.Clientset, boot string) *Driver {
	t.Helper()
	d, err := New(Options{
		Client: cs, Namespace: ns, ImageRepo: repo, Volumes: &recProvisioner{}, Hub: hub(),
		Providers:    []Endpoint{{CIDR: "160.79.104.0/23", Port: 443}},
		PollInterval: 5 * time.Millisecond,
		OwnerBootID:  boot,
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func harnessPodNames(t *testing.T, cs *fake.Clientset) []string {
	t.Helper()
	pods, err := cs.CoreV1().Pods(ns).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range pods.Items {
		out = append(out, p.Name)
	}
	sort.Strings(out)
	return out
}

// TestPodCarriesTheOwnerBootID (IMM-3455): every launch is labelled with its
// process's boot id, and a driver with none adds no label.
func TestPodCarriesTheOwnerBootID(t *testing.T) {
	cs := fake.NewClientset()
	pod := ownerDriver(t, cs, "aaaa").Pod("launch-1", spec(), runtime.DialInfo{})
	if got := pod.Labels[OwnerLabel]; got != "aaaa" {
		t.Errorf("owner label = %q, want aaaa", got)
	}
	if _, ok := ownerDriver(t, cs, "").Pod("launch-1", spec(), runtime.DialInfo{}).Labels[OwnerLabel]; ok {
		t.Error("a driver with no owner boot id labelled its pod")
	}
}

// TestCleanupSparesLiveOwners (IMM-3455): two replicas share a namespace;
// B's Cleanup removes a dead replica's pods and legacy unlabelled ones, and
// spares A's pods and its own.
func TestCleanupSparesLiveOwners(t *testing.T) {
	cs := fake.NewClientset()
	a, b, dead := ownerDriver(t, cs, "boot-a"), ownerDriver(t, cs, "boot-b"), ownerDriver(t, cs, "boot-dead")
	legacy := ownerDriver(t, cs, "")
	ctx := context.Background()
	for _, p := range []struct {
		d  *Driver
		id string
	}{{a, "a-run"}, {b, "b-run"}, {dead, "dead-run"}, {legacy, "legacy-run"}} {
		if _, err := cs.CoreV1().Pods(ns).Create(ctx, p.d.Pod(p.id, spec(), runtime.DialInfo{}), metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	live := map[string]bool{"boot-a": true, "boot-b": true}
	asked := map[string]int{}
	alive := func(_ context.Context, id string) (bool, error) { asked[id]++; return live[id], nil }

	// A starting second replica (B) leaves A alone.
	if err := b.Cleanup(ctx, alive); err != nil {
		t.Fatal(err)
	}
	want := []string{ObjectName("a-run"), ObjectName("b-run")}
	sort.Strings(want)
	if got := harnessPodNames(t, cs); !sameSet(got, want) {
		t.Fatalf("pods after B's cleanup = %v, want %v", got, want)
	}
	// One liveness answer per owner, not per pod.
	if asked["boot-dead"] != 1 {
		t.Errorf("asked about the dead owner %d times, want 1", asked["boot-dead"])
	}

	// A dies (its heartbeat stops): the next sweep by B recovers its pod.
	live["boot-a"] = false
	if err := b.Cleanup(ctx, alive); err != nil {
		t.Fatal(err)
	}
	if got := harnessPodNames(t, cs); !sameSet(got, []string{ObjectName("b-run")}) {
		t.Errorf("pods after A died = %v, want only B's", got)
	}
}

// TestCleanupSparesAPodWhenTheLivenessCheckFails: an error is not a death
// sentence; the pod is kept, the error returned, and the next sweep retries.
func TestCleanupSparesAPodWhenTheLivenessCheckFails(t *testing.T) {
	cs := fake.NewClientset()
	a := ownerDriver(t, cs, "boot-a")
	ctx := context.Background()
	if _, err := cs.CoreV1().Pods(ns).Create(ctx, a.Pod("a-run", spec(), runtime.DialInfo{}), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("db down")
	err := a.Cleanup(ctx, func(context.Context, string) (bool, error) { return false, boom })
	if !errors.Is(err, boom) {
		t.Errorf("Cleanup = %v, want the liveness error", err)
	}
	if got := harnessPodNames(t, cs); len(got) != 1 {
		t.Errorf("pods = %v, want the pod kept", got)
	}
}
