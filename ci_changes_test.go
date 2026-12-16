package huddle

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// ciChangesGroups maps each Go test group of scripts/ci-changes.sh to the
// packages its job tests (IMM-3341). "test" is every other package.
var ciChangesGroups = map[string][]string{
	"server": {"server"},
	"db":     {"db"},
}

// ciChanges runs scripts/ci-changes.sh over the given changed files with the
// extra environment and returns its stdout lines.
func ciChanges(t *testing.T, files []string, extra ...string) []string {
	t.Helper()
	list := filepath.Join(t.TempDir(), "changed")
	if err := os.WriteFile(list, []byte(strings.Join(files, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "scripts/ci-changes.sh")
	cmd.Env = append(os.Environ(), append([]string{"CI_CHANGES_FILES=" + list, "CI_CHANGES_EVENT=pull_request"}, extra...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ci-changes.sh: %v\n%s", err, stderr.String())
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

// selected returns the groups ci-changes.sh sets true for the changed files.
func selected(t *testing.T, files []string, extra ...string) []string {
	t.Helper()
	var got []string
	for _, l := range ciChanges(t, files, extra...) {
		if g, ok := strings.CutSuffix(l, "=true"); ok {
			got = append(got, g)
		}
	}
	sort.Strings(got)
	return got
}

// TestCIChangesSelection pins the groups a few kinds of change select.
func TestCIChangesSelection(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("runs go list")
	}
	all := []string{"chart", "db", "harness", "lint", "rest", "server", "test", "ui"}
	for _, c := range []struct {
		name  string
		files []string
		extra []string
		want  []string
	}{
		{"ui only", []string{"ui/src/routes/+page.svelte"}, nil, []string{"ui"}},
		{"new ui route", []string{"A\tui/src/routes/newpage/+page.svelte"}, nil, []string{"server", "ui"}},
		{"harness only", []string{"harnesses/claude/src/runner.ts"}, nil, []string{"harness"}},
		// IMM-3430: a chart change runs the root package's chart tests, and
		// the other packages only when they read the file.
		{"chart", []string{"charts/huddle/values.yaml"}, nil, []string{"chart", "test"}},
		{"chart file another package reads", []string{"charts/huddle/templates/api.yaml"}, nil, []string{"chart", "rest", "test"}},
		{"deploy", []string{"deploy/files.Dockerfile"}, nil, []string{"chart", "test"}},
		// IMM-3430: docs-only and llms.txt-only changes skip the test job.
		{"docs only", []string{"docs/ci-fork-prs.md", "llms.txt"}, nil, nil},
		{"doc a test reads", []string{"docs/install.md"}, nil, []string{"test"}},
		{"doc another package reads", []string{"docs/roles.md"}, nil, []string{"rest", "test"}},
		{"published doc", []string{"docs/public/overview.md"}, nil, []string{"test"}},
		{"rest group only", []string{"docs/roles.md"}, []string{"CI_CHANGES_GROUPS=rest"}, []string{"rest"}},
		{"server go", []string{"server/api.go"}, nil, []string{"db", "lint", "rest", "server", "test"}},
		{"server test reads a ui file", []string{"ui/vite.config.ts"}, nil, []string{"server", "ui"}},
		{"migration", []string{"db/migrations/0001_init.sql"}, nil, []string{"db", "lint", "rest", "server", "test"}},
		{"workflow", []string{".github/workflows/pr.yml"}, nil, all},
		// IMM-3430 (report item 9): the PR jobs read .woodpecker.yml only
		// through the root package's pipeline tests.
		{"woodpecker", []string{".woodpecker.yml"}, nil, []string{"test"}},
		{"ui group only", []string{"ui/src/app.css"}, []string{"CI_CHANGES_GROUPS=ui"}, []string{"ui"}},
		{"harness group only, unaffected", []string{"ui/src/app.css"}, []string{"CI_CHANGES_GROUPS=harness"}, nil},
		{"ci script", []string{"scripts/ci-go-shard.sh"}, nil, all},
		{"dispatch", []string{"ui/src/app.css"}, []string{"CI_CHANGES_EVENT=workflow_dispatch"}, all},
		{"nothing", []string{}, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := selected(t, c.files, c.extra...); !slices.Equal(got, c.want) {
				t.Errorf("selected %v, want %v", got, c.want)
			}
		})
	}
}

// readCalls are the functions whose string arguments name a path a test
// reads.
var readCalls = map[string]bool{
	"ReadFile": true, "ReadDir": true, "Open": true, "Stat": true, "Lstat": true,
	"Join": true, "Glob": true, "DirFS": true, "WalkDir": true, "Walk": true,
}

var pathLike = regexp.MustCompile(`^[A-Za-z0-9_.*@+\-/\[\]]+$`)

type testRead struct {
	pos    string // file:line of the call
	path   string // repo-relative path read
	status string // the change that matters: M (content) or A (a name)
}

// nameOnlyReads are the directory reads whose test uses only the names of
// the entries, never their contents, keyed by test file. Adding or deleting
// a file there is what changes what the test sees, so ci-changes.sh lists
// them as new:<dir>/ and the guard checks them as added files.
var nameOnlyReads = map[string][]string{
	// TestReservedSlugsCoverTopLevelRoutes lists the UI's top-level routes
	// and static directories.
	"server/reserved_slugs_test.go": {"ui/src/routes/", "ui/static/"},
}

// testReads returns the non-Go repository paths the _test.go files in dir
// read through a path call with string literal (or constant) arguments. A
// directory read counts every non-Go file under it.
func testReads(t *testing.T, root, dir string) []testRead {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", dir, err)
	}
	var reads []testRead
	for _, pkg := range pkgs {
		consts := map[string]string{}
		for _, f := range pkg.Files {
			for _, d := range f.Decls {
				gd, ok := d.(*ast.GenDecl)
				if !ok || gd.Tok != token.CONST {
					continue
				}
				for _, s := range gd.Specs {
					vs := s.(*ast.ValueSpec)
					for i, n := range vs.Names {
						if i < len(vs.Values) {
							if v, ok := strLit(vs.Values[i], nil); ok {
								consts[n.Name] = v
							}
						}
					}
				}
			}
		}
		for name, f := range pkg.Files {
			if !strings.HasSuffix(name, "_test.go") {
				continue
			}
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !readCalls[sel.Sel.Name] {
					return true
				}
				// The string arguments after the last non-string one are
				// the path below whatever root that argument holds.
				var parts []string
				for _, a := range call.Args {
					v, ok := strLit(a, consts)
					if !ok {
						parts = nil
						continue
					}
					parts = append(parts, v)
				}
				if len(parts) == 0 {
					return true
				}
				p := filepath.Join(parts...)
				if !pathLike.MatchString(p) || p == "." || p == ".." {
					return true
				}
				pos := fset.Position(call.Pos())
				rel, _ := filepath.Rel(root, pos.Filename)
				at := filepath.ToSlash(rel) + ":" + strconv.Itoa(pos.Line)
				for _, path := range resolveRead(root, dir, p) {
					status := "M"
					for _, d := range nameOnlyReads[filepath.ToSlash(rel)] {
						if strings.HasPrefix(path, d) {
							status = "A"
						}
					}
					reads = append(reads, testRead{at, path, status})
				}
				return true
			})
		}
	}
	return reads
}

// resolveRead turns a path a test names into the repo-relative non-Go files
// it covers, trying it relative to the package directory, then to the repo
// root (tests that find the root first). Paths that do not exist are not
// reads of this repo and are dropped.
func resolveRead(root, dir, p string) []string {
	for _, base := range []string{dir, root} {
		abs := filepath.Join(base, p)
		matches, _ := filepath.Glob(abs)
		if len(matches) == 0 {
			continue
		}
		var out []string
		for _, m := range matches {
			rel, err := filepath.Rel(root, m)
			if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
				continue
			}
			_ = filepath.WalkDir(m, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				if d.IsDir() {
					if n := d.Name(); n == "node_modules" || n == ".git" {
						return filepath.SkipDir
					}
					return nil
				}
				if strings.HasSuffix(path, ".go") {
					return nil
				}
				if r, err := filepath.Rel(root, path); err == nil {
					out = append(out, filepath.ToSlash(r))
				}
				return nil
			})
		}
		return out
	}
	return nil
}

func strLit(e ast.Expr, consts map[string]string) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(v.Value)
		return s, err == nil
	case *ast.Ident:
		s, ok := consts[v.Name]
		return s, ok
	}
	return "", false
}

// TestCIChangesCoversTestReads is the guard IMM-3341 asked for: every
// non-Go file a Go test reads must, when changed, select the job that runs
// that test. Otherwise a PR could change a test's input and skip the test.
// When this fails, add the path to the group's list in scripts/ci-changes.sh.
func TestCIChangesCoversTestReads(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("runs go list")
	}
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "list", "-f", "{{.Dir}}", "./...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	groupOf := map[string]string{}
	for g, dirs := range ciChangesGroups {
		for _, d := range dirs {
			groupOf[filepath.Join(root, d)] = g
		}
	}
	type need struct {
		testRead
		group string
	}
	// The rest group (IMM-3430) is every package but the root one: the test
	// job runs only `go test .` when only the root package's inputs changed.
	var rootPkg string
	if rootPkg, err = filepath.Abs("."); err != nil {
		t.Fatal(err)
	}
	// Only tracked files can change in a diff: a build output a test reads
	// (harnesses/claude/dist, built into the shared Woodpecker workspace by
	// the harness step) is not an input a PR can touch.
	lsOut, err := exec.Command("git", "ls-files", "-z").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	tracked := map[string]bool{}
	for _, f := range strings.Split(string(lsOut), "\x00") {
		tracked[f] = true
	}
	var needs []need
	changes := map[string]bool{}
	for _, dir := range strings.Fields(string(out)) {
		g := groupOf[dir]
		if g == "" {
			g = "test"
		}
		for _, r := range testReads(t, root, dir) {
			if r.status == "M" && !tracked[r.path] {
				continue
			}
			needs = append(needs, need{r, g})
			if g == "test" && dir != rootPkg {
				needs = append(needs, need{r, "rest"})
			}
			changes[r.status+"\t"+r.path] = true
		}
	}
	if len(needs) == 0 {
		t.Fatal("found no test reads; the scan ran over nothing")
	}
	var list []string
	for c := range changes {
		list = append(list, c)
	}
	sort.Strings(list)
	hits := map[string][]string{}
	for _, l := range ciChanges(t, list, "CI_CHANGES_PER_FILE=1") {
		f := strings.SplitN(l, "\t", 3)
		if len(f) == 3 {
			hits[f[0]+"\t"+f[1]] = strings.Fields(f[2])
		}
	}
	if len(hits) != len(list) {
		t.Fatalf("ci-changes.sh answered for %d of %d changes", len(hits), len(list))
	}
	reported := map[string]bool{}
	for _, n := range needs {
		if slices.Contains(hits[n.status+"\t"+n.path], n.group) {
			continue
		}
		key := n.group + " " + n.path
		if reported[key] {
			continue
		}
		reported[key] = true
		t.Errorf("%s reads %s (%s), but that change does not select group %q in scripts/ci-changes.sh", n.pos, n.path, n.status, n.group)
	}
}
