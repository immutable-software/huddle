// Copyright Immutable Software LLC
// SPDX-License-Identifier: AGPL-3.0-only

package kube

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/andrewmyhre/huddle/harness/runtime"
)

// TestLiveHarnessPodsListsEachLivePodWithNodeAndMemory (IMM-3676): the Admin's
// list names every unterminated harness pod that carries a session label, with
// its session, node, the memory its containers request summed, and its phase;
// a terminated pod, a pod with no session label and a pod that is not a harness
// are left out, as LiveHarnessSessions leaves them out.
func TestLiveHarnessPodsListsEachLivePodWithNodeAndMemory(t *testing.T) {
	other := "8e1f4d5f-2b3c-4d4e-9fa0-1b2c3d4e5f60"
	withMem := func(p *corev1.Pod, node string, mems ...string) *corev1.Pod {
		p.Spec.NodeName = node
		for i, m := range mems {
			p.Spec.Containers = append(p.Spec.Containers, corev1.Container{
				Name:      "c" + string(rune('a'+i)),
				Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(m)}},
			})
		}
		return p
	}
	unlabelled := harnessPod("harness-no-session", session, corev1.PodRunning, true)
	delete(unlabelled.Labels, SessionLabel)
	d, _, _ := newDriver(t,
		withMem(harnessPod("harness-running", session, corev1.PodRunning, true), "node-a", "4Gi", "512Mi"),
		withMem(harnessPod("harness-pending", other, corev1.PodPending, true), "", "1Gi"),
		harnessPod("harness-succeeded", session, corev1.PodSucceeded, true),
		harnessPod("harness-failed", other, corev1.PodFailed, true),
		harnessPod("not-a-harness", session, corev1.PodRunning, false),
		unlabelled,
	)
	pods, err := d.LiveHarnessPods(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]runtime.LivePod{}
	for _, p := range pods {
		got[p.Name] = p
	}
	want := map[string]runtime.LivePod{
		"harness-running": {Name: "harness-running", SessionID: session, Node: "node-a", MemoryRequest: 4<<30 + 512<<20, Phase: "Running"},
		"harness-pending": {Name: "harness-pending", SessionID: other, Node: "", MemoryRequest: 1 << 30, Phase: "Pending"},
	}
	for name, w := range want {
		g := got[name]
		if g.Name != w.Name || g.SessionID != w.SessionID || g.Node != w.Node || g.MemoryRequest != w.MemoryRequest || g.Phase != w.Phase {
			t.Errorf("%s = %+v, want %+v", name, g, w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("listed %d pods (%v), want exactly the two live harnesses", len(got), got)
	}
}
