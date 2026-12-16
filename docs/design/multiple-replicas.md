# Multiple API replicas (IMM-3448)

Design, 2026-12-16. Epic IMM-3447. **Status (2026-12-16): in build under epic IMM-3447.** On `main`: P1 (IMM-3450), P2 (IMM-3451), the listing broker over `LISTEN/NOTIFY` (IMM-3449), P4 (IMM-3453), P5 (IMM-3454), P6 (IMM-3455), P7a for send message only (IMM-3456), P8 (IMM-3458), P10 (IMM-3460), P15 (IMM-3465), P16 (IMM-3466) and P19 (IMM-3469). Not on `main` yet: P3 (IMM-3452, the session event stream), P7b (IMM-3457), P9 (IMM-3459), P11 (IMM-3461), P12 (IMM-3462, on a branch), P13 (IMM-3463), P14 (IMM-3464), P17 (IMM-3467) and P20 (IMM-3470). P18 (IMM-3468) is the docs sweep, and it is what the sections below now describe. The original audit is unchanged.

Fixed by the owner (IMM-3447, 2026-12-16): **Huddle will run more than one API replica.** Everything else below is a recommendation.

Today dev and prod run `api.replicas: 1` (`charts/huddle/templates/api.yaml:56`, `charts/huddle/values.yaml:56`), and the code leans on it in three ways that are easy to miss:

1. **Process-local live state**: the maps of runs, brokers, caps and caches below.
2. **Startup that assumes it is alone**: the sweep that marks every running session interrupted, and the cleanup that deletes every harness pod, run by each process when it starts.
3. **Connections that must reach one process**: the harness hub stream, the session shell socket, SSE streams.

A rollout already runs two pods for a while, so some paths tolerate overlap (generation fences, `SKIP LOCKED` claims, advisory locks). Those are listed in section 3 so nobody rebuilds them. The two startup paths in section 2 are the exception: they are safe only because the old pod is about to die.

## 1. The approach in five parts

**(a) Replica identity and a lease.** A table `api_replicas(id, pod_name, pod_ip, boot_id, heartbeat_at)`. Each process inserts a row at start (`boot_id` is random per process), refreshes `heartbeat_at` every 10 seconds, and deletes the row on a clean stop. A replica is *dead* when its heartbeat is older than 30 seconds. Every live run, harness pod and shell pod is stamped with its owner's `boot_id`. This one table answers "who owns this", "is the owner alive" and "where do I reach it".

**(b) Postgres `LISTEN/NOTIFY` for wake-ups**, as `db/rbac_sync.go` does for policy: contentless payloads, one held connection per process, reconnect with doubling delay, and a **full resync after every reconnect** because a notification sent while the connection was down is lost. The pattern moves into one shared helper (plan row P2) so the listing broker, the event brokers, the blocked set and the run pushes do not each copy 200 lines. Same constraint as today: LISTEN needs a direct or session-mode connection (`db/rbac_sync.go:44`).

**(c) The run owner serves the run.** A live run (`sessionRun`, its harness stream, its queue, its held permission prompts) exists in one process. Rather than make that state shared, **a request about a run is forwarded to the replica that owns it**: the receiving replica reads the owner from the session row, and if it is not itself, proxies the original request to the owner's pod IP over the headless service (header `X-Huddle-Hop: 1` stops a second hop; the owner re-authenticates from the same cookie or token, so the forward adds no new trust). This replaces the ~45 `activeSession` call sites that today answer 409 "the conversation's run is on another server" (`server/requestpatch.go:118`, `server/sessioncancelturn.go:198`, `server/sessionagentdismiss.go:62`). Alternative considered: ingress affinity keyed by session id. Rejected: nginx can hash on a header or cookie but not on a path segment without per-route annotations, the SSE and shell paths differ, and a pod loss still needs the lease anyway.

**(d) Advisory-lock leader election for singleton jobs.** `pg_try_advisory_lock` on a dedicated connection, retried every 15 seconds by the standby; the lock dies with the connection, so a crashed leader is replaced without a lease clock. The repo has the pattern (`db/backfill.go:15`, `server/mcpoauth.go:1068`). Only jobs that are not idempotent need it (section 3 lists the ones that already are).

**(e) Counters in Postgres, not Redis.** Redis is deployed (`charts/huddle/templates/redis.yaml`, one replica, password from the services secret) but holds only sign-in and OAuth state (`server/signin.go`, `server/token.go`, `server/mcpoauth.go`, `server/mcpurl.go`), has no persistence guarantee the caps need, and is a single pod. Caps that must be exact (provider slots, shell caps) go in Postgres under a per-key `pg_advisory_xact_lock`. Caps that only need to be roughly right stay per process and are documented as per replica (section 3, "accepted").

## 2. Every assumption

Evidence is `file:line` on main at `19c6cf62`. "Breaks" is what two replicas do wrong today. Rows marked **safe** or **accepted** need no code and are here so the audit is complete.

| # | Assumption | Evidence | What breaks with two replicas | Fix |
|---|---|---|---|---|
| A1 | The listing broker wakes streams from memory | `server/listingbroker.go:182`, comment `:34`; `sessionrun.go:462` | A person is woken only by writes on the replica holding their stream; the rest wait for the next event or a client refetch | NOTIFY fan-out, **IMM-3449**; payload user ids and category only |
| A2 | The session event broker wakes SSE streams from memory | `server/sessionstream.go:66`, comment `:43`; `docs/sessions.md:2310` | A stream on replica B for a run on A falls back to the 2 second store poll (`defaultStreamPoll`): live but laggy | NOTIFY `session_events` with the session id after the batch is stored; poll stays as the backstop |
| A3 | The project files stream broker is per process | `server/projectfiles_read.go:81` | Same as A2 for file watch wakes | Same helper, channel `project_files` (P3) |
| A4 | The blocked-user set is a per-process copy refreshed every 15 seconds | `server/blocked.go:22` | A block made on A refuses live sessions on B up to 15 seconds late (documented, `docs/users.md:105`) | **Accepted** at 15 seconds; optional NOTIFY `blocked_changed` for an immediate refresh (cheap in P3) |
| A5 | A run exists in one process (`active` map) and every route that acts on a run reads it | `server/sessionrun.go:320`, `:705`; 45 callers, e.g. `server/requestpatch.go:101,235,446`, `sessioncancelturn.go:191`, `sessionpermissions.go:96`, `sessionquestions.go:171`, `sessioncompact.go:269`, `sessiondelete.go:126`, `sessiongoal.go:162` | A send, stop, cancel, permission answer, question answer, compact, delete or goal change that lands on the other replica answers 409 or silently does nothing (an Always allow answer reads `activeSession` and returns "ended", `permissionrules.go:615`). Roughly half of all requests would fail | Owner column on the session row (part 1a) and request forwarding (part 1c). P7a builds the mechanism, P7b converts the callers |
| A6 | Startup marks **every** running or queued session interrupted | `server/sessionrun.go:500` (`Sweep`), `db` query `MarkRunningSessionsInterrupted`; called from `cmd/huddle-go/hub.go:122,142`; `docs/sessions.md:210` | A replica that starts, restarts or scales up interrupts every session the other replica is running, and bumps their generation, so the live run's writes are fenced out and it stops its own harness (`sessionrun.go:2223`). **This is the worst one** | Interrupt only sessions whose owner `boot_id` has no live lease (part 1a). The sweep also runs periodically, so a crashed replica's sessions are interrupted 30 to 40 seconds later, not at the next start (P6) |
| A7 | Startup deletes **every** harness pod in the agents namespace | `harness/runtime/kube/kube.go:1541` (`Cleanup`), `harness/hub/hub.go:193`, called in `startHub` (`cmd/huddle-go/hub.go:122`) | Same event as A6, but it kills the pods: every agent of the other replica dies mid-turn | Label each harness pod with its owner `boot_id`; Cleanup deletes only pods whose owner is dead or unlabelled (a pod from before the change). Same sweep as A6 (P6) |
| A8 | The harness dials one Service address, so it can land on any pod | `charts/huddle/templates/api.yaml:130` (`HUDDLE_HUB_ADVERTISE_ADDR` is `huddle-go-api.<ns>.svc.cluster.local:9090`), service `:213` | The hub stream carries the run. A harness that lands on a replica that did not launch it finds no launch and fails. The network policy already selects API pods by label (`agents-policy.yaml:44`), so a pod IP is allowed | Advertise the launching pod's own IP (`status.podIP` through the downward API) so the harness always dials its owner (P5). A harness reconnect after a replica dies cannot succeed: the run is lost either way and A6 interrupts it |
| A9 | Changes are pushed only to runs in this process | `server/permissionrules.go:928` (`pushProjectRules`), `server/egresspush.go:97`, `server/mcppush.go:128`, `server/sessiondispatch.go:165` | A project's rule, network or MCP change made on A never reaches runs on B: a revoked Always allow rule stays live, a removed egress rule stays open. A security regression | NOTIFY `run_push` with project id and kind; every replica pushes to its own runs. The writer also pushes locally as today, so the single replica case is unchanged (P4). Each handler already reads the plan from the store, so it is idempotent |
| A10 | The permission-mode and held-call timeouts sweep the run's own prompts | `server/permissionmode.go:82`, `server/heldcalls.go:57` | None while ownership holds (the owner sweeps its runs). A mode change made on B reaches the run within one sweep, as the code already documents (`permissionmode.go:46`) | **Safe**; optional NOTIFY in P4 to make the change prompt |
| A11 | Provider concurrency slots are in memory | `server/providerslots.go:38`, comment `:21` | A provider with limit 4 admits 8 turns. Real cost: rate limits and spend on the provider | Postgres: `provider_slot_holds(provider_id, session_id, replica boot_id, granted_at)`, granted by an insert guarded by `pg_advisory_xact_lock(provider)`; released on turn end; waiters wake on NOTIFY and a 2 second poll; holds of a dead replica are deleted by the sweep (P11). Order and ticket rules (`providerslots.go` ticketEvery) move to a `granted_at` ordering |
| A12 | Sub-agent fan-out and depth caps count in memory | `server/sessiondispatch.go:51` (comment: "exact for the single api replica"), `sessionrun.go` `reserved` | The caps (5 children, depth 2, 8 per project against the 20-pod quota) can be exceeded by the number of replicas; the namespace quota is still the hard stop | Count children from the sessions table inside the create transaction, keyed by parent (P12) |
| A13 | A project delete in progress is tracked in memory (`deleting`, `deleted`) | `server/sessionrun.go:195`; `sessions.go` launch refusal | A launch on B during a delete on A passes the check and leaves a session in a deleted project (IMM-2446's race, reopened) | A `deleting_at` column on the project row, checked by the launch (P12) |
| A14 | The repo workspace sweep and resume use in-memory exclusion | `server/sessionrepossweep.go:169` (`beginResume`, `activeSession`) | Replica B can release the repository workspace of a session running on A | Refuse when the session row says running, queued, or owned by a live replica; keep `beginResume` as a per-process guard (P12) |
| A15 | The workflow engine's active runs, end notices and wakes are in memory, and `Begin` resumes every unfinished run | `server/workflow_engine.go:189` ("one replica works a run"), `:244`; `docs/workflows.md:528` | Both replicas resume the same run at start. `docs/workflows.md` shows step starts are fenced on the session primary key, but the end notice, gate wakes and cancels are not | A lease on `workflow_runs` (`owner_boot_id`, claimed by `UPDATE ... WHERE owner is null or owner dead`), gate answers and cancels forwarded to the owner like A5 (P13) |
| A16 | The workflow tree semaphore (8 prompt sessions per run tree) is in memory | `server/workflow_childruns.go:51`, `docs/adr/0005-workflow-composition.md:238` | Limit becomes 8 per replica | Count running sessions of the tree from the database (P13) |
| A17 | Claude sign-in runs are tracked in one map | `server/claudelogin.go:299`, `:472` | Two replicas both start a sign-in for one subscription (the 409 "already running" is per process); a status or cancel call on the other replica does not find the run | A unique row (or `pg_advisory_xact_lock` on the subscription) for single flight; status and cancel forwarded to the owner (P14) |
| A18 | Shell pod bookkeeping: entries, idle clock, caps (4 total, 2 per user, per project) | `harness/runtime/kube/shell.go:168` (`entries`, `seen`), `:150` (`shellEntry.last`, `refs`); chart guard `charts/huddle/templates/api.yaml:53` | Idle time is each process's own view, so replica B reaps a shell replica A is attached to (B sees no socket, `refs` 0). Caps are checked per process, so the cap is N times larger and the quota is the only stop | Caps counted from the cluster list under `pg_advisory_xact_lock('shell-create')`; idle time as a pod annotation `last-attached` patched by the owning connection every 30 seconds while a socket is open; reaping only by the leader (part 1d) from the annotation, not from memory (P9) |
| A19 | Shell pods are adopted once at start with a fresh idle clock | `cmd/huddle-go/hub.go:72`, `harness/runtime/kube/shell.go:681` | A second replica starting adopts a pod the first holds and resets its clock; benign alone, wrong with A18 | Adoption becomes a read of the annotation, so it is idempotent and needs no startup step (P9) |
| A20 | A shell socket and its limits live in one process; the PTY bearer token is process memory plus the pod Secret | `server/sessionshell.go:180` (`conns`, per-user and total limits, "one socket per shell"), `:212`; ingress `charts/huddle/templates/ingress-shell.yaml:16` | "One socket per shell" and "displaced" are checked per process, so one shell can have two attached sockets (two terminals typing into one PTY). The per-user cap is N times larger. The relay itself is fine on any replica: it needs only the pod IP and token, both in the cluster | Displacement by NOTIFY `shell_displace` (user, session, boot id of the new socket); per-user and total counts from the cluster pods list plus a `session_shell_sockets` heartbeat table (P9). No ingress affinity needed: a reconnect may land anywhere and re-attaches by pod name |
| A21 | Per-volume files broker pods: entries, `lastUsed`, the 4-pod cap, release at session launch | `files/volumepods/manager.go:74`, `docs/files-broker.md:235`; chart guard `charts/huddle/templates/api.yaml:50` | Replica A reaps a broker pod B just used (idle clock is per process); the cap is per process; `ReleaseClaims` at a launch on A cannot see a pod B started a moment ago | Same shape as A18: cap from the cluster list under an advisory lock, `last-used` annotation patched on use, reaping by the leader (P10). `ReleaseClaims` already lists pods from the cluster, so it is safe once the clock is shared |
| A22 | Background loops that are already safe on every replica | child sweep `server/sessionchildsweep.go:36` ("any number of replicas"), idempotency keys `sessionidempotency.go:541`, integration event ids `integrationevents.go:301`, outbox `integrations/outbox/outbox.go:22` (`SKIP LOCKED`, lease), startup backfill `db/backfill.go:15` (advisory lock), policy sync `db/rbac_sync.go`, bootstrap `db/bootstrap.go:29`, invitation conversion `server/invitations.go:467` | None | **Safe**, no change. P16 adds a test so a new loop must declare which kind it is |
| A23 | Retention jobs are assumed to be the only runner | notifications retention (IMM-3440, in flight, not on main); `server/listingbroker.go` comment "no retention job" | A job that deletes in batches and wakes streams is safe to run twice only if each batch is idempotent. Two runs double the load but do not corrupt (a `DELETE ... WHERE` with a `LIMIT` subselect and `SKIP LOCKED`) | IMM-3440 must use the leader lock or `SKIP LOCKED` batches and call the NOTIFY-backed wake (A1). Recorded as a rule, enforced by P16 |
| A24 | Per-process rate limits and gates | image proxy per-user bucket and gates `server/imageproxy.go:102` (4 per user, 16 total, 30 burst); SSE streams per actor `server/listingstream.go:77`, `server/sessionstream.go:62` (20) | Limits are N times larger | **Accepted**: abuse bounds, not correctness. Documented as "per replica" in `docs/` (P18) |
| A25 | Per-process caches | thumbnails `server/projectfiles_thumb.go:95`, Linear issues `server/linearissues.go:179`, image catalogs, MCP discovery informers `cmd/huddle-go/hub.go:117` | Each replica warms its own: more cluster and Linear reads, not wrong answers | **Accepted** (the Linear fetch honours its rate limit per process, so N replicas multiply the load by N: acceptable at 2) |
| A26 | Migrations run at start in every process | `db/db.go:69,86` calling core's migrator; `cmd/huddle-go/wiring.go:149-165` | **Unverified.** If core's migrator takes no lock, two replicas starting together can both apply a migration | P15 reads core's migrator and adds a test that starts two on one database; if it has no lock, wrap it in an advisory lock |
| A27 | Redis is one pod and holds sessions | `charts/huddle/templates/redis.yaml:13` (replicas 1) | Not a replica assumption: sign-in state is already shared. But a Redis restart signs everyone out regardless | **Accepted**; out of scope. Do not put new state there |
| A28 | The session and activity views decorate from the in-memory run | `server/activity.go:231,366,597`, `server/sessions.go:1769`, `server/requests.go:35` ("a session in flight on another server shows what the store says") | A list on B shows a running session with the stored summary: no live view, no `waiting` or `lost` flag | **Accepted for lists** (store view, as documented). A single session read is forwarded (P7b) |
| A29 | The chart and docs state one replica | `charts/huddle/templates/api.yaml:50-56`, `charts/huddle/values.yaml:158,178`, `values-prod.yaml:16`; `docs/install.md:463`, `docs/deploy-config.md:48`, `docs/request-queue.md:51`, `docs/sessions.md:1252,2309`, `docs/adr/0004-organization-integrations.md:25,239,278`, `docs/files-broker.md` | Guards refuse the render; docs mislead | Lift guards last; docs sweep (P17, P18) |
| A30 | No disruption budget or spread | `charts/huddle/templates/api.yaml` (no PodDisruptionBudget, no anti-affinity) | Two replicas can land on one node, and a drain takes both | PDB `minAvailable: 1`, preferred anti-affinity by hostname, `terminationGracePeriodSeconds` covering the run drain (P19) |

**30 assumptions**: 23 need work (A1 to A3, A5 to A9, A11 to A21, A23, A26, A29, A30), 2 are safe as they stand (A10, A22) and 5 are accepted (A4, A24, A25, A27, and A28 for lists).

## 3. What already works with two replicas

So these are not redone:

- **Policy**: casbin changes notify every pod (`db/rbac_sync.go`, IMM-2194). This is the pattern to copy.
- **Generation fences**: every run write is fenced on the session generation (`server/sessionrun.go:71`), so a superseded run cannot overwrite a newer one. This is what makes a lease-based interrupt (A6) safe: the survivor bumps the generation and the dead owner's late writes are refused.
- **Idempotent sweeps and claims**: section 2, A22.
- **Sign-in and OAuth state** are in Redis, so a cookie works on any replica.
- **Advisory locks** already guard project limits, install integrations, the personal backfill and MCP token refresh.

## 4. Risks

1. **A6 and A7 are a data-loss class bug.** If P6 ships wrong, scaling to 2 kills every running agent. Mitigation: P6 lands and is verified at `replicas: 1` first (behaviour unchanged, owner labels visible), and the dev soak (row P20) starts two replicas with a running session on each and restarts one.
2. **Forwarding adds a hop and a failure mode.** The owner pod can be gone between the read and the forward: the forwarder answers 409 "the run ended, try again" (today's wording) and the client's retry reads a settled row. A loop is impossible because of `X-Huddle-Hop`.
3. **A replica crash interrupts its sessions.** Its harness pods lose their hub stream and are reaped by the survivor within about 40 seconds (lease 30 seconds plus a sweep). Sessions become `interrupted` and resumable, as after a rollout today. This is no worse than a crash with one replica, which interrupts everything.
4. **LISTEN connection loss** drops wake-ups. Every consumer already has a poll or a refetch (streams poll every 2 seconds, listing clients refetch on reconnect); the helper resyncs after reconnect. A wake-up is a hint, never the source of truth.
5. **Postgres connections**: each replica holds one LISTEN connection (hijacked from the pool) plus the leader lock connection. Check `max_connections` and the pool size in the chart before 2 (P20).
6. **Counters in Postgres** put an advisory lock on the hot path of a turn start (A11). It is a short transaction keyed per provider; measure at the soak (row P20), not before.
7. **Mixed versions during a rollout.** The old pod runs the old sweep and old Cleanup, so the first rollout *to* P6 still kills the old pod's harnesses, as every rollout does today. The second and later rollouts are the ones that stop being destructive (and that is the benefit of the work). Say so in the P6 issue.
8. **Unverified**: core's migrator lock (A26), whether `HUDDLE_HUB_ADVERTISE_ADDR` as a pod IP interacts with a settings validator (P5 checks `settings.Load`), and whether the harness redials on a changed address after a hub restart (it must not matter: the run is lost with its pod).

## 5. Rollout order

Each step is safe at `replicas: 1` and leaves behaviour unchanged, so each can merge and soak alone.

1. **P1, P15**: the replica table and heartbeat; verify the migrator lock.
2. **P2, then IMM-3449, P3, P4**: the NOTIFY helper and the brokers and pushes over it. The writer still wakes locally, so one replica is unchanged.
3. **P5, P6**: per-pod hub address and owner-scoped sweep and cleanup. After this, a second replica starting no longer kills the first's runs.
4. **P7a, P7b**: forwarding, then converting the callers.
5. **P8, P9, P10**: the leader lock, then the shell and broker managers on cluster state.
6. **P11 to P14**: provider slots, dispatch and delete markers, workflow ownership, login.
7. **P16, P19**: the loop-declaration test, PDB and spread.
8. **P17**: lift both chart guards, set `api.replicas: 2` in dev, **last**. **P20**: soak and chaos in dev. Prod stays at 1 until the owner reads the soak result.

## 6. Plan

Sizes for one Sonnet or Haiku agent. Haiku suits P15, P16 and P18; the rest are Sonnet. IMM-3449 is filed; every other row is a proposed issue, none filed.

| # | issue | size | files |
|---|---|---|---|
| P1 | Replica registry: `api_replicas` table, boot id, 10 second heartbeat, dead after 30 seconds, delete on clean stop; `owner_boot_id` on `sessions` and `workflow_runs`, stamped at claim | 3 (built, IMM-3450: `server.BootID()`, `ReplicaRegistry.Alive` and `Live`, migration 000145) | `db/migrations/`, `db/query/`, `server/replica.go` (new), `cmd/huddle-go/hub.go`, `cmd/huddle-go/wiring.go`, tests |
| P2 | Shared LISTEN helper from `db/rbac_sync.go`: one connection, channel registry, coalescing, reconnect with doubling delay, a resync callback; casbin sync moved onto it unchanged | 3 | `db/notify.go` (new), `db/rbac_sync.go`, `db/notify_test.go`, `db/rbac_sync_test.go` |
| IMM-3449 | Listing broker over LISTEN/NOTIFY, contentless payloads, full wake after reconnect, two brokers on one database in tests | 3 (unsized in Linear; this audit proposes 3) | `server/listingbroker.go`, `server/listingstream.go`, `server/sessionrun.go`, `server/listingbroker_test.go` |
| P3 | Event brokers and the blocked set over the helper: `session_events`, `project_files`, `blocked_changed`; poll stays as backstop | 2 | `server/sessionstream.go`, `server/projectfiles_read.go`, `server/blocked.go`, tests |
| P4 | Run pushes fan out: rules, egress, MCP and permission-mode changes notify, each replica pushes to its own runs | 3 | `server/permissionrules.go`, `server/egresspush.go`, `server/mcppush.go`, `server/permissionmode.go`, tests with two runners |
| P5 | Per-pod hub address: `POD_IP` through the downward API into `HUDDLE_HUB_ADVERTISE_ADDR`; settings and chart test; keep the Service for the pod-IP-less local driver | 2 | `charts/huddle/templates/api.yaml`, `cmd/huddle-go/hub.go`, `settings/settings.go`, `deploy_api_test.go`, `docs/install.md` |
| P6 | Owner-scoped startup: label harness pods with the owner boot id; Cleanup and Sweep act only on dead or unlabelled owners; run periodically, not only at start; fence by generation bump | 5 | `server/sessionrun.go`, `harness/runtime/kube/kube.go`, `harness/runtime/runtime.go`, `harness/hub/hub.go`, `cmd/huddle-go/hub.go`, `db/query/`, tests with a fake clientset and two runners |
| P7a | Forwarding mechanism (built, IMM-3456: `Forwarder`, `ForwardRoutes`, `Forwarder.Forward`): resolve owner from the session row and replica table, reverse proxy with `X-Huddle-Hop`, headless Service and an API-to-API network policy rule, one route converted (send message) | 3 | `server/forward.go` (new), `server/router.go`, `charts/huddle/templates/api.yaml`, `charts/huddle-platform/` policy if needed, tests |
| P7b | Convert the remaining `activeSession` callers that answer 409 "another server" (stop, cancel, permission and question answers, compact, delete, goal, mode, agent dismiss) and the single session read | 5 | `server/requestpatch.go`, `sessioncancelturn.go`, `sessionpermissions.go`, `sessionquestions.go`, `sessioncompact.go`, `sessiondelete.go`, `sessiongoal.go`, `sessionagentdismiss.go`, `permissionrules.go`, `sessions.go`, tests |
| P8 | Leader lock helper: `pg_try_advisory_lock` on a dedicated connection, standby retry every 15 seconds, lock lost on connection loss | 2 | `db/leader.go` (new), `db/backfill.go` (reuse), tests |
| P9 | Session shell on cluster state: caps under an advisory lock from the pod list, `last-attached` annotation, adoption as a read, reaping by the leader, displacement by NOTIFY, socket heartbeat | 5 | `harness/runtime/kube/shell.go`, `harness/runtime/kube/shellplace.go`, `server/sessionshell.go`, `cmd/huddle-go/shellpods.go`, `cmd/huddle-go/hub.go`, tests |
| P10 | Per-volume broker manager on cluster state, same shape as P9 | 3 | `files/volumepods/manager.go`, `files/volumepods/place.go`, `cmd/huddle-go/volumepods.go`, tests |
| P11 | Provider slots in Postgres: holds table, grant under a per-provider advisory lock, ordering by `granted_at`, NOTIFY and poll wake, dead-owner holds swept | 5 | `server/providerslots.go`, `db/migrations/`, `db/query/`, `server/sessionrun.go`, tests |
| P12 | Counters and markers in the database: dispatch fan-out, depth and per-project caps from the sessions table, `deleting_at` on projects, repo sweep refuses a session owned by a live replica | 3 | `server/sessiondispatch.go`, `server/sessionrun.go`, `server/sessionrepossweep.go`, `db/migrations/`, tests |
| P13 | Workflow engine ownership: lease on `workflow_runs`, claim on `Begin`, gate answers and cancels forwarded to the owner, tree semaphore counted from the database | 5 | `server/workflow_engine.go`, `server/workflow_childruns.go`, `server/workflow_gates.go`, `server/workflow_runs.go`, `db/migrations/`, tests |
| P14 | Claude sign-in single flight in the database, status and cancel forwarded to the owner | 2 | `server/claudelogin.go`, `db/query/`, tests |
| P15 | Read core's migrator for a lock; test two processes migrating one database; wrap in an advisory lock if absent | 1 | `db/db.go`, `db/migrations_test.go` |
| P16 | `TestBackgroundLoopsDeclareReplicaSafety`: every ticker or `go func` loop in `server/`, `cmd/huddle-go/`, `files/`, `harness/runtime/` carries a `replica-safe:` or `leader:` marker comment; the register for IMM-3440 and later jobs | 2 | `server/replica_loops_test.go` (new), the loops' comments |
| P17 | Lift the chart guards and set `api.replicas: 2` in dev only; keep the guard messages for any future non-replica-safe flag | 2 | `charts/huddle/templates/api.yaml`, `charts/huddle/values.yaml`, `charts/huddle/values-dev.yaml`, `deploy_session_shell_test.go`, `deploy_files_broker_test.go`, `chart_huddle_test.go` |
| P18 | Docs sweep: every "one replica" statement, per-replica limits (A24), install and cutover notes, ADR notes | 1 | `docs/install.md`, `docs/deploy-config.md`, `docs/request-queue.md`, `docs/sessions.md`, `docs/files-broker.md`, `docs/cutover.md`, `docs/adr/0004-organization-integrations.md`, `docs/adr/0005-workflow-composition.md`, `llms.txt` |
| P19 | PodDisruptionBudget, hostname anti-affinity, termination grace for the run drain | 2 | `charts/huddle/templates/api.yaml`, `charts/huddle/values.yaml`, `chart_huddle_test.go` |
| P20 | Dev soak: two replicas, a running session on each, restart one, kill one, send to the wrong replica, shell on each, check caps and slots; script and a short report; connection budget check | 2 | `scripts/soak-replicas.sh` (new), `docs/design/multiple-replicas.md` (status), `docs/install.md` |

Total 64 points over 22 rows (IMM-3449 counted at 3). Order: P1 and P15, then P2 with IMM-3449, P3 and P4, then P5 and P6, P7a and P7b, P8 to P10, P11 to P14, P16 and P19, then P17 and P20 last, P18 with P17.

Dependencies: P3, P4 and IMM-3449 need P2. P6 and P7 need P1. P9 and P10 need P8. P13 and P14 need P7a. P17 needs everything above it.

## 7. Open questions

1. **Forwarding or ingress affinity for run requests?** Recommend **forwarding** (part 1c): works for every route including SSE, survives a pod loss, no ingress annotation per path. Cost: one internal hop and a headless Service.
2. **Postgres or Redis for exact counters?** Recommend **Postgres**: Redis is a single non-persistent pod and a new dependency for the turn start path.
3. **Lease length.** Recommend 30 seconds (3 missed heartbeats). A shorter lease interrupts sessions on a slow database; a longer one leaves a dead replica's agents running unattended.
4. **Is an interrupted session on replica loss acceptable?** Recommend **yes**: it matches a crash today and a rollout, and the session resumes on the next message.
5. **Prod after dev soak.** Recommend a separate owner decision after P20; this plan stops at dev.
6. **Per-process limits (A24).** Recommend accepting "per replica" for the image proxy and stream caps and saying so in the docs.

## 8. Dev soak (P20, IMM-3470)

`scripts/soak-replicas.sh` is the P20 soak. Run it against **dev only**, once dev has two API replicas (after P17). It refuses a namespace, URL, project or kube context that looks like prod, and it never prints the token.

```sh
export SOAK_TOKEN=...   # a Huddle API token that can start sessions in the project
scripts/soak-replicas.sh --url https://<dev api> --token-env SOAK_TOKEN \
    --namespace <dev namespace> --project <project id or slug> \
    [--agents-namespace <dev>-agents] [--db-pod <postgres pod>] [--pool-size 10] \
    [--provider NAME --model MODEL]   # SOAK_PROVIDER_SLOT_LIMIT=N also runs the slots check
```

It needs `kubectl` access to the namespace (pods, port-forward, exec, delete pod), `curl` and `python3`. Each check prints PASS, FAIL or SKIP with evidence; it exits 1 on any FAIL. It deletes one API pod (not `rollout restart`), so run it when dev can lose a replica for a minute.

Checks: both replicas in `api_replicas`; a session owned by each replica; a message sent to the wrong replica is forwarded (2xx, owner unchanged); a shell on each replica and the per-user shell cap held across replicas (SKIP when the shell is off); provider slots across replicas (SKIP until `SOAK_PROVIDER_SLOT_LIMIT` is set, and per replica until IMM-3461); delete one pod: the other replica's session is untouched, the deleted one's is `interrupted` within 50 seconds and resumes on the next message; Postgres connections stay within budget.

**Connection budget:** `replicas x (pool size + 2) + 5`, never above 80 percent of `max_connections` (the `+ 2` is the LISTEN connection and the leader lock connection of risk 5; `+ 5` is operator headroom). `--pool-size` is the API's pool maximum, 10 by default: set it to the real value from the chart.

Results (fill in per run):

| Date | Commit | Replicas | Registered | Per-replica sessions | Wrong-replica forward | Shells | Slots | Pod loss: survivor | Pod loss: interrupted (s) | Resume | Connections (now / budget / max) | Notes |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| | | | | | | | | | | | | |
