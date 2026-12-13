package server

import (
	"fmt"
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/andrewmyhre/huddle/harness/runtime"
)

// The end reasons of a harness the cluster took away in a way that is not
// resumable (IMM-3133): a single-reply sub-agent, or a pod lost before its
// harness said Hello. A resumable session keeps SessionEndInfraKilled.
const (
	// SessionEndEvicted: the kubelet evicted the harness's pod (node
	// pressure, usually memory). The summary's errors say why.
	SessionEndEvicted = "evicted"
	// SessionEndPreempted: the scheduler preempted the harness's pod for a
	// higher-priority one.
	SessionEndPreempted = "preempted"
)

// NoticeEvicted and NoticePreempted are the notices of a session whose pod the
// kubelet evicted or the scheduler preempted; NoticeSubagentEnded is the
// notice of a dispatched child that ended abnormally for another reason.
const (
	NoticeEvicted       = "evicted"
	NoticePreempted     = "preempted"
	NoticeSubagentEnded = "subagent_ended"
)

var (
	evictedResourceRe = regexp.MustCompile(`low on resource: ([A-Za-z0-9_-]+)`)
	evictedUsingRe    = regexp.MustCompile(`was using (\S+?),? request is (\S+?)\.?(?:,|$|\s)`)
)

// quantityText is a Kubernetes quantity as people say it ("3.4 GiB",
// "512 MiB"); the input itself when it does not parse.
func quantityText(q string) string {
	v, err := resource.ParseQuantity(q)
	if err != nil {
		return q
	}
	b := float64(v.Value())
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GiB", b/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0f MiB", b/(1<<20))
	}
	return q
}

// evictionWhy is the cause of an eviction as a clause: "its node ran out of
// memory (it was using 3.4 GiB against a 512 MiB request)", read from the
// kubelet's message in the driver's error, or "the kubelet evicted it" when
// the message names nothing.
func evictionWhy(err error) string {
	s := err.Error()
	m := evictedResourceRe.FindStringSubmatch(s)
	if m == nil {
		return "the kubelet evicted it"
	}
	what := "its node ran out of " + m[1]
	if u := evictedUsingRe.FindStringSubmatch(s); u != nil {
		what += fmt.Sprintf(" (it was using %s against a %s request)", quantityText(u[1]), quantityText(u[2]))
	}
	return what
}

// preemptionWhy is the cause of a preemption as a clause.
func preemptionWhy(err error) string {
	s := err.Error()
	if i := strings.Index(s, "pod failed: Preempted"); i >= 0 {
		if d := strings.TrimSpace(strings.TrimPrefix(s[i:], "pod failed: Preempted")); strings.HasPrefix(d, ":") {
			return "the scheduler preempted it (" + strings.TrimSpace(strings.TrimPrefix(d, ":")) + ")"
		}
	}
	return "the scheduler preempted it for a higher-priority pod"
}

// infraEnd classifies a harness exit that is an eviction or a preemption:
// the end reason, the notice code and the clause saying why, or "" when it
// is neither.
func infraEnd(err error) (reason, code, why string) {
	switch {
	case runtime.IsEvicted(err):
		return SessionEndEvicted, NoticeEvicted, evictionWhy(err)
	case runtime.IsPreempted(err):
		return SessionEndPreempted, NoticePreempted, preemptionWhy(err)
	}
	return "", "", ""
}

// evictedParentText is the dispatch error for a child whose pod was evicted
// or preempted.
func evictedParentText(reason, why string) string {
	verb := "evicted"
	if reason == SessionEndPreempted {
		verb = "preempted"
	}
	if strings.HasPrefix(why, "its node ran out") {
		return fmt.Sprintf("the sub-agent's pod was %s because %s; its work is lost. Your own pod was not affected", verb, why)
	}
	return fmt.Sprintf("the sub-agent's pod was %s (%s); its work is lost. Your own pod was not affected", verb, why)
}

// evictedNoticeText is the notice on the session whose pod was evicted or
// preempted and cannot be resumed.
func evictedNoticeText(reason, why string) string {
	verb := "evicted"
	if reason == SessionEndPreempted {
		verb = "preempted"
	}
	return fmt.Sprintf("The agent's pod was %s: %s. Its work is lost.", verb, why)
}
