#!/bin/sh
# ci-unchanged.sh says whether a Woodpecker check step on a push to main may
# succeed early (IMM-3345): it exits 0 when no file the step's group reads
# changed since a commit where this step already passed, and 1 when the step
# must run. A step runs it right after scripts/ci-cache-guard.sh as
#
#   if sh scripts/ci-unchanged.sh <group>; then exit 0; fi
#
# and `exit 0` ends the step's script with success. The groups and what
# selects each are scripts/ci-changes.sh's, the same ones the pull request
# jobs use. Only check steps do this: the build-*, publish and bump steps
# always run, so every main commit still builds and publishes its images and
# charts.
#
# Base of the diff, in order (IMM-3365; one line says which and why):
#   1. the step's pass record: scripts/ci-pass.sh stores the commit where this
#      step (CI_STEP_NAME, so each shard separately) last passed in full, or
#      where it last exited early, under $CI_PASS_DIR (default
#      /ci-cache/ci-pass). It is used only when it is an ancestor of this
#      commit (git merge-base --is-ancestor). When the clone is shallow and the
#      commit is missing, up to three `git fetch --deepen=100` calls and one
#      `git fetch --unshallow` try to get it, then the record is given up on.
#      Unlike the previous pipeline, a record survives pipelines that were
#      still running, aborted or failed (pushes in quick succession).
#   2. else the previous pipeline, when it was a push that finished with
#      success (CI_PREV_PIPELINE_EVENT, CI_PREV_PIPELINE_STATUS), from its
#      commit CI_PREV_COMMIT_SHA;
#   3. else the step runs (exit 1).
# The step also runs when the diff from that base to this commit (CI_COMMIT_SHA)
# cannot be listed (ci-changes.sh selects every group for an unreachable base)
# or ci-changes.sh says the group changed. When the step exits early on a push
# to main it advances the record to this commit (sh ci-pass.sh): the inputs
# are unchanged since a commit where the step passed, so that is still true,
# and later diffs stay small. A step that runs leaves the record alone;
# ci-pass.sh moves it only after the step passes. Woodpecker clones with
# depth 0 (a full clone, pinned in .woodpecker.yml), so the deepening is a
# safety net only.
#
# Usage: sh scripts/ci-unchanged.sh <group>
set -eu

group=${1:?usage: ci-unchanged.sh <group>}
say() { echo "ci-unchanged: $*" >&2; }
head=${CI_COMMIT_SHA:-HEAD}
dir=$(dirname "$0")

# have_commit says whether $1 names a commit in this clone.
have_commit() { git cat-file -e "$1^{commit}" 2>/dev/null; }

# fetch_more tries to bring a missing commit into a shallow clone, a bounded
# number of times, and gives up quietly.
fetch_more() {
  [ "$(git rev-parse --is-shallow-repository 2>/dev/null)" = true ] || return 1
  n=0
  while [ "$n" -lt 3 ]; do
    have_commit "$1" && return 0
    git fetch -q --deepen=100 origin 2>/dev/null || break
    n=$((n + 1))
  done
  have_commit "$1" && return 0
  git fetch -q --unshallow origin 2>/dev/null || true
  have_commit "$1"
}

base=""
why=""
rec=""
if file=$(sh "$dir/ci-pass.sh" path 2>/dev/null) && [ -f "$file" ]; then
  rec=$(head -n 1 "$file" 2>/dev/null | tr -d ' \t\r' || true)
  case "$rec" in
    ''|*[!0-9a-f]*) say "pass record $file is malformed, ignoring it"; rec="" ;;
  esac
fi
if [ -n "$rec" ]; then
  if ! have_commit "$rec" && ! fetch_more "$rec"; then
    say "pass record ${rec} is not in this clone, ignoring it"
  elif ! git merge-base --is-ancestor "$rec" "$head" 2>/dev/null; then
    say "pass record ${rec} is not an ancestor of ${head}, ignoring it"
  else
    base=$rec
    why="this step last passed on $rec (pass record)"
  fi
fi
if [ -z "$base" ]; then
  if [ "${CI_PREV_PIPELINE_EVENT:-}" = push ] && [ "${CI_PREV_PIPELINE_STATUS:-}" = success ]; then
    base=${CI_PREV_COMMIT_SHA:-}
    why="no usable pass record; the previous pipeline was a successful push at ${base:-?}"
  else
    say "no usable pass record and the previous pipeline is '${CI_PREV_PIPELINE_EVENT:-}' '${CI_PREV_PIPELINE_STATUS:-}', not a successful push; $group runs"
    exit 1
  fi
fi

if ! out=$(CI_CHANGES_GROUPS=$group sh "$dir/ci-changes.sh" "$base" "$head"); then
  say "base ${base:-?}: $why; ci-changes.sh failed; $group runs"
  exit 1
fi
if [ "$out" = "$group=false" ]; then
  echo "ci-unchanged: base ${base}: ${why}; no change in ${base}..${head} touches the $group group (scripts/ci-changes.sh); nothing to run"
  sh "$dir/ci-pass.sh" || true
  exit 0
fi
say "base ${base:-?}: ${why}; $group inputs changed in ${base:-?}..${head}; $group runs"
exit 1
