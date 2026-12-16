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
#      commit (git merge-base --is-ancestor, deepened like the lookup below
#      when the clone is shallow, IMM-3475). When the clone is shallow and the
#      commit is missing, up to four `git fetch --deepen=50` calls and then one
#      `git fetch --unshallow` try to get it, then the record is given up on.
#      Unlike the previous pipeline, a record survives pipelines that were
#      still running, aborted or failed (pushes in quick succession).
#   2. else the previous pipeline, when it was a push that finished with
#      success (CI_PREV_PIPELINE_EVENT, CI_PREV_PIPELINE_STATUS), from its
#      commit CI_PREV_COMMIT_SHA (deepened for the same way when missing; when
#      it cannot be found the step runs);
#   3. else the step runs (exit 1).
# The step also runs when the diff from that base to this commit (CI_COMMIT_SHA)
# cannot be listed (ci-changes.sh selects every group for an unreachable base)
# or ci-changes.sh says the group changed. When the step exits early on a push
# to main it advances the record to this commit (sh ci-pass.sh): the inputs
# are unchanged since a commit where the step passed, so that is still true,
# and later diffs stay small. A step that runs leaves the record alone;
# ci-pass.sh moves it only after the step passes. IMM-3472: Woodpecker clones
# shallow (depth 50, pinned in .woodpecker.yml) to shorten the clone step, so
# the deepening is how an older base is found: recent main pipelines' bases
# are 1-8 commits back, so it rarely runs. The fetch is anonymous (the clone
# plugin's credentials are not passed to later steps; the repository is
# public); when it fails the base is not found and the step runs, never skips.
#
# Usage: sh scripts/ci-unchanged.sh <group>
set -eu

group=${1:?usage: ci-unchanged.sh <group>}
say() { echo "ci-unchanged: $*" >&2; }
head=${CI_COMMIT_SHA:-HEAD}
dir=$(dirname "$0")

# have_commit says whether $1 names a commit in this clone.
have_commit() { git cat-file -e "$1^{commit}" 2>/dev/null; }

# fetch_more tries to bring a missing commit into a shallow clone: up to
# CI_DEEPEN_MAX (default 4) `git fetch --deepen=CI_DEEPEN_STEP` (default 50)
# calls, then one `--unshallow`. It gives up quietly when a fetch fails.
fetch_more() {
  [ "$(git rev-parse --is-shallow-repository 2>/dev/null)" = true ] || return 1
  step=${CI_DEEPEN_STEP:-50}
  max=${CI_DEEPEN_MAX:-4}
  n=0
  while [ "$n" -lt "$max" ]; do
    have_commit "$1" && return 0
    git fetch -q --deepen="$step" origin 2>/dev/null || break
    n=$((n + 1))
  done
  have_commit "$1" && return 0
  git fetch -q --unshallow origin 2>/dev/null || true
  have_commit "$1"
}

# is_ancestor says whether $1 is an ancestor of $head. On a shallow clone a
# "no" can only mean the history is cut short (IMM-3475), so it deepens the
# same way fetch_more does (up to CI_DEEPEN_MAX `--deepen=CI_DEEPEN_STEP`, then
# `--unshallow`) and asks again after each fetch. A failed fetch ends it with
# "no", so the step runs.
is_ancestor() {
  git merge-base --is-ancestor "$1" "$head" 2>/dev/null && return 0
  [ "$(git rev-parse --is-shallow-repository 2>/dev/null)" = true ] || return 1
  step=${CI_DEEPEN_STEP:-50}
  max=${CI_DEEPEN_MAX:-4}
  n=0
  while [ "$n" -lt "$max" ]; do
    git fetch -q --deepen="$step" origin 2>/dev/null || return 1
    git merge-base --is-ancestor "$1" "$head" 2>/dev/null && return 0
    [ "$(git rev-parse --is-shallow-repository 2>/dev/null)" = true ] || return 1
    n=$((n + 1))
  done
  git fetch -q --unshallow origin 2>/dev/null || return 1
  git merge-base --is-ancestor "$1" "$head" 2>/dev/null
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
  elif ! is_ancestor "$rec"; then
    say "pass record ${rec} is not an ancestor of ${head}, ignoring it"
  else
    base=$rec
    why="this step last passed on $rec (pass record)"
  fi
fi
if [ -z "$base" ]; then
  if [ "${CI_PREV_PIPELINE_EVENT:-}" = push ] && [ "${CI_PREV_PIPELINE_STATUS:-}" = success ]; then
    base=${CI_PREV_COMMIT_SHA:-}
    if [ -n "$base" ] && ! have_commit "$base" && ! fetch_more "$base"; then
      say "previous pipeline commit ${base} is not in this clone and could not be fetched; $group runs"
      exit 1
    fi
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
