#!/bin/sh
# ci-unchanged.sh says whether a Woodpecker check step on a push to main may
# succeed early (IMM-3345): it exits 0 when no file the step's group reads
# changed since the commit of the previous pipeline, and 1 when the step must
# run. A step runs it right after scripts/ci-cache-guard.sh as
#
#   if sh scripts/ci-unchanged.sh <group>; then exit 0; fi
#
# and `exit 0` ends the step's script with success. The groups and what
# selects each are scripts/ci-changes.sh's, the same ones the pull request
# jobs use. Only check steps do this: the build-*, publish and bump steps
# always run, so every main commit still builds and publishes its images and
# charts.
#
# The step runs (exit 1) unless all of these hold:
#   - the previous pipeline was a push and finished with success, so its
#     commit's checks passed (CI_PREV_PIPELINE_EVENT, CI_PREV_PIPELINE_STATUS);
#   - its commit is known (CI_PREV_COMMIT_SHA) and the diff from it to this
#     commit (CI_COMMIT_SHA) can be listed; ci-changes.sh selects every group
#     for an empty or unreachable base;
#   - ci-changes.sh says the group is false for that range.
#
# Usage: sh scripts/ci-unchanged.sh <group>
set -eu

group=${1:?usage: ci-unchanged.sh <group>}
say() { echo "ci-unchanged: $*" >&2; }

if [ "${CI_PREV_PIPELINE_EVENT:-}" != push ] || [ "${CI_PREV_PIPELINE_STATUS:-}" != success ]; then
  say "previous pipeline is '${CI_PREV_PIPELINE_EVENT:-}' '${CI_PREV_PIPELINE_STATUS:-}', not a successful push; $group runs"
  exit 1
fi
prev=${CI_PREV_COMMIT_SHA:-}
head=${CI_COMMIT_SHA:-HEAD}
dir=$(dirname "$0")
if ! out=$(CI_CHANGES_GROUPS=$group sh "$dir/ci-changes.sh" "$prev" "$head"); then
  say "ci-changes.sh failed; $group runs"
  exit 1
fi
if [ "$out" = "$group=false" ]; then
  echo "ci-unchanged: no change in ${prev}..${head} touches the $group group (scripts/ci-changes.sh); nothing to run"
  exit 0
fi
say "$group inputs changed in ${prev:-?}..${head}; $group runs"
exit 1
