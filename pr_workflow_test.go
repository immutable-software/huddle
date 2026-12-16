package huddle

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// prWorkflow is the part of .github/workflows/pr.yml the security test reads.
type prWorkflow struct {
	On          map[string]any `yaml:"on"`
	Permissions map[string]any `yaml:"permissions"`
	Concurrency struct {
		Group            string `yaml:"group"`
		CancelInProgress bool   `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Jobs map[string]struct {
		Name    string            `yaml:"name"`
		If      string            `yaml:"if"`
		Needs   any               `yaml:"needs"`
		Perms   any               `yaml:"permissions"`
		Outputs map[string]string `yaml:"outputs"`
		Steps   []struct {
			ID   string            `yaml:"id"`
			Name string            `yaml:"name"`
			If   string            `yaml:"if"`
			Uses string            `yaml:"uses"`
			Run  string            `yaml:"run"`
			With map[string]any    `yaml:"with"`
			Env  map[string]string `yaml:"env"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

const prWorkflowPath = ".github/workflows/pr.yml"

// prJobCondition is the gate every job carries: the private repo spends no
// Actions minutes until it is public, and a manual run still works.
const prJobCondition = "github.event.repository.private == false || github.event_name == 'workflow_dispatch'"

func loadPRWorkflow(t *testing.T) (prWorkflow, string) {
	t.Helper()
	data, err := os.ReadFile(prWorkflowPath)
	if err != nil {
		t.Fatalf("read %s: %v", prWorkflowPath, err)
	}
	var w prWorkflow
	if err := yaml.Unmarshal(data, &w); err != nil {
		t.Fatalf("parse %s: %v", prWorkflowPath, err)
	}
	return w, string(data)
}

// TestPRWorkflowSecurity pins the properties that make a fork pull request
// safe on GitHub Actions (IMM-2945, docs/ci-fork-prs.md): it triggers only on
// pull_request and workflow_dispatch, never pull_request_target; the token is
// read-only; no secret is referenced; every action is pinned to a full commit
// SHA; and every job is gated on the repo being public (or a manual run).
func TestPRWorkflowSecurity(t *testing.T) {
	t.Parallel()
	w, raw := loadPRWorkflow(t)

	t.Run("triggers", func(t *testing.T) {
		var got []string
		for k := range w.On {
			got = append(got, k)
		}
		slices.Sort(got)
		if want := []string{"pull_request", "workflow_dispatch"}; !slices.Equal(got, want) {
			t.Errorf("triggers = %v, want exactly %v", got, want)
		}
		if strings.Contains(raw, "pull_request_target") {
			t.Errorf("pull_request_target appears in %s; it runs fork PRs with a write token and secrets", prWorkflowPath)
		}
	})

	t.Run("read-only token", func(t *testing.T) {
		if len(w.Permissions) != 1 || w.Permissions["contents"] != "read" {
			t.Errorf("top-level permissions = %v, want exactly {contents: read}", w.Permissions)
		}
		for name, j := range w.Jobs {
			if j.Perms != nil {
				t.Errorf("job %s sets its own permissions (%v); only the top-level read-only block may", name, j.Perms)
			}
		}
	})

	t.Run("no secrets", func(t *testing.T) {
		if regexp.MustCompile(`(?i)secrets\.`).MatchString(raw) {
			t.Errorf("%s references secrets.; a fork PR must run with none", prWorkflowPath)
		}
		if regexp.MustCompile(`(?i)\bsecrets:\s*inherit`).MatchString(raw) {
			t.Errorf("%s passes secrets: inherit", prWorkflowPath)
		}
	})

	t.Run("actions pinned to a commit SHA", func(t *testing.T) {
		pin := regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[0-9a-f]{40}$`)
		n := 0
		for name, j := range w.Jobs {
			for _, s := range j.Steps {
				if s.Uses == "" {
					continue
				}
				n++
				if !pin.MatchString(s.Uses) {
					t.Errorf("job %s: uses %q is not owner/repo@<40-hex commit SHA>", name, s.Uses)
				}
			}
		}
		if n == 0 {
			t.Errorf("no uses: found; the pin check ran over nothing")
		}
		// Every pinned use also carries a version comment, so a reviewer can
		// tell what the SHA is.
		for _, line := range strings.Split(raw, "\n") {
			if strings.Contains(line, "uses:") && !regexp.MustCompile(`@[0-9a-f]{40} # v\d`).MatchString(line) {
				t.Errorf("uses line without a version comment: %q", strings.TrimSpace(line))
			}
		}
	})

	t.Run("no expressions inside run blocks", func(t *testing.T) {
		for name, j := range w.Jobs {
			for _, s := range j.Steps {
				if strings.Contains(s.Run, "${{") {
					t.Errorf("job %s: run block contains ${{ (script injection); pass it through env: instead: %q", name, s.Run)
				}
			}
		}
	})

	t.Run("checkout does not persist credentials", func(t *testing.T) {
		n := 0
		for name, j := range w.Jobs {
			for _, s := range j.Steps {
				if !strings.HasPrefix(s.Uses, "actions/checkout@") {
					continue
				}
				n++
				if v, ok := s.With["persist-credentials"].(bool); !ok || v {
					t.Errorf("job %s: actions/checkout needs persist-credentials: false, got %v", name, s.With["persist-credentials"])
				}
			}
		}
		if n != len(w.Jobs) {
			t.Errorf("%d checkout steps for %d jobs; every job must check out with persist-credentials: false", n, len(w.Jobs))
		}
	})

	t.Run("every job gated on public or dispatch", func(t *testing.T) {
		if len(w.Jobs) == 0 {
			t.Fatalf("no jobs parsed")
		}
		for name, j := range w.Jobs {
			if got := strings.TrimSpace(j.If); got != prJobCondition && !strings.HasPrefix(got, "("+prJobCondition+") && ") {
				t.Errorf("job %s: if = %q, want %q or (that) && ...", name, j.If, prJobCondition)
			}
		}
	})

	t.Run("concurrency cancels superseded runs", func(t *testing.T) {
		if !w.Concurrency.CancelInProgress || !strings.Contains(w.Concurrency.Group, "github.event.pull_request.number") {
			t.Errorf("concurrency = %+v, want cancel-in-progress keyed on the PR number", w.Concurrency)
		}
	})
}

// TestPRWorkflowJobs pins the set of Actions jobs. They are the only pull
// request checks (IMM-2984 removed the Woodpecker pull_request steps), and
// branch protection requires each by name, so a job dropped or renamed here
// would silently stop being required. The job name must equal the job id.
func TestPRWorkflowJobs(t *testing.T) {
	t.Parallel()
	w, _ := loadPRWorkflow(t)
	var got []string
	for name, j := range w.Jobs {
		got = append(got, name)
		if j.Name != name {
			t.Errorf("job %s has name %q; branch protection requires by name, keep them equal", name, j.Name)
		}
	}
	slices.Sort(got)
	lit := []string{"changes", "chart-install", "harness-claude", "lint", "sqlc-drift", "test", "test-db-1", "test-db-2", "test-race", "test-server-1", "test-server-2", "ui-check", "ui-test-1", "ui-test-2"}
	if !slices.Equal(got, lit) {
		t.Errorf("jobs = %v, want %v", got, lit)
	}
}

// TestPRWorkflowCommands pins that the Go test jobs shard the way the repo's
// scripts expect and that the Go and Node versions come from the repo. These
// jobs are the only pull request checks (IMM-2984), so the commands are
// pinned here, in pr.yml itself.
func TestPRWorkflowCommands(t *testing.T) {
	t.Parallel()
	_, raw := loadPRWorkflow(t)
	for _, c := range []string{
		"sh scripts/ci-go-shard.sh ./db 1 2 -timeout 20m -parallel 8",
		"sh scripts/ci-go-shard.sh ./db 2 2 -timeout 20m -parallel 8",
		"sh scripts/ci-go-shard.sh ./server 1 2 -timeout 20m -parallel 8",
		"sh scripts/ci-go-shard.sh ./server 2 2 -timeout 20m -parallel 8",
		"go-version-file: go.mod",
		"node-version: 22.23.4",
		"pnpm run test --shard=1/2 --maxWorkers=2",
		"pnpm run test --shard=2/2 --maxWorkers=2",
	} {
		if !strings.Contains(raw, c) {
			t.Errorf("%s no longer contains %q", prWorkflowPath, c)
		}
	}
}

// prJobGroups is the scripts/ci-changes.sh group each job runs on
// (IMM-3341).
var prJobGroups = map[string]string{
	"test-server-1":  "server",
	"test-server-2":  "server",
	"test-db-1":      "db",
	"test-db-2":      "db",
	"test-race":      "db",
	"lint":           "lint",
	"sqlc-drift":     "lint",
	"test":           "test",
	"ui-test-1":      "ui",
	"ui-test-2":      "ui",
	"ui-check":       "ui",
	"harness-claude": "harness",
	"chart-install":  "chart",
}

// TestPRWorkflowChanges pins how the jobs pass quickly on what a PR did not
// change (IMM-3341, IMM-3345): a changes job runs scripts/ci-changes.sh and
// outputs every group; every other job needs it and always starts, its first
// step (Unaffected) runs only when its group is false, and every other step,
// checkout and setup included, only when it is not. An unaffected job so
// concludes Success in seconds rather than showing as skipped, and a failed
// changes job (empty outputs) runs every step. There is no workflow-level
// paths: filter, since a required check that never starts blocks the merge.
func TestPRWorkflowChanges(t *testing.T) {
	t.Parallel()
	w, raw := loadPRWorkflow(t)
	if regexp.MustCompile(`(?m)^\s*paths(-ignore)?:`).MatchString(raw) {
		t.Errorf("%s has a paths: filter; skip jobs with the changes job instead", prWorkflowPath)
	}
	c, ok := w.Jobs["changes"]
	if !ok {
		t.Fatalf("no changes job")
	}
	if c.Needs != nil {
		t.Errorf("changes job needs %v; it must run first", c.Needs)
	}
	var run bool
	for _, s := range c.Steps {
		if s.ID == "groups" && strings.TrimSpace(s.Run) == `sh scripts/ci-changes.sh >> "$GITHUB_OUTPUT"` &&
			s.Env["CI_CHANGES_EVENT"] == "${{ github.event_name }}" {
			run = true
		}
		if strings.HasPrefix(s.Uses, "actions/checkout@") && s.With["fetch-depth"] != 2 {
			t.Errorf("changes job checks out with fetch-depth %v, want 2 (the merge commit and its base)", s.With["fetch-depth"])
		}
	}
	if !run {
		t.Errorf("changes job has no step id groups running ci-changes.sh into $GITHUB_OUTPUT with CI_CHANGES_EVENT")
	}
	groups := map[string]bool{}
	for job, g := range prJobGroups {
		groups[g] = true
		j, ok := w.Jobs[job]
		if !ok {
			t.Errorf("no job %s", job)
			continue
		}
		if j.Needs != "changes" {
			t.Errorf("job %s: needs = %v, want changes", job, j.Needs)
		}
		if want := "(" + prJobCondition + ") && !cancelled()"; strings.TrimSpace(j.If) != want {
			t.Errorf("job %s: if = %q, want %q (gate the steps on the group, not the job)", job, j.If, want)
		}
		if len(j.Steps) < 2 {
			t.Errorf("job %s has %d steps, want Unaffected and the real ones", job, len(j.Steps))
			continue
		}
		first := j.Steps[0]
		if want := "needs.changes.outputs." + g + " == 'false'"; first.Name != "Unaffected" || strings.TrimSpace(first.If) != want || first.Uses != "" {
			t.Errorf("job %s: first step = %q if %q, want a run step Unaffected if %q", job, first.Name, first.If, want)
		}
		for i, s := range j.Steps[1:] {
			if want := "needs.changes.outputs." + g + " != 'false'"; strings.TrimSpace(s.If) != want {
				t.Errorf("job %s step %d (%s%s): if = %q, want %q", job, i+1, s.Name, s.Uses, s.If, want)
			}
		}
	}
	for name := range w.Jobs {
		if _, ok := prJobGroups[name]; !ok && name != "changes" {
			t.Errorf("job %s has no group in prJobGroups", name)
		}
	}
	if len(c.Outputs) != len(groups) {
		t.Errorf("changes job outputs %v, want one per group %v", c.Outputs, groups)
	}
	for g := range groups {
		if want := "${{ steps.groups.outputs." + g + " }}"; c.Outputs[g] != want {
			t.Errorf("changes output %s = %q, want %q", g, c.Outputs[g], want)
		}
	}
}
