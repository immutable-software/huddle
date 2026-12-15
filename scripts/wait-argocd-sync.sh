#!/bin/sh
# Sync the prod Argo CD Applications and wait for them (IMM-3380). Run by the
# manual `wait-prod-sync` step of .woodpecker.yml, after bump-prod-pins.
# See "Deploying prod" in docs/deploy-config.md.
#
# Usage:  sh scripts/wait-argocd-sync.sh [revision-file]
#
# For huddle-platform-prod, then huddle-prod (the api waits for the platform
# version), it asks the Argo CD REST API to refresh, then sync to the exact
# `deploy` commit bump-prod-pins pushed, and polls until the Application is
# Synced at that revision, Healthy, with no operation running. It fails on a
# sync error, a Degraded app, or WAIT_TIMEOUT, printing Argo's message and the
# unhealthy resources.
#
# API calls (Argo CD REST API, bearer token):
#   GET  /api/v1/applications/{name}?refresh=normal   refresh
#   POST /api/v1/applications/{name}/sync             {"revision": "<sha>"}, or {}
#                                                     when auto-sync refuses a revision
#   GET  /api/v1/applications/{name}                  poll
# Fields read: status.sync.status, status.sync.revision, status.health.status,
# status.operationState.phase and .message, status.resources[], status.conditions[].
#
# Skips, exit 0, with one line, when
#   - ARGOCD_PROD_SYNC_TOKEN is unset (the owner has not set it up yet), or
#   - the revision file is missing or empty (bump-prod-pins pushed nothing).
#
# Environment:
#   ARGOCD_PROD_SYNC_TOKEN   bearer token; never printed, never in an argument
#   ARGOCD_SERVER            default http://argocd-server.argocd.svc.cluster.local
#   REVISION_FILE            default .deploy-revision (or the first argument)
#   WAIT_TIMEOUT             seconds per Application, default 900 (15 minutes)
#   POLL_INTERVAL            seconds, default 5

set -eu

ARGOCD_SERVER="${ARGOCD_SERVER:-http://argocd-server.argocd.svc.cluster.local}"
ARGOCD_SERVER="${ARGOCD_SERVER%/}"
REVISION_FILE="${1:-${REVISION_FILE:-.deploy-revision}}"
WAIT_TIMEOUT="${WAIT_TIMEOUT:-900}"
POLL_INTERVAL="${POLL_INTERVAL:-5}"
APPS="huddle-platform-prod huddle-prod"

say() { echo "wait-prod-sync: $*"; }
die() { echo "wait-prod-sync: $*" >&2; exit 1; }

if [ -z "${ARGOCD_PROD_SYNC_TOKEN:-}" ]; then
  say "skipped: argocd_prod_sync_token is not set, so Argo CD was not synced (docs/deploy-config.md, Deploying prod)"
  exit 0
fi
# Woodpecker refuses to compile a pipeline that names a missing secret, so the
# secret must exist; the value "disabled" turns this step off without a code change.
if [ "$ARGOCD_PROD_SYNC_TOKEN" = disabled ]; then
  say "skipped: argocd_prod_sync_token is \"disabled\", so Argo CD was not synced (docs/deploy-config.md, Deploying prod)"
  exit 0
fi
if [ ! -s "$REVISION_FILE" ]; then
  say "skipped: bump-prod-pins pushed nothing (no $REVISION_FILE), prod is already pinned to these versions"
  exit 0
fi
REV=$(tr -d ' \n\r' < "$REVISION_FILE")
printf '%s' "$REV" | grep -Eq '^[0-9a-f]{7,64}$' || die "$REVISION_FILE does not hold a commit sha"
command -v curl >/dev/null 2>&1 || die "curl is not installed in this image"
command -v jq >/dev/null 2>&1 || die "jq is not installed in this image"

BODY=$(mktemp)
trap 'rm -f "$BODY"' EXIT

# api METHOD PATH [JSON]: the response body goes to $BODY and the HTTP status
# is printed. The token travels in a curl config on stdin, so it is in no
# argument list and in no log; curl's own errors never include it.
api() {
  m=$1; p=$2; d=${3:-}
  if [ -n "$d" ]; then
    printf 'header = "Authorization: Bearer %s"\n' "$ARGOCD_PROD_SYNC_TOKEN" |
      curl -sS -K - --max-time 60 -o "$BODY" -w '%{http_code}' -X "$m" -H 'Content-Type: application/json' -d "$d" "$ARGOCD_SERVER$p" || echo 000
  else
    printf 'header = "Authorization: Bearer %s"\n' "$ARGOCD_PROD_SYNC_TOKEN" |
      curl -sS -K - --max-time 60 -o "$BODY" -w '%{http_code}' -X "$m" "$ARGOCD_SERVER$p" || echo 000
  fi
}

# argo_msg: Argo's own error text from the last response, if any.
argo_msg() { jq -r '.message // .error // empty' "$BODY" 2>/dev/null | head -c 500; }

report() {
  # $1 app: print the last known state, the message and the unhealthy resources
  jq -r '
    "  sync:   \(.status.sync.status // "?") at \(.status.sync.revision // "?")",
    "  health: \(.status.health.status // "?") \(.status.health.message // "")",
    "  operation: \(.status.operationState.phase // "none") \(.status.operationState.message // "")",
    (.status.conditions[]? | "  condition \(.type): \(.message)"),
    (.status.resources[]? | select((.health.status // "Healthy") != "Healthy" or (.status // "Synced") != "Synced")
      | "  resource \(.kind)/\(.name) ns=\(.namespace // "-") sync=\(.status // "?") health=\(.health.status // "-") \(.health.message // "")")
  ' "$BODY" >&2 || echo "report failed" >&2
}

wait_app() {
  app=$1
  say "$app: refreshing"
  code=$(api GET "/api/v1/applications/$app?refresh=normal")
  [ "$code" = 200 ] || die "$app: refresh failed, HTTP $code: $(argo_msg)"

  say "$app: syncing to $REV"
  code=$(api POST "/api/v1/applications/$app/sync" "{\"revision\":\"$REV\"}")
  # An Application with auto-sync refuses a sync pinned to a revision
  # ("auto-sync currently set to <branch>"). Sync it to its target branch
  # instead: after the refresh its head is $REV, which the poll below checks.
  if [ "$code" != 200 ] && argo_msg | grep -qi 'auto-sync currently set to'; then
    say "$app: auto-sync is on, syncing to its target branch"
    code=$(api POST "/api/v1/applications/$app/sync" '{}')
  fi
  case "$code" in
    200) ;;
    *)
      # An auto-sync that is already running is fine: it is waited for below.
      if ! argo_msg | grep -qi 'operation is already in progress\|another operation'; then
        die "$app: sync request failed, HTTP $code: $(argo_msg)"
      fi
      say "$app: an operation is already running, waiting for it" ;;
  esac

  deadline=$(( $(date +%s) + WAIT_TIMEOUT ))
  bad=0
  last=""
  while :; do
    code=$(api GET "/api/v1/applications/$app")
    if [ "$code" = 200 ]; then
      st=$(jq -r '[.status.sync.status // "", .status.sync.revision // "", .status.health.status // "", .status.operationState.phase // ""] | @tsv' "$BODY")
      sync=$(printf '%s' "$st" | cut -f1); rev=$(printf '%s' "$st" | cut -f2)
      health=$(printf '%s' "$st" | cut -f3); phase=$(printf '%s' "$st" | cut -f4)
      now="sync=$sync revision=${rev:-none} health=$health operation=${phase:-none}"
      [ "$now" = "$last" ] || say "$app: $now"
      last=$now
      # A stale Failed operation from before the sync request is replaced
      # within a poll or two, so a bad state must persist to count.
      case "$phase:$health" in
        Failed:*|Error:*|*:Degraded) bad=$((bad + 1)) ;;
        *) bad=0 ;;
      esac
      if [ "$bad" -ge 2 ]; then
        echo "wait-prod-sync: $app failed ($now)" >&2
        report "$app"
        exit 1
      fi
      if [ "$sync" = Synced ] && [ "$rev" = "$REV" ] && [ "$health" = Healthy ] && { [ -z "$phase" ] || [ "$phase" = Succeeded ]; }; then
        say "$app: Synced at $REV and Healthy"
        return 0
      fi
    else
      say "$app: poll got HTTP $code: $(argo_msg)"
    fi
    if [ "$(date +%s)" -ge "$deadline" ]; then
      echo "wait-prod-sync: $app did not become Synced at $REV and Healthy within ${WAIT_TIMEOUT}s (last: $last)" >&2
      [ "$code" = 200 ] && report "$app"
      exit 1
    fi
    sleep "$POLL_INTERVAL"
  done
}

for a in $APPS; do wait_app "$a"; done
say "prod is Synced at $REV and Healthy"
