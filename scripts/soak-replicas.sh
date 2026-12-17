#!/bin/sh
# Dev soak for multiple API replicas (IMM-3470, plan row P20 of
# docs/design/multiple-replicas.md). Run it against dev once dev has two API
# replicas. It NEVER targets prod: a namespace, URL or kube context that looks
# like prod is refused before anything is called.
#
# Usage:
#   scripts/soak-replicas.sh --url https://dev.example --token-env HUDDLE_TOKEN \
#       --namespace huddle-go-dev --project <project id or slug> \
#       [--agents-namespace huddle-go-dev-agents] [--db-pod postgres-xxx] \
#       [--db-user huddle] [--db-name huddle] [--pool-size 10] \
#       [--interrupt-limit 50] [--provider NAME --model MODEL]
#
# --token-env names the environment variable that holds a Huddle API token. The
# value is never printed and never put on a command line.
#
# Needs sh, curl, kubectl and python3 (JSON and the shell websocket handshake).
# The API is reached per pod through kubectl port-forward, so a request can be
# pinned to a replica. The registry and connection counts are read with psql
# inside the Postgres pod.
#
# Each check prints PASS, FAIL or SKIP with evidence. Exit 1 if any FAIL.

URL=""; TOKEN_ENV=""; NS=""; PROJECT=""; AGENTS_NS=""; DB_POD=""
DB_USER="huddle"; DB_NAME="huddle"; POOL_SIZE=10; INTERRUPT_LIMIT=50
PROVIDER=""; MODEL=""

die() { echo "soak-replicas: $*" >&2; exit 2; }

while [ $# -gt 0 ]; do
  case "$1" in
    --url) URL="$2"; shift 2 ;;
    --token-env) TOKEN_ENV="$2"; shift 2 ;;
    --namespace) NS="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --agents-namespace) AGENTS_NS="$2"; shift 2 ;;
    --db-pod) DB_POD="$2"; shift 2 ;;
    --db-user) DB_USER="$2"; shift 2 ;;
    --db-name) DB_NAME="$2"; shift 2 ;;
    --pool-size) POOL_SIZE="$2"; shift 2 ;;
    --interrupt-limit) INTERRUPT_LIMIT="$2"; shift 2 ;;
    --provider) PROVIDER="$2"; shift 2 ;;
    --model) MODEL="$2"; shift 2 ;;
    -h|--help) sed -n '2,19p' "$0"; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done

[ -n "$URL" ] || die "--url is required"
[ -n "$TOKEN_ENV" ] || die "--token-env is required (the NAME of the variable holding the token)"
[ -n "$NS" ] || die "--namespace is required"
[ -n "$PROJECT" ] || die "--project is required"
case "$TOKEN_ENV" in *[!A-Za-z0-9_]*|"") die "--token-env must be a variable name" ;; esac
eval "TOKEN=\${$TOKEN_ENV:-}"
[ -n "$TOKEN" ] || die "environment variable $TOKEN_ENV is empty or unset"
export SOAK_TOKEN="$TOKEN"
[ -n "$AGENTS_NS" ] || AGENTS_NS="$NS-agents"

# Prod guard: refuse anything that looks like prod, in any argument or in the
# current kube context.
looks_prod() { printf '%s' "$1" | tr 'A-Z' 'a-z' | grep -Eq 'prod|production|(^|[^a-z])prd([^a-z]|$)'; }
CTX=$(kubectl config current-context 2>/dev/null || true)
for v in "$URL" "$NS" "$AGENTS_NS" "$PROJECT" "$CTX"; do
  if looks_prod "$v"; then
    die "refusing: '$v' looks like prod. This soak runs against dev only."
  fi
done
case "$URL" in http://*|https://*) ;; *) die "--url must start with http:// or https://" ;; esac
case "$POOL_SIZE$INTERRUPT_LIMIT" in *[!0-9]*) die "--pool-size and --interrupt-limit must be numbers" ;; esac
for c in curl kubectl python3; do command -v "$c" >/dev/null 2>&1 || die "$c is not installed"; done

FAILS=0; PASSES=0; SKIPS=0
pass() { PASSES=$((PASSES + 1)); echo "PASS  $1: $2"; }
fail() { FAILS=$((FAILS + 1)); echo "FAIL  $1: $2"; }
skip() { SKIPS=$((SKIPS + 1)); echo "SKIP  $1: $2"; }

WORK=$(mktemp -d "${TMPDIR:-/tmp}/soak.XXXXXX") || die "cannot make a work dir"
PIDS=""
cleanup() {
  for p in $PIDS; do kill "$p" 2>/dev/null; done
  rm -rf "$WORK"
}
trap cleanup EXIT INT TERM

# The token reaches curl on stdin as a config file, never in argv or output.
api() { # api METHOD PORT PATH [JSON body]  -> body in $WORK/out, prints http code
  _m="$1"; _port="$2"; _path="$3"; _body="${4:-}"
  if [ -n "$_body" ]; then
    printf 'header = "Authorization: Bearer %s"\n' "$TOKEN" |
      curl -sS -K - -m 60 -o "$WORK/out" -w '%{http_code}' -X "$_m" \
        -H 'Content-Type: application/json' -d "$_body" "http://127.0.0.1:$_port$_path" 2>"$WORK/err"
  else
    printf 'header = "Authorization: Bearer %s"\n' "$TOKEN" |
      curl -sS -K - -m 60 -o "$WORK/out" -w '%{http_code}' -X "$_m" \
        "http://127.0.0.1:$_port$_path" 2>"$WORK/err"
  fi
}
jget() { python3 -I -c '
import json,sys
try:
    d=json.load(open(sys.argv[1]))
    for k in sys.argv[2].split("."):
        d=d[int(k)] if isinstance(d,list) else d[k]
    print("" if d is None else d)
except Exception:
    print("")
' "$1" "$2"; }
jjson() { python3 -I -c 'import json,sys;a=sys.argv[1:];print(json.dumps(dict(zip(a[0::2],a[1::2]))))' "$@"; }
kc() { kubectl -n "$NS" "$@"; }
psql_q() { kc exec "$DB_POD" -- psql -U "$DB_USER" -d "$DB_NAME" -At -c "$1" 2>/dev/null; }

SP="/api/v1/projects/$PROJECT/sessions"

# ---- discovery ------------------------------------------------------------
PODS=$(kc get pods -l app.kubernetes.io/name=huddle-go-api --field-selector=status.phase=Running \
  -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null)
NPODS=$(printf '%s\n' "$PODS" | grep -c .)
if [ -z "$DB_POD" ]; then
  DB_POD=$(kc get pods -l app=postgres -o jsonpath='{.items[0].metadata.name}' 2>/dev/null)
fi
[ -n "$DB_POD" ] || die "no Postgres pod found in $NS (pass --db-pod)"
POD_A=$(printf '%s\n' "$PODS" | sed -n 1p)
POD_B=$(printf '%s\n' "$PODS" | sed -n 2p)

# ---- check 1: both replicas are registered ----------------------------------
C="replicas-registered"
if [ "$NPODS" -lt 2 ]; then
  fail "$C" "need 2 running API pods in $NS, found $NPODS (dev is not at two replicas)"
  echo "soak-replicas: $PASSES passed, $FAILS failed, $SKIPS skipped"; exit 1
fi
LIVE=$(psql_q "select pod_name from api_replicas where heartbeat_at > now() - interval '30 seconds' order by pod_name")
LIVEN=$(printf '%s\n' "$LIVE" | grep -c .)
MISSING=""
for p in $PODS; do printf '%s\n' "$LIVE" | grep -qx "$p" || MISSING="$MISSING $p"; done
if [ -z "$MISSING" ] && [ "$LIVEN" -ge 2 ]; then
  pass "$C" "$NPODS api pods, $LIVEN live api_replicas rows: $(printf '%s' "$LIVE" | tr '\n' ' ')"
else
  fail "$C" "pods missing from api_replicas (heartbeat < 30s):${MISSING:- none}; live rows: $LIVEN"
fi

# Pin a local port to each pod.
PORT_A=18471; PORT_B=18472
kubectl -n "$NS" port-forward "pod/$POD_A" "$PORT_A:8080" >/dev/null 2>&1 & PIDS="$PIDS $!"
kubectl -n "$NS" port-forward "pod/$POD_B" "$PORT_B:8080" >/dev/null 2>&1 & PF_B=$!; PIDS="$PIDS $!"
sleep 3
boot_of() { psql_q "select boot_id from api_replicas where pod_name='$1' order by heartbeat_at desc limit 1"; }
owner_of() { psql_q "select owner_boot_id from sessions where id='$1'"; }

# ---- check 2: a session on each replica -------------------------------------
start_body() {
  python3 -I -c '
import json,sys
b={"message":"soak: reply with the single word ok","title":"soak "+sys.argv[1]}
if sys.argv[2]: b["provider_id"]=sys.argv[2]
if sys.argv[3]: b["model"]=sys.argv[3]
print(json.dumps(b))' "$1" "$PROVIDER" "$MODEL"
}
start_on() { # start_on PORT LABEL -> session id on stdout
  code=$(api POST "$1" "$SP" "$(start_body "$2")")
  case "$code" in 2*) jget "$WORK/out" session.id ;; *) echo ""; echo "HTTP $code" >"$WORK/startfail" ;; esac
}
C="session-per-replica"
SID_A=$(start_on "$PORT_A" a); SID_B=$(start_on "$PORT_B" b)
if [ -z "$SID_A" ] || [ -z "$SID_B" ]; then
  fail "$C" "could not start sessions (a='${SID_A:-none}' b='${SID_B:-none}' $(cat "$WORK/startfail" 2>/dev/null))"
  echo "soak-replicas: $PASSES passed, $FAILS failed, $SKIPS skipped"; exit 1
fi
sleep 5
BOOT_A=$(boot_of "$POD_A"); BOOT_B=$(boot_of "$POD_B")
OWN_A=$(owner_of "$SID_A"); OWN_B=$(owner_of "$SID_B")
if [ -n "$BOOT_A" ] && [ "$OWN_A" = "$BOOT_A" ] && [ "$OWN_B" = "$BOOT_B" ]; then
  pass "$C" "session $SID_A owned by $POD_A, session $SID_B owned by $POD_B"
else
  fail "$C" "owners wrong: $SID_A owner=${OWN_A:-none} want=${BOOT_A:-?}; $SID_B owner=${OWN_B:-none} want=${BOOT_B:-?}"
fi

# ---- check 3: send to the WRONG replica, expect forwarding -------------------
C="wrong-replica-forward"
send_msg() { api POST "$1" "$SP/$2/messages" "$(jjson message "soak: say ok again")"; }
CODE_AB=$(send_msg "$PORT_B" "$SID_A"); CODE_BA=$(send_msg "$PORT_A" "$SID_B")
sleep 3
OWN_A2=$(owner_of "$SID_A"); OWN_B2=$(owner_of "$SID_B")
case "$CODE_AB$CODE_BA" in
  2??2??)
    if [ "$OWN_A2" = "$OWN_A" ] && [ "$OWN_B2" = "$OWN_B" ]; then
      pass "$C" "message for $SID_A sent to $POD_B and for $SID_B sent to $POD_A: HTTP $CODE_AB/$CODE_BA, owners unchanged"
    else
      fail "$C" "HTTP $CODE_AB/$CODE_BA but an owner changed (a: ${OWN_A:-none} to ${OWN_A2:-none}, b: ${OWN_B:-none} to ${OWN_B2:-none})"
    fi ;;
  *) fail "$C" "wrong-replica send answered HTTP $CODE_AB (to $POD_B) and $CODE_BA (to $POD_A), want 2xx (409 means the forward was refused)" ;;
esac

# ---- check 4: shells on each replica, caps across replicas -------------------
SHELL_PATH="$SP/%s/shell"
shell_open() { # shell_open PORT SID HOLD_SECONDS -> prints the HTTP status of the upgrade
  python3 -I - "$1" "$2" "$3" "$SP" <<PYEOF
import base64, os, socket, sys, time
port, sid, hold, sp = int(sys.argv[1]), sys.argv[2], int(sys.argv[3]), sys.argv[4]
tok = os.environ["SOAK_TOKEN"]
s = socket.create_connection(("127.0.0.1", port), timeout=15)
key = base64.b64encode(os.urandom(16)).decode()
s.sendall(("GET %s/%s/shell HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nUpgrade: websocket\r\n"
           "Connection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n"
           "Authorization: Bearer %s\r\n\r\n" % (sp, sid, port, key, tok)).encode())
line = s.recv(4096).split(b"\r\n", 1)[0].decode("latin1")
print(line.split(" ")[1] if " " in line else "000", flush=True)
if line.split(" ")[1:2] == ["101"]:
    time.sleep(hold)
PYEOF
}
C="shell-per-replica"
SHELL_ON=$(kc get deploy -l app.kubernetes.io/name=huddle-go-api \
  -o jsonpath='{.items[0].spec.template.spec.containers[0].env[?(@.name=="HUDDLE_SHELL_ENABLED")].value}' 2>/dev/null)
SHELL_IMG=$(kc get deploy -l app.kubernetes.io/name=huddle-go-api \
  -o jsonpath='{.items[0].spec.template.spec.containers[0].env[?(@.name=="HUDDLE_SHELL_IMAGE")].value}' 2>/dev/null)
if [ "$SHELL_ON" = "true" ] || [ -n "$SHELL_IMG" ]; then
  shell_open "$PORT_A" "$SID_A" 25 >"$WORK/sh_a" 2>&1 & SHA=$!
  shell_open "$PORT_B" "$SID_B" 25 >"$WORK/sh_b" 2>&1 & SHB=$!
  sleep 8
  ST_A=$(cat "$WORK/sh_a"); ST_B=$(cat "$WORK/sh_b")
  NSHELLS=$(kubectl -n "$AGENTS_NS" get pods -l huddle-go/shell -o name 2>/dev/null | grep -c .)
  if [ "$ST_A" = "401" ] || [ "$ST_A" = "403" ]; then
    # A shell is for a person: a project token is refused (403), so the
    # shell checks need a person's credentials.
    skip "$C" "the token may not open a shell (HTTP $ST_A); run with a person's credentials"
    skip "shell-caps-across-replicas" "the token may not open a shell (HTTP $ST_A)"
    SHELL_DONE=1
  elif [ "$ST_A" = "101" ] && [ "$ST_B" = "101" ]; then
    pass "$C" "shell upgrade 101 on $POD_A and on $POD_B; $NSHELLS shell pod(s) in $AGENTS_NS"
  else
    fail "$C" "shell upgrade status $POD_A=$ST_A $POD_B=$ST_B (want 101 on both)"
  fi
  # Caps are exact across replicas: the default per-user cap is 2, so a third
  # shell by the same user, on either replica, is refused while two are open.
  C="shell-caps-across-replicas"
  wait "$SHA" "$SHB" 2>/dev/null
  if [ -z "${SHELL_DONE:-}" ]; then
  shell_open "$PORT_A" "$SID_A" 25 >"$WORK/sh_1" 2>&1 & S1=$!
  shell_open "$PORT_B" "$SID_B" 25 >"$WORK/sh_2" 2>&1 & S2=$!
  sleep 8
  ST_3=$(shell_open "$PORT_B" "$SID_A" 1)
  PODS_NOW=$(kubectl -n "$AGENTS_NS" get pods -l huddle-go/shell -o name 2>/dev/null | grep -c .)
  case "$ST_3" in
    101|000|"") fail "$C" "a third shell for one user was not refused (status ${ST_3:-none}); $PODS_NOW shell pod(s), per-user cap 2, total cap 4" ;;
    *) pass "$C" "third shell by one user refused with HTTP $ST_3 with the first two on different replicas; $PODS_NOW shell pod(s) (total cap 4)" ;;
  esac
  wait "$S1" "$S2" 2>/dev/null
  fi
else
  skip "$C" "session shell is not enabled on this deployment"
  skip "shell-caps-across-replicas" "session shell is not enabled on this deployment"
fi

# ---- check 5: provider slots across replicas ---------------------------------
C="provider-slots-across-replicas"
if [ -n "${SOAK_PROVIDER_SLOT_LIMIT:-}" ] && [ -n "$PROVIDER" ]; then
  N=$((SOAK_PROVIDER_SLOT_LIMIT + 2)); i=0; SL=""
  while [ "$i" -lt "$N" ]; do
    port=$PORT_A; [ $((i % 2)) -eq 1 ] && port=$PORT_B
    sid=$(start_on "$port" "slot$i"); SL="$SL $sid"; i=$((i + 1))
  done
  sleep 10
  RUNNING=0
  for sid in $SL; do
    st=$(api GET "$PORT_A" "$SP/$sid" >/dev/null; jget "$WORK/out" session.status)
    case "$st" in running|active|in_progress) RUNNING=$((RUNNING + 1)) ;; esac
  done
  if [ "$RUNNING" -le "$SOAK_PROVIDER_SLOT_LIMIT" ]; then
    pass "$C" "$N sessions across two replicas, $RUNNING running at once, limit $SOAK_PROVIDER_SLOT_LIMIT"
  else
    fail "$C" "$RUNNING sessions ran at once, limit $SOAK_PROVIDER_SLOT_LIMIT (the slots are still per replica?)"
  fi
else
  skip "$C" "set SOAK_PROVIDER_SLOT_LIMIT=<provider max concurrent> and pass --provider to run (slots are per replica until IMM-3461 lands)"
fi

# ---- check 6: delete one pod ------------------------------------------------
C="replica-loss"
status_of() { api GET "$1" "$SP/$2" >/dev/null; jget "$WORK/out" session.status; }
STAT_A0=$(status_of "$PORT_A" "$SID_A")
# Give B's session a long turn so its replica dies mid-turn: the case the
# owner-scoped sweep (IMM-3455) recovers.
api POST "$PORT_B" "$SP/$SID_B/messages" "$(jjson message "soak: count from 1 to 300, one number per line, slowly")" >/dev/null
W=0; while [ "$W" -lt 30 ]; do [ "$(status_of "$PORT_B" "$SID_B")" = "running" ] && break; sleep 2; W=$((W + 2)); done
STAT_B0=$(status_of "$PORT_B" "$SID_B")
T0=$(date +%s)
# A hard kill, as a crash: a graceful delete lets the API drain its runs
# (90 s grace) and finish the turn, which is a rollout, not a lost replica.
kc delete pod "$POD_B" --grace-period=0 --force --wait=false >/dev/null 2>&1
kill "$PF_B" 2>/dev/null
# The deleted pod's port-forward dies; talk to the survivor for both sessions.
ELAPSED=-1; STAT_B=""
while [ $(( $(date +%s) - T0 )) -le $((INTERRUPT_LIMIT + 15)) ]; do
  STAT_B=$(status_of "$PORT_A" "$SID_B")
  # The sweep interrupts a dead owner's running or queued session; an idle
  # one (its turn already over) stays idle and resumes on the next message.
  case "$STAT_B" in running|queued|"") ;; *) ELAPSED=$(( $(date +%s) - T0 )); break ;; esac
  sleep 3
done
STAT_A1=$(status_of "$PORT_A" "$SID_A")
OWN_A3=$(owner_of "$SID_A")
if [ "$STAT_A1" != "interrupted" ] && [ "$OWN_A3" = "$OWN_A" ]; then
  pass "replica-loss-survivor" "$SID_A on $POD_A: status $STAT_A0 then ${STAT_A1:-unknown}, owner unchanged"
else
  fail "replica-loss-survivor" "$SID_A on $POD_A changed: status $STAT_A0 then ${STAT_A1:-unknown}, owner ${OWN_A:-none} then ${OWN_A3:-none}"
fi
if [ "$ELAPSED" -ge 0 ] && [ "$ELAPSED" -le "$INTERRUPT_LIMIT" ]; then
  pass "replica-loss-interrupt" "$SID_B was '${STAT_B0:-?}', then '$STAT_B' $ELAPSED s after deleting $POD_B (limit $INTERRUPT_LIMIT s)"
else
  fail "replica-loss-interrupt" "$SID_B still '${STAT_B:-none}' after the window (want it out of running within $INTERRUPT_LIMIT s)"
fi
CODE_R=$(send_msg "$PORT_A" "$SID_B")
sleep 8
STAT_R=$(status_of "$PORT_A" "$SID_B"); OWN_R=$(owner_of "$SID_B")
case "$CODE_R" in
  2??) if [ "$STAT_R" != "interrupted" ] && [ -n "$OWN_R" ]; then
         pass "replica-loss-resume" "$SID_B resumed by a message: HTTP $CODE_R, status $STAT_R, new owner $OWN_R"
       else
         fail "replica-loss-resume" "HTTP $CODE_R but status '$STAT_R', owner '${OWN_R:-none}'"
       fi ;;
  *) fail "replica-loss-resume" "message to the interrupted session answered HTTP $CODE_R" ;;
esac

# ---- check 7: Postgres connection budget -------------------------------------
C="postgres-connections"
sleep 20 # the replacement pod needs its pool and LISTEN connection
MAXC=$(psql_q "show max_connections")
NOW=$(psql_q "select count(*) from pg_stat_activity where datname='$DB_NAME'")
NREP=$(kc get pods -l app.kubernetes.io/name=huddle-go-api --field-selector=status.phase=Running -o name 2>/dev/null | grep -c .)
# Budget (design section 4, risk 5): each replica holds its pool, one LISTEN
# connection and the leader lock connection, plus 5 for the operator's own.
# Never above 80 percent of max_connections.
BUDGET=$((NREP * (POOL_SIZE + 2) + 5))
CEIL=$(( ${MAXC:-0} * 80 / 100 ))
if [ -n "$NOW" ] && [ -n "$MAXC" ] && [ "$NOW" -le "$BUDGET" ] && [ "$NOW" -le "$CEIL" ]; then
  pass "$C" "$NOW connections to $DB_NAME; budget $BUDGET ($NREP replicas x ($POOL_SIZE pool + 2) + 5), 80% of max_connections $MAXC is $CEIL"
else
  fail "$C" "${NOW:-?} connections to $DB_NAME; budget $BUDGET ($NREP replicas x ($POOL_SIZE pool + 2) + 5), 80% of max_connections ${MAXC:-?} is $CEIL"
fi

echo "soak-replicas: $PASSES passed, $FAILS failed, $SKIPS skipped"
[ "$FAILS" -eq 0 ]
