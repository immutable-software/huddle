package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/andrewmyhre/huddle/harness/runtime"
)

const evictedPodError = "kube: harness pod failed: Evicted: Error exit 137: The node was low on resource: memory. Container harness was using 3591812Ki, request is 512Mi, has larger consumption of memory. "

// TestEvictionTexts pins the words for the parent and the child session
// (IMM-3133).
func TestEvictionTexts(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("%w: %s", runtime.ErrInfraKilled, evictedPodError)
	reason, code, why := infraEnd(err)
	if reason != SessionEndEvicted || code != NoticeEvicted {
		t.Fatalf("classified %q %q", reason, code)
	}
	if got, want := evictedParentText(reason, why), "the sub-agent's pod was evicted because its node ran out of memory (it was using 3.4 GiB against a 512 MiB request); its work is lost. Your own pod was not affected"; got != want {
		t.Errorf("parent text = %q, want %q", got, want)
	}
	if got, want := evictedNoticeText(reason, why), "The agent's pod was evicted: its node ran out of memory (it was using 3.4 GiB against a 512 MiB request). Its work is lost."; got != want {
		t.Errorf("notice text = %q, want %q", got, want)
	}
	if r, _, w := infraEnd(fmt.Errorf("kube: harness pod failed: Evicted: Error exit 137")); r != SessionEndEvicted || w != "the kubelet evicted it" {
		t.Errorf("a bare eviction = %q, %q", r, w)
	}
	pre := fmt.Errorf("%w: kube: harness pod failed: Preempted: Pod is being preempted by default/big: Error exit 137", runtime.ErrInfraKilled)
	r, c, w := infraEnd(pre)
	if r != SessionEndPreempted || c != NoticePreempted || !strings.Contains(evictedParentText(r, w), "pod was preempted") || !strings.Contains(w, "being preempted by default/big") {
		t.Errorf("preemption = %q %q %q", r, c, w)
	}
	for _, e := range []error{nil, fmt.Errorf("kube: harness pod failed: OOMKilled exit 137"), fmt.Errorf("image pull: ImagePullBackOff")} {
		if r, _, _ := infraEnd(e); r != "" {
			t.Errorf("%v classified as %q", e, r)
		}
	}
}

// TestDispatchChildEvictedOrPreempted: a child whose pod the kubelet evicted
// or the scheduler preempted answers an error naming it, and its own session
// gets a notice (IMM-3133).
func TestDispatchChildEvictedOrPreempted(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, exit, notice string
		want               []string
	}{
		{"evicted", evictedPodError, NoticeEvicted, []string{"pod was evicted because its node ran out of memory", "3.4 GiB", "512 MiB", "work is lost"}},
		{"preempted", "kube: harness pod failed: Preempted: Pod is being preempted by default/big: Error exit 137", NoticePreempted, []string{"pod was preempted", "work is lost"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newDispatchRig(t)
			parent, ps := rig.parentRun(t)
			rig.setBehavior(func(s *fakeLabSession, promptID string) {
				s.mu.Lock()
				s.exitErr = fmt.Errorf("%w: %s", runtime.ErrInfraKilled, tc.exit)
				s.mu.Unlock()
				s.end(nil)
			})
			sendDispatch(ps, "d1", "build everything")
			res := ps.waitResult(t, "d1")
			for _, w := range tc.want {
				if !strings.Contains(res.GetError(), w) {
					t.Errorf("error %q lacks %q", res.GetError(), w)
				}
			}
			waitUntil(t, "child notice", func() bool { return slices.Contains(rig.noticeCodes(t), tc.notice) })
			assertParentUntouched(t, parent)
		})
	}
}
