package huddle_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ciPassRepo is a scratch git repository for the pass-record tests (IMM-3365):
// a history of commits that touch different groups, and a pass directory.
type ciPassRepo struct {
	t        *testing.T
	dir      string
	passDir  string
	unchange string // abs path of scripts/ci-unchanged.sh
	pass     string // abs path of scripts/ci-pass.sh
	n        int
}

func newCIPassRepo(t *testing.T) *ciPassRepo {
	t.Helper()
	abs := func(p string) string {
		a, err := filepath.Abs(p)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	r := &ciPassRepo{
		t:        t,
		dir:      t.TempDir(),
		passDir:  t.TempDir(),
		unchange: abs("scripts/ci-unchanged.sh"),
		pass:     abs("scripts/ci-pass.sh"),
	}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r *ciPassRepo) git(args ...string) string {
	r.t.Helper()
	return gitIn(r.t, r.dir, args...)
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit adds a commit that touches path and returns its sha.
func (r *ciPassRepo) commit(path string) string {
	r.t.Helper()
	r.n++
	f := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(fmt.Sprintf("%s %d\n", path, r.n)), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", fmt.Sprintf("%s %d", path, r.n))
	return r.git("rev-parse", "HEAD")
}

func (r *ciPassRepo) recordFile(step string) string {
	return filepath.Join(r.passDir, "owner_name", step)
}

func (r *ciPassRepo) writeRecord(step, sha string) {
	r.t.Helper()
	f := r.recordFile(step)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(sha+"\n"), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// record returns the sha stored for step, or "" when there is no record.
func (r *ciPassRepo) record(step string) string {
	b, err := os.ReadFile(r.recordFile(step))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// run runs a script in dir with a clean CI_* environment plus extra, and
// returns its exit code and combined output.
func (r *ciPassRepo) run(dir string, extra []string, script string, args ...string) (int, string) {
	r.t.Helper()
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "CI_") {
			env = append(env, e)
		}
	}
	env = append(env,
		"CI_PASS_DIR="+r.passDir,
		"CI_REPO=owner/name",
		"CI_STEP_NAME=test-ui",
		"CI_CHANGES_EVENT=",
	)
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(env, extra...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			r.t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return ee.ExitCode(), string(out)
	}
	return 0, string(out)
}

func pushMain(head string, more ...string) []string {
	return append([]string{"CI_PIPELINE_EVENT=push", "CI_COMMIT_BRANCH=main", "CI_COMMIT_SHA=" + head}, more...)
}

// TestCIUnchangedPassRecord pins IMM-3365: ci-unchanged.sh takes its base from
// the step's pass record when it is an ancestor of this commit, falls back to
// the previous successful push otherwise, advances the record on an early exit
// and leaves it alone when the step must run.
func TestCIUnchangedPassRecord(t *testing.T) {
	t.Parallel()
	// History: a (ui) <- docs <- b (ui) <- docs2 <- docs3.
	setup := func(t *testing.T) (r *ciPassRepo, a, docs, b, docs2, docs3 string) {
		r = newCIPassRepo(t)
		a = r.commit("ui/src/a.ts")
		docs = r.commit("docs/one.md")
		b = r.commit("ui/src/b.ts")
		docs2 = r.commit("docs/two.md")
		docs3 = r.commit("docs/three.md")
		return
	}

	t.Run("no record and no successful previous push runs", func(t *testing.T) {
		r, _, _, _, _, docs3 := setup(t)
		code, out := r.run(r.dir, pushMain(docs3, "CI_PREV_PIPELINE_EVENT=push", "CI_PREV_PIPELINE_STATUS=running"), r.unchange, "ui")
		if code != 1 {
			t.Fatalf("exit %d, want 1\n%s", code, out)
		}
		if r.record("test-ui") != "" {
			t.Errorf("record written on a run")
		}
	})

	t.Run("no record falls back to the previous successful push", func(t *testing.T) {
		r, _, _, _, docs2, docs3 := setup(t)
		code, out := r.run(r.dir, pushMain(docs3, "CI_PREV_PIPELINE_EVENT=push", "CI_PREV_PIPELINE_STATUS=success", "CI_PREV_COMMIT_SHA="+docs2), r.unchange, "ui")
		if code != 0 {
			t.Fatalf("exit %d, want 0\n%s", code, out)
		}
		if !strings.Contains(out, "previous pipeline was a successful push at "+docs2) {
			t.Errorf("log does not say the base was the previous pipeline:\n%s", out)
		}
		if got := r.record("test-ui"); got != docs3 {
			t.Errorf("record = %q, want advanced to %s", got, docs3)
		}
	})

	t.Run("record not an ancestor", func(t *testing.T) {
		r, _, _, _, _, docs3 := setup(t)
		// A commit on another branch that is not an ancestor of main.
		r.git("checkout", "-q", "-b", "side", "HEAD~3")
		side := r.commit("ui/src/side.ts")
		r.git("checkout", "-q", "main")
		r.writeRecord("test-ui", side)
		code, out := r.run(r.dir, pushMain(docs3), r.unchange, "ui")
		if code != 1 {
			t.Fatalf("exit %d, want 1 (no fallback available)\n%s", code, out)
		}
		if !strings.Contains(out, "not an ancestor") {
			t.Errorf("log does not say the record is not an ancestor:\n%s", out)
		}
		if got := r.record("test-ui"); got != side {
			t.Errorf("record = %q, want unchanged %s", got, side)
		}
		// With a successful previous push it falls back to that.
		code, out = r.run(r.dir, pushMain(docs3, "CI_PREV_PIPELINE_EVENT=push", "CI_PREV_PIPELINE_STATUS=success", "CI_PREV_COMMIT_SHA=HEAD~1"), r.unchange, "ui")
		if code != 0 || !strings.Contains(out, "no usable pass record") {
			t.Errorf("exit %d, want fallback early exit\n%s", code, out)
		}
	})

	t.Run("record valid and group unchanged", func(t *testing.T) {
		r, _, _, b, _, docs3 := setup(t)
		r.writeRecord("test-ui", b)
		// The previous pipeline is still running: only the record helps.
		code, out := r.run(r.dir, pushMain(docs3, "CI_PREV_PIPELINE_EVENT=push", "CI_PREV_PIPELINE_STATUS=running"), r.unchange, "ui")
		if code != 0 {
			t.Fatalf("exit %d, want 0\n%s", code, out)
		}
		if !strings.Contains(out, "this step last passed on "+b) {
			t.Errorf("log does not name the record as the base:\n%s", out)
		}
		if got := r.record("test-ui"); got != docs3 {
			t.Errorf("record = %q, want advanced to %s", got, docs3)
		}
		// Another step's record is untouched.
		if got := r.record("ui-check"); got != "" {
			t.Errorf("other step's record = %q, want none", got)
		}
	})

	t.Run("record valid and group changed", func(t *testing.T) {
		r, a, _, _, _, docs3 := setup(t)
		r.writeRecord("test-ui", a)
		code, out := r.run(r.dir, pushMain(docs3, "CI_PREV_PIPELINE_EVENT=push", "CI_PREV_PIPELINE_STATUS=success", "CI_PREV_COMMIT_SHA=HEAD~1"), r.unchange, "ui")
		if code != 1 {
			t.Fatalf("exit %d, want 1: ui/src/b.ts changed after the record\n%s", code, out)
		}
		if !strings.Contains(out, "this step last passed on "+a) {
			t.Errorf("log does not name the record as the base:\n%s", out)
		}
		if got := r.record("test-ui"); got != a {
			t.Errorf("record = %q, want unchanged %s", got, a)
		}
	})

	t.Run("early exit off main does not advance the record", func(t *testing.T) {
		r, _, _, b, _, docs3 := setup(t)
		r.writeRecord("test-ui", b)
		code, out := r.run(r.dir, []string{"CI_PIPELINE_EVENT=pull_request", "CI_COMMIT_BRANCH=feature", "CI_COMMIT_SHA=" + docs3}, r.unchange, "ui")
		if code != 0 {
			t.Fatalf("exit %d, want 0\n%s", code, out)
		}
		if got := r.record("test-ui"); got != b {
			t.Errorf("record = %q, want unchanged %s", got, b)
		}
	})

	t.Run("shallow clone missing the recorded commit falls back", func(t *testing.T) {
		r, _, _, b, docs2, docs3 := setup(t)
		r.writeRecord("test-ui", b)
		clone := filepath.Join(t.TempDir(), "clone")
		gitIn(t, filepath.Dir(clone), "clone", "-q", "--depth=1", "file://"+r.dir, clone)
		// Upstream is gone: deepening fails, and the commit stays missing.
		gitIn(t, clone, "remote", "set-url", "origin", "file:///nonexistent")
		if gitIn(t, clone, "rev-parse", "--is-shallow-repository") != "true" {
			t.Fatal("clone is not shallow")
		}
		code, out := r.run(clone, pushMain(docs3, "CI_PREV_PIPELINE_EVENT=push", "CI_PREV_PIPELINE_STATUS=success", "CI_PREV_COMMIT_SHA="+docs2), r.unchange, "ui")
		// docs2 is also missing from the depth-1 clone, so the diff cannot
		// be listed and the step runs; what matters is that the record is not
		// trusted and nothing crashes.
		if code != 1 {
			t.Fatalf("exit %d, want 1\n%s", code, out)
		}
		if !strings.Contains(out, "is not in this clone") {
			t.Errorf("log does not say the record is missing:\n%s", out)
		}
		if got := r.record("test-ui"); got != b {
			t.Errorf("record = %q, want unchanged %s", got, b)
		}
	})

	t.Run("shallow clone deepens to find the recorded commit", func(t *testing.T) {
		r, _, _, b, _, docs3 := setup(t)
		r.writeRecord("test-ui", b)
		clone := filepath.Join(t.TempDir(), "clone")
		gitIn(t, filepath.Dir(clone), "clone", "-q", "--depth=1", "file://"+r.dir, clone)
		code, out := r.run(clone, pushMain(docs3), r.unchange, "ui")
		if code != 0 {
			t.Fatalf("exit %d, want 0 after deepening\n%s", code, out)
		}
		if !strings.Contains(out, "this step last passed on "+b) {
			t.Errorf("log does not name the record as the base:\n%s", out)
		}
	})
}

// TestCIPassScript pins scripts/ci-pass.sh (IMM-3365): it records
// CI_COMMIT_SHA for the step on a push to main only, atomically, and never
// fails.
func TestCIPassScript(t *testing.T) {
	t.Parallel()
	r := newCIPassRepo(t)
	sha := r.commit("ui/src/a.ts")
	other := r.commit("ui/src/b.ts")

	t.Run("push to main records", func(t *testing.T) {
		code, out := r.run(r.dir, pushMain(sha), r.pass)
		if code != 0 || r.record("test-ui") != sha {
			t.Fatalf("exit %d, record %q, want %s\n%s", code, r.record("test-ui"), sha, out)
		}
		code, out = r.run(r.dir, pushMain(other), r.pass)
		if code != 0 || r.record("test-ui") != other {
			t.Fatalf("exit %d, record %q, want overwritten with %s\n%s", code, r.record("test-ui"), other, out)
		}
		entries, _ := os.ReadDir(filepath.Dir(r.recordFile("test-ui")))
		if len(entries) != 1 {
			t.Errorf("record dir holds %d entries, want only the record (no temp file left)", len(entries))
		}
	})

	for _, c := range []struct {
		name string
		env  []string
	}{
		{"pull request", []string{"CI_PIPELINE_EVENT=pull_request", "CI_COMMIT_BRANCH=main", "CI_COMMIT_SHA=" + sha}},
		{"manual", []string{"CI_PIPELINE_EVENT=manual", "CI_COMMIT_BRANCH=main", "CI_COMMIT_SHA=" + sha}},
		{"push to another branch", []string{"CI_PIPELINE_EVENT=push", "CI_COMMIT_BRANCH=feature", "CI_COMMIT_SHA=" + sha}},
		{"no event", []string{"CI_COMMIT_SHA=" + sha}},
		{"bad sha", []string{"CI_PIPELINE_EVENT=push", "CI_COMMIT_BRANCH=main", "CI_COMMIT_SHA=../x"}},
	} {
		t.Run(c.name+" writes nothing", func(t *testing.T) {
			fresh := newCIPassRepo(t)
			code, out := fresh.run(fresh.dir, c.env, fresh.pass)
			if code != 0 {
				t.Fatalf("exit %d, want 0 (never fails)\n%s", code, out)
			}
			entries, _ := os.ReadDir(fresh.passDir)
			if len(entries) != 0 {
				t.Errorf("wrote %v, want nothing", entries)
			}
		})
	}

	t.Run("unwritable dir does not fail", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(blocker, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		code, out := r.run(r.dir, pushMain(sha, "CI_PASS_DIR="+blocker), r.pass)
		if code != 0 {
			t.Fatalf("exit %d, want 0\n%s", code, out)
		}
	})
}

// TestCIUnchangedDeepensShallowClone pins IMM-3472: with a shallow clone
// (Woodpecker clones at depth 50) whose pass record is older than the depth,
// ci-unchanged.sh deepens by CI_DEEPEN_STEP until it finds the record, and
// runs the step (exit 1, record untouched) when the commit cannot be found.
func TestCIUnchangedDeepensShallowClone(t *testing.T) {
	t.Parallel()
	origin := newCIPassRepo(t)
	first := origin.commit("ui/src/a.ts")
	for i := 0; i < 6; i++ {
		origin.commit(fmt.Sprintf("docs/%d.md", i))
	}
	head := origin.commit("docs/last.md")

	shallow := func(t *testing.T) *ciPassRepo {
		c := newCIPassRepo(t)
		c.dir = t.TempDir()
		gitIn(t, c.dir, "clone", "-q", "--depth=2", "file://"+origin.dir, ".")
		if got := gitIn(t, c.dir, "rev-parse", "--is-shallow-repository"); got != "true" {
			t.Fatalf("clone is not shallow: %s", got)
		}
		if exec.Command("git", "-C", c.dir, "cat-file", "-e", first+"^{commit}").Run() == nil {
			t.Fatalf("setup: the record commit is already in the shallow clone")
		}
		return c
	}

	t.Run("deepens until the record is found", func(t *testing.T) {
		t.Parallel()
		c := shallow(t)
		c.writeRecord("test-ui", first)
		// Deepening by 2 a few times reaches the first commit (7 back).
		code, out := c.run(c.dir, pushMain(head, "CI_DEEPEN_STEP=2", "CI_DEEPEN_MAX=5"), c.unchange, "ui")
		if code != 0 {
			t.Fatalf("exit %d, want 0 (ui inputs unchanged since the record)\n%s", code, out)
		}
		if !strings.Contains(out, "this step last passed on "+first) {
			t.Errorf("log does not say the base was the pass record:\n%s", out)
		}
	})

	// IMM-3475: the record commit is in the clone (a depth-1 fetch of it) but
	// its link to HEAD lies beyond the depth, so the first ancestor test says
	// no; deepening must settle it before the record is dropped.
	t.Run("record present but linked beyond the depth is an ancestor after deepening", func(t *testing.T) {
		t.Parallel()
		c := shallow(t)
		gitIn(t, c.dir, "fetch", "-q", "--depth=1", "origin", first)
		if exec.Command("git", "-C", c.dir, "cat-file", "-e", first+"^{commit}").Run() != nil {
			t.Fatal("setup: the record commit is not in the clone")
		}
		if exec.Command("git", "-C", c.dir, "merge-base", "--is-ancestor", first, head).Run() == nil {
			t.Fatal("setup: the record is already seen as an ancestor")
		}
		c.writeRecord("test-ui", first)
		code, out := c.run(c.dir, pushMain(head, "CI_DEEPEN_STEP=2", "CI_DEEPEN_MAX=5"), c.unchange, "ui")
		if code != 0 || strings.Contains(out, "not an ancestor") {
			t.Fatalf("exit %d, want 0 with the record kept\n%s", code, out)
		}
		if !strings.Contains(out, "this step last passed on "+first) {
			t.Errorf("log does not say the base was the pass record:\n%s", out)
		}
	})

	t.Run("record that is truly not an ancestor runs the step", func(t *testing.T) {
		t.Parallel()
		c := shallow(t)
		// A commit on a side branch off first, made without touching HEAD.
		side := gitIn(t, origin.dir, "commit-tree", first+"^{tree}", "-p", first, "-m", "side")
		gitIn(t, origin.dir, "update-ref", "refs/heads/side", side)
		gitIn(t, c.dir, "fetch", "-q", "--depth=1", "origin", side)
		c.writeRecord("test-ui", side)
		code, out := c.run(c.dir, pushMain(head, "CI_DEEPEN_STEP=2", "CI_DEEPEN_MAX=5"), c.unchange, "ui")
		if code != 1 || !strings.Contains(out, "not an ancestor") {
			t.Fatalf("exit %d, want 1 with the record dropped\n%s", code, out)
		}
	})

	t.Run("record that cannot be found runs the step", func(t *testing.T) {
		t.Parallel()
		c := shallow(t)
		c.writeRecord("test-ui", strings.Repeat("a", 40))
		code, out := c.run(c.dir, pushMain(head, "CI_DEEPEN_STEP=2", "CI_DEEPEN_MAX=2"), c.unchange, "ui")
		if code != 1 || !strings.Contains(out, "is not in this clone") {
			t.Fatalf("exit %d, want 1 with the record given up on\n%s", code, out)
		}
	})

	t.Run("previous pipeline commit beyond the depth is fetched", func(t *testing.T) {
		t.Parallel()
		c := shallow(t)
		code, out := c.run(c.dir, pushMain(head, "CI_DEEPEN_STEP=2", "CI_DEEPEN_MAX=5", "CI_PREV_PIPELINE_EVENT=push", "CI_PREV_PIPELINE_STATUS=success", "CI_PREV_COMMIT_SHA="+first), c.unchange, "ui")
		if code != 0 {
			t.Fatalf("exit %d, want 0 (no ui change after the base)\n%s", code, out)
		}
		if strings.Contains(out, "not in this clone") {
			t.Errorf("previous commit was not fetched:\n%s", out)
		}
	})
}
