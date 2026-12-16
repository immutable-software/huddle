package huddle

import (
	"regexp"
	"strings"
	"testing"
)

const cacheWarmWorkflowPath = ".github/workflows/cache-warm.yml"

// TestCacheWarmWorkflow pins IMM-3426: the Go caches are saved only from main
// (cache-warm.yml: push and workflow_dispatch, read-only token, no secrets,
// pinned actions), and the PR workflow only restores them (setup-go with
// cache: false, actions/cache/restore, never actions/cache/save).
func TestCacheWarmWorkflow(t *testing.T) {
	warm := mustRead(t, cacheWarmWorkflowPath)
	pr := mustRead(t, prWorkflowPath)

	if !regexp.MustCompile(`(?m)^on:\n  push:\n    branches: \[main\]\n  workflow_dispatch:\n`).MatchString(warm) {
		t.Errorf("%s must trigger on push to main and workflow_dispatch only", cacheWarmWorkflowPath)
	}
	if !strings.Contains(warm, "permissions:\n  contents: read\n") {
		t.Errorf("%s needs a read-only token", cacheWarmWorkflowPath)
	}
	for _, bad := range []string{"pull_request", "secrets.", "persist-credentials: true"} {
		if strings.Contains(warm, bad) {
			t.Errorf("%s contains %q", cacheWarmWorkflowPath, bad)
		}
	}
	for _, line := range strings.Split(warm, "\n") {
		if strings.Contains(line, "uses:") && !regexp.MustCompile(`@[0-9a-f]{40} # v\d`).MatchString(line) {
			t.Errorf("%s: %q is not pinned to a commit SHA", cacheWarmWorkflowPath, strings.TrimSpace(line))
		}
	}
	if !strings.Contains(warm, "actions/cache/save@") {
		t.Errorf("%s never saves the cache", cacheWarmWorkflowPath)
	}

	if strings.Contains(pr, "actions/cache/save") || strings.Contains(pr, "actions/cache@") {
		t.Errorf("%s must only restore the Go cache, never save", prWorkflowPath)
	}
	setups := strings.Count(pr, "actions/setup-go@")
	if setups == 0 {
		t.Fatalf("no setup-go in %s", prWorkflowPath)
	}
	if n := strings.Count(pr, "          cache: false\n"); n != setups {
		t.Errorf("%d setup-go steps but %d with cache: false in %s", setups, n, prWorkflowPath)
	}
	if n := strings.Count(pr, "actions/cache/restore@"); n != setups {
		t.Errorf("%d setup-go steps but %d cache restore steps in %s", setups, n, prWorkflowPath)
	}
}
