#!/bin/sh
# ci-changes.sh decides which pull request jobs a change needs (IMM-3341).
# Every job in .github/workflows/pr.yml runs it for its own group
# (CI_CHANGES_GROUPS) after checkout, always starts, and runs its later steps
# only when its group is not false, so an unaffected job concludes Success in
# seconds (IMM-3345, IMM-3429: there is no prefix job).
# The Woodpecker check steps on a push to main ask it the same question
# through scripts/ci-unchanged.sh and exit 0 early.
#
# Usage: sh scripts/ci-changes.sh [base [head]]
#   The changed files are `git diff --name-status --no-renames base head`
#   (default HEAD^1 HEAD: on a pull_request run HEAD is the merge commit and
#   HEAD^1 is the base branch it merges into). A base given but empty (a
#   push with no previous commit) selects every group.
#
# Output: one `group=true|false` line per group, for $GITHUB_OUTPUT:
#   server   test-server-1, test-server-2
#   db       test-db-1, test-db-2, test-race
#   lint     lint, sqlc-drift
#   test     test and test-root-1..3 (every Go package except ./db and ./server,
#            the root package as three shards, IMM-3474; IMM-3430:
#            its inputs are what the tests read, so docs/ and llms.txt
#            changes skip it)
#   rest     the test job's packages other than the root one: false with
#            test true means only `go test .` is needed
#   ui       ui-test-1, ui-test-2, ui-check
#   harness  harness-claude
#   chart    chart-install
#
# Every group is true when:
#   - the event is not a pull request (workflow_dispatch, a push to main);
#   - the change touches .github/workflows/ or a scripts/ci-* file
#     (.woodpecker.yml selects only test: the root package reads it);
#   - the base is given but empty, the changed files cannot be listed (an
#     unknown or unreachable commit), or `go list` fails.
#
# The Go test groups are not a hard-coded list of directories. server, db and
# test each take the local packages in `go list -deps -test` of the packages
# the job tests (computed here, at run time), and a changed file selects the
# group when it sits directly in one of those package directories, under its
# testdata/, or is one of its embedded files. To that each adds a fixed list
# below: go.mod and go.sum, the SQL the db package loads, the services the
# tests start, and the non-Go files outside those directories that the tests
# read. TestCIChangesCoversTestReads (ci_changes_test.go) fails when a Go test
# reads a non-Go path this script would not select its job for; when it
# fails, add the path to the group's list here.
#
# Environment:
#   CI_CHANGES_EVENT     the GitHub event name; anything but pull_request
#                        selects every group (unset: pull_request, which is
#                        also what a Woodpecker push range uses)
#   CI_CHANGES_GROUPS    the groups to decide, space separated (unset: all).
#                        A Go group needs `go`; the others need only git, so
#                        the node steps can ask for ui or harness.
#   CI_CHANGES_FILES     read the changed files from this file instead of
#                        git: `<status><TAB><path>` lines as git prints them,
#                        or a bare path (status M)
#   CI_CHANGES_PER_FILE=1  print `<status><TAB><path><TAB><groups>` for each
#                        changed file instead of the outputs (for the guard
#                        test)
set -euf

ALL_GROUPS="server db lint test rest ui harness chart"
GROUPS=${CI_CHANGES_GROUPS:-$ALL_GROUPS}
for g in $GROUPS; do
  case " $ALL_GROUPS " in
    *" $g "*) ;;
    *) echo "ci-changes: unknown group $g" >&2; exit 2 ;;
  esac
done

# Fixed inputs per group, one entry per word:
#   dir/      any file under the directory
#   new:dir/  a file added or deleted under the directory (a test that lists
#             the directory's names, not its contents)
#   *.go      any Go file
#   path      that file
GO_COMMON="go.mod go.sum db/migrations/ db/query/ db/schema/ deploy/test-services/"

SERVER_FIXED="$GO_COMMON
ui/src/lib/palettes.css
ui/src/lib/palettes.generated.ts
ui/src/lib/api/role-permissions.json
ui/src/lib/sw-policy.ts
ui/vite.config.ts
docs/index.html
docs/design/theme-mockups/index.html
deploy/ui-nginx.conf
charts/huddle/templates/ingress.yaml
new:ui/src/routes/
new:ui/static/"

DB_FIXED="$GO_COMMON
ui/src/lib/api/role-permissions.json"

# IMM-3430: the test job's inputs are what its Go tests read, not whole
# trees. A docs/ file selects it only when a test reads that file (the
# published pages under docs/public/, docs/install.md, docs/roles.md), so a
# change to any other doc, or to llms.txt, skips it. charts/ and deploy/
# select it for the root package (the chart render and pipeline tests, which
# read them); the other packages read only the files REST_FIXED lists.
# TestCIChangesCoversTestReads fails when a test reads a path not listed.
REST_FIXED="$GO_COMMON
*.go
docs/roles.md
charts/huddle/templates/api.yaml
deploy/api.Dockerfile
deploy/harness-claude.Dockerfile
ui/openapi.json
ui/src/lib/api/index.ts"

TEST_FIXED="$REST_FIXED
charts/
deploy/
ci/
tools/
docs/public/
docs/install.md
.dockerignore
.woodpecker.yml
scripts/publish-charts.sh
ui/src/lib/api/openapi.d.ts"

LINT_FIXED="*.go go.mod go.sum db/ sqlc.yaml proto/"

# The ui jobs copy ui, proto and agentdocs into their work directory.
UI_FIXED="ui/ proto/ agentdocs/ docs/design/theme-mockups/index.html"

# harnesses/claude tests read fixtures from the Go side of the repo.
HARNESS_FIXED="harnesses/claude/ proto/
harness/hub/testdata/
harness/runtime/testdata/
server/testdata/
docs/harness-sdks/"

CHART_FIXED="charts/ deploy/ scripts/ci-kind-install.sh"

say() { echo "ci-changes: $*" >&2; }

emit_all() {
  say "$1; every group runs"
  for g in $GROUPS; do echo "$g=true"; done
  exit 0
}

# runs_all succeeds for a path whose change runs every job.
runs_all() {
  case $1 in
    .github/workflows/* | scripts/ci-*) return 0 ;;
  esac
  return 1
}

if [ "${CI_CHANGES_EVENT:-pull_request}" != pull_request ]; then
  emit_all "event ${CI_CHANGES_EVENT}"
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tab=$(printf '\t')

if [ -n "${CI_CHANGES_FILES:-}" ]; then
  cp "$CI_CHANGES_FILES" "$work/raw"
else
  if [ $# -ge 1 ] && [ -z "$1" ]; then
    emit_all "no base commit"
  fi
  base=${1:-HEAD^1}
  head=${2:-HEAD}
  # safe.directory: a CI workspace cloned by another user is still ours.
  if ! git -c safe.directory='*' diff --name-status --no-renames "$base" "$head" >"$work/raw" 2>"$work/err"; then
    cat "$work/err" >&2
    emit_all "cannot diff $base..$head"
  fi
fi
# Normalise to `<status><TAB><path>`.
while IFS= read -r l; do
  case $l in
    "") ;;
    *"$tab"*) printf '%s\t%s\n' "${l%%"$tab"*}" "${l#*"$tab"}" ;;
    *) printf 'M\t%s\n' "$l" ;;
  esac
done <"$work/raw" >"$work/changed"
say "$(grep -c . "$work/changed" || true) changed files"

if [ -z "${CI_CHANGES_PER_FILE:-}" ]; then
  while IFS="$tab" read -r s f; do
    if runs_all "$f"; then emit_all "$f changed"; fi
  done <"$work/changed"
fi

# golist <out> <packages...> writes the local package directories of the
# packages and their test dependencies (`dir:<path>`) and their embedded
# files (exact paths), relative to the module root.
wants() { case " $GROUPS " in *" $1 "*) return 0 ;; esac; return 1; }

golist() {
  out=$1
  shift
  tmpl='{{if .Module}}{{if .Module.Main}}{{.Dir}}{{"\n"}}{{$d := .Dir}}{{range .EmbedFiles}}E{{$d}}/{{.}}{{"\n"}}{{end}}{{range .TestEmbedFiles}}E{{$d}}/{{.}}{{"\n"}}{{end}}{{range .XTestEmbedFiles}}E{{$d}}/{{.}}{{"\n"}}{{end}}{{end}}{{end}}'
  if ! go list -deps -test -f "$tmpl" "$@" >"$work/golist" 2>"$work/err"; then
    cat "$work/err" >&2
    emit_all "go list $* failed"
  fi
  sort -u "$work/golist" | while IFS= read -r l; do
    case $l in
      "") ;;
      E"$root"/*) echo "${l#E"$root"/}" ;;
      "$root") echo "dir:." ;;
      "$root"/*) echo "dir:${l#"$root"/}" ;;
    esac
  done >"$out"
}

if wants server || wants db || wants test || wants rest; then
  root=$(go list -m -f '{{.Dir}}' 2>/dev/null) || emit_all "go list -m failed"
fi
if wants server; then golist "$work/server.deps" ./server; fi
if wants db; then golist "$work/db.deps" ./db; fi
if wants test || wants rest; then
  modpath=$(go list -m 2>/dev/null) || emit_all "go list -m failed"
  pkgs=$(go list ./... | grep -v -e '/db$' -e '/server$') || emit_all "go list ./... failed"
  if wants test; then
    # shellcheck disable=SC2086 # one argument per package
    golist "$work/test.deps" $pkgs
  fi
  if wants rest; then
    # Every package but the root one: `go list` names it as the module path.
    others=$(printf '%s\n' $pkgs | grep -v -x -F "$modpath") || others=
    if [ -n "$others" ]; then
      # shellcheck disable=SC2086 # one argument per package
      golist "$work/rest.deps" $others
    fi
  fi
fi

touch "$work/server.deps" "$work/db.deps" "$work/test.deps" "$work/rest.deps"
{ printf '%s\n' $SERVER_FIXED; cat "$work/server.deps"; } >"$work/server"
{ printf '%s\n' $DB_FIXED; cat "$work/db.deps"; } >"$work/db"
{ printf '%s\n' $TEST_FIXED; cat "$work/test.deps"; } >"$work/test"
{ printf '%s\n' $REST_FIXED; cat "$work/rest.deps"; } >"$work/rest"
printf '%s\n' $LINT_FIXED >"$work/lint"
printf '%s\n' $UI_FIXED >"$work/ui"
printf '%s\n' $HARNESS_FIXED >"$work/harness"
printf '%s\n' $CHART_FIXED >"$work/chart"

# hit <status> <path> <list> succeeds when the change matches an entry.
hit() {
  s=$1
  f=$2
  runs_all "$f" && return 0
  case $f in
    */*) d=${f%/*} ;;
    *) d=. ;;
  esac
  while IFS= read -r e; do
    case $e in
      "*.go")
        case $f in *.go) return 0 ;; esac ;;
      dir:*)
        p=${e#dir:}
        # The module root holds many files no test reads (llms.txt, the
        # README, the CI config); there only Go files, testdata/ and the
        # embedded and fixed paths count.
        if [ "$p" != . ]; then [ "$d" = "$p" ] && return 0; fi
        if [ "$p" = . ]; then
          case $f in testdata/*) return 0 ;; esac
        else
          case $f in "$p"/testdata/*) return 0 ;; esac
        fi ;;
      new:*)
        case $s in
          A* | D*) case $f in "${e#new:}"*) return 0 ;; esac ;;
        esac ;;
      */)
        case $f in "$e"*) return 0 ;; esac ;;
      *)
        [ "$f" = "$e" ] && return 0 ;;
    esac
  done <"$3"
  return 1
}

if [ -n "${CI_CHANGES_PER_FILE:-}" ]; then
  while IFS="$tab" read -r s f; do
    line="$s$tab$f$tab"
    for g in $GROUPS; do
      if hit "$s" "$f" "$work/$g"; then line="$line $g"; fi
    done
    echo "$line"
  done <"$work/changed"
  exit 0
fi

for g in $GROUPS; do
  v=false
  while IFS="$tab" read -r s f; do
    if hit "$s" "$f" "$work/$g"; then
      v=true
      say "$g: $s $f"
      break
    fi
  done <"$work/changed"
  echo "$g=$v"
done
