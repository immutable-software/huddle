#!/bin/sh
# ci-pass.sh records that a Woodpecker check step passed in full on a commit
# (IMM-3365). It is the last command of every check step that runs
# scripts/ci-unchanged.sh, so it runs only when every earlier command passed:
#
#   - sh scripts/ci-pass.sh
#
# The record is a file holding CI_COMMIT_SHA at
#
#   $CI_PASS_DIR/<repo>/<step name>      (CI_PASS_DIR default /ci-cache/ci-pass)
#
# <repo> is CI_REPO (owner/name) with every character outside A-Za-z0-9._-
# turned into _, or CI_REPO_OWNER_CI_REPO_NAME when CI_REPO is unset; the step
# name is CI_STEP_NAME, so the shards (test-db-1, test-db-2) are tracked
# separately. scripts/ci-unchanged.sh reads the record as the base of its
# diff and advances it when it exits early.
#
# It writes only on a push event on main (CI_PIPELINE_EVENT, CI_COMMIT_BRANCH):
# a pull request, a manual run or another branch records nothing. The write is
# atomic (a temp file in the same directory, then mv), so a reader sees the
# old or the new sha and never a partial one; with parallel pipelines the last
# writer wins and both values are passes.
#
# Like scripts/ci-cache-guard.sh it never fails the step: every error is
# logged to stderr and the script exits 0.
#
# Usage: sh scripts/ci-pass.sh          record this commit
#        sh scripts/ci-pass.sh path     print the record path (used by ci-unchanged.sh)
log() { echo "ci-pass: $*" >&2; }

record_path() {
  repo=${CI_REPO:-}
  if [ -z "$repo" ] && [ -n "${CI_REPO_OWNER:-}" ] && [ -n "${CI_REPO_NAME:-}" ]; then
    repo=${CI_REPO_OWNER}_${CI_REPO_NAME}
  fi
  step=${CI_STEP_NAME:-}
  [ -n "$repo" ] && [ -n "$step" ] || return 1
  repo=$(printf '%s' "$repo" | tr -c 'A-Za-z0-9._\n-' '_')
  step=$(printf '%s' "$step" | tr -c 'A-Za-z0-9._\n-' '_')
  case "$repo$step" in .|..|"") return 1 ;; esac
  printf '%s/%s/%s\n' "${CI_PASS_DIR:-/ci-cache/ci-pass}" "$repo" "$step"
}

if [ "${1:-}" = path ]; then
  record_path
  exit 0
fi

if [ "${CI_PIPELINE_EVENT:-}" != push ] || [ "${CI_COMMIT_BRANCH:-}" != main ]; then
  log "event '${CI_PIPELINE_EVENT:-}' on '${CI_COMMIT_BRANCH:-}' is not a push to main, nothing recorded"
  exit 0
fi
sha=${CI_COMMIT_SHA:-}
case "$sha" in
  ''|*[!0-9a-f]*) log "CI_COMMIT_SHA='$sha' is not a commit sha, nothing recorded"; exit 0 ;;
esac
if ! file=$(record_path); then
  log "CI_REPO or CI_STEP_NAME is unset, nothing recorded"
  exit 0
fi
dir=$(dirname "$file")
if ! mkdir -p "$dir" 2>/dev/null; then
  log "cannot create $dir, nothing recorded"
  exit 0
fi
tmp="$dir/.$(basename "$file").$$"
if printf '%s\n' "$sha" >"$tmp" 2>/dev/null && mv -f "$tmp" "$file" 2>/dev/null; then
  log "recorded $sha in $file"
else
  rm -f "$tmp" 2>/dev/null
  log "could not write $file, nothing recorded"
fi
exit 0
