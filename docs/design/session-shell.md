# Session shell (IMM-3396)

Design, 2026-12-15. A terminal button in the session header opens a shell in the agent's working directory with the agent's environment. Fixed by the owner (IMM-3396 comments, 2026-12-15): a **separate shell pod sharing the session's volumes**; the **same secrets, Kubernetes identity and egress** as the agent; a **new permission, project owners first, delegable by owners**; **xterm.js 6.0.0 with WebGL** (`docs/design/web-terminals.md`). Everything else below is a recommendation.

**Status (2026-12-15).** Plan row 5 (IMM-3406) is built, off by default in dev and prod: the admission policy, the harness-pods skip, the shell NetworkPolicy shape, the apiserver CiliumNetworkPolicy selector, the quota and the single-replica guard, behind `sessionShell.enabled` in both charts (`docs/harness-runtime-kubernetes.md`, "Session shell pods"). The flag is `sessionShell.enabled`, not `shell.enabled`; the init container's image is `<registry>/huddle-go-shell` by digest; the shell container may request at most 100m and 256Mi.

**Status (2026-12-26).** On in dev (IMM-3410) and in prod (owner decision 2026-12-26): `sessionShell.enabled: true`, `maxShells: 4` in both charts' `values-prod.yaml`. Prod takes it at the next manual prod deploy.

## 1. The shell pod

**Image.** (a) The session's own image, so `kubectl`, `aws` and `git` are the agent's; or (b) a slim image, which lacks the agent's tools and defeats the use case. **Recommend (a)**, with the PTY server added as `harness-cli` is (IMM-3088): an init container from our image by digest copies a static `huddle-shell` into a read-only `emptyDir` at `/shell`, the command. Any catalog image works unchanged.

**Volumes**, the agent pod's set:

| mount | claim | shell |
|---|---|---|
| `/workspace` | `project-<id>-files` | yes |
| `/sessions` | `project-<id>-sessions` | yes; `HOME=/sessions/home` as the agent, so config the agent wrote (`~/.aws`, `~/.kube`) is there |
| `/repos` | `session-<id>-repos` (RWO) | yes, see placement below |
| `/mnt/<name>` | `project-<id>-vol-<name>` | yes, read-only where the agent's is |
| `claude-auth-<sub>` | subscription credential | **no**: it is one person's, not the project's |
| `/tmp` | emptyDir 256Mi | yes |

Working directory: the session's (the harness's cwd, `/repos/<repo>` or `/workspace`).

**Parity with the agent pod.**

- **Env and secrets.** Built by the launch planner with a new `shell` launch kind, not copied from the agent's Secret: the project secrets (`ProjectSecretAPI.LaunchEnv`), the GitHub installation token (`withGitHubAccess`, minted at open, one hour), the session ids and mounts (`HUDDLE_SESSION_ID`, `HUDDLE_VOLUME_MOUNTS`, `HUDDLE_REPO_CLONES`). **Left out on purpose:** the provider credential (`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`), `HUDDLE_HUB_TOKEN`, the egress proxy token, and the model and profile names. These are the harness's control credentials, not the project's; with them a shell could pose as the harness or spend the organization's provider. The values reach the pod through its own immutable Secret `shell-<hash>` by `envFrom`, the harness rule.
- **ServiceAccount.** `proj-<project id>`, `automountServiceAccountToken: false` and the same explicit projected `kube-api-access` volume (one hour, kubelet-rotated). Cluster audit tells the two apart: a bound token carries the pod name, `shell-...` against `harness-...`.
- **NetworkPolicy.** Built by the driver's function for the launch, so the project's allow-list, internet toggle, custom CIDRs, LAN relays and floor grants are identical. Differences: no hub rule and no provider or proxy rule (the shell has no token for either), and one **ingress** rule: the API's pods on the PTY port. The Cilium apiserver policy (`agents-apiserver-cnp.yaml`) selects `component=harness` today; it gains the shell component.
- **Pod security.** The harness's exactly: uid and gid 10001 (`fsGroup`, `OnRootMismatch`), `runAsNonRoot`, read-only root, no privilege escalation, `drop: [ALL]`, seccomp `RuntimeDefault`, `enableServiceLinks: false`, no host namespaces. No root, so no `sudo` or package installs, as for the agent.
- **Resources.** Requests 100m and 256Mi (so a shell costs little quota), limits the agent's (2 CPU, 2Gi) so a build behaves as it would for the agent.

**Lifecycle.**

- **One pod per user per session**, named `shell-<20 hex of sha256(session id / user id)>`. The name is the lock, as `fvol-` pods (`docs/files-broker.md`). Not shared: each person's commands stay theirs in the audit, and nobody types into another's shell.
- **Started on open** (first connect, 503 "starting, retry" until Ready, 90 seconds at most), **kept while a socket is attached**, kept **10 minutes after the last socket closes** so a phone reconnect lands in the same shell, and **deleted after 8 hours** whatever happens. Also deleted when the session or project is deleted, or the opener loses the permission (below).
- **The session need not be running:** a stopped or failed session is where a person most wants to look. Opening never starts the agent, and Stop leaves the shell.
- **Placement (`/repos` is ReadWriteOnce).** With the agent pod up, the shell gets required affinity to its node (the broker's shape). With none, it schedules freely and a later launch gets *preferred* affinity to the shell's node (all harness admission allows). If the agent still lands elsewhere, the launch closes the shell with "the agent started on another node", as `ReleaseClaims` does for brokers.
- **Caps.** `HUDDLE_SHELL_MAX` live shells (default 4, the platform quota raised by 4 pods and their requests), at most 2 per user. Over the cap: 503 with a reason.
- **One API replica for now.** The shell pods' idle times, caps and adoption are still in one process: the per-volume brokers moved to cluster state (IMM-3460), the shell moves in IMM-3459 (in progress). The chart refuses `sessionShell.enabled` with `api.replicas` above 1 until IMM-3467 lifts the guard. Startup adopts existing shell pods with a fresh idle clock.

**Admission.** Following the broker precedent:

- The `harness-pods` policy gains a skip condition for `app.kubernetes.io/component=session-shell`.
- A new `<prefix>-session-shell-pods` policy requires: the labels `component=session-shell`, `huddle-go/project`, `huddle-go/session` and `huddle-go/shell` (the 20 hex) and the name `shell-<that>`. The image is an allowed harness repository or catalog image by digest, with exactly one init container, `shell-server`, from the shell image by digest. The command is `/shell/huddle-shell` only, with `/shell` a read-only emptyDir mount. Claims are only the project's files, sessions and `vol-*` claims and that session's `repos` claim, never `claude-auth-*`. `envFrom` is exactly the Secret named as the pod, with no `valueFrom`. The ServiceAccount is `proj-<project label>` with the `kube-api-access` volume. Every security field is as above, and node affinity is at most one required hostname term.
- The NetworkPolicy policy admits `shell-<hash>` policies with the harness egress shapes and exactly one ingress rule (API pods, one TCP port).
- Rendered only with the flag on, so with it off the policies are byte for byte as before. Deploy tests mirror `deploy_volume_broker_test.go`.
- RBAC: none new (pods, secrets and networkpolicies are already the API's).

## 2. Transport

Options for the API's hop to the pod:

- **(a) `pods/exec` or `pods/attach`.** A new verb on every pod of the namespace, agents included: RBAC cannot narrow it by label and a CONNECT admission check sees only the name, so a bug or a stolen API token execs into any agent. Every byte also crosses the apiserver.
- **(b) A PTY server in the shell pod**, reached by pod IP with a per-pod bearer token, as per-volume brokers are reached. No new verb.

**Recommend (b).** `cmd/huddle-shell`, a small static Go binary (`creack/pty`): it listens on 7681 and takes one WebSocket at a time with `Authorization: Bearer <token>` (constant-time compare). It starts the image's login shell (`bash -l`, else `sh`) in a PTY and removes its own token from the child's environment. The token is 32 random bytes the API makes per pod and keeps in memory and in the pod's Secret. A new attach replaces the old one. The server exits on its own after the idle TTL as a backstop.

**Browser to API.** `GET /api/v1/projects/{projectID}/sessions/{sessionID}/shell`, a WebSocket upgrade:

- **Auth:** the signed-in cookie session (SameSite=Lax), an `Origin` check against the app's origin, and the permission check below. Every token kind (project, organization, install, personal) gets 403 before any work. The check is repeated every 60 seconds while open; a failure closes with reason `revoked` and deletes the pod.
- **Frames:** binary frames carry terminal bytes both ways. Text frames carry JSON control: `resize {cols, rows}` (to `TIOCSWINSZ`), `ping`/`pong`, and from the server `status {state: starting|ready|closed, reason}`.
- **Keepalive:** a WebSocket ping every 25 seconds, closed after two missed.
- **Reconnect:** client backoff 1, 2, 4, up to 15 seconds while the shell lives. The PTY server replays a 256 KiB ring of recent output on attach; the client then sends its size, so full-screen programs redraw.
- **Backpressure:** the PTY is read only as fast as the WebSocket drains (the API copies without buffering beyond 64 KiB). The client uses xterm.js's `write(data, callback)` watermarks and sends `pause` and `resume` frames, which stop the PTY reader, so `cat` of a huge file cannot grow memory anywhere.
- **Limits:** input frames at most 64 KiB, output rate at most 4 MiB/s per shell, one socket per shell, the shell caps above.
- **Ingress:** the UI nginx and the ingress must pass `Upgrade` and allow long reads on this one path (unverified for the current configs).

## 3. Permission

- **Name:** `SessionShell: Open`, a new resource with one new verb, `Open`.
- **Role:** a new narrow project role, **Shell User**, holding only `SessionShell: Open`, like Secrets Manager. Project Manager inherits it:

```
Contributor  Secrets Manager  Shell User
      \            |            /
             Project Manager
                   |
          Organization Manager ...
```

- **"Project owners":** in Huddle's graph that is the **Project Manager and every role above it** (Organization Manager, Admin, Owner), the reading the archive rule already uses (`docs/roles.md`, IMM-3326).
- **Delegation:** an Organization Admin or Owner binds Shell User to a member for one project (or the organization) through the existing `POST /api/v1/orgs/{orgID}/bindings`, which checks `RoleBindings: Create` and `CanGrant` (they hold `SessionShell: Open` through Project Manager). No new route. A Project Manager holds no `RoleBindings: Create`, so it cannot delegate (open question 1).
- **Participants:** opening also needs `AgentConversations: Read`, and the session's write rule: the starter, a joined participant, or a holder of `AgentConversations: Delete`. A delegated Shell User who is not in a session cannot open its shell. A token-started session has no participants, so only a Project Manager and above can open its shell.
- **Tokens: never.** `SessionShell` is in no token role and not in any custom token allow-list, and the handler refuses every token kind even where a guard would pass. Tests pin all three.
- **The global Admin** does not hold it and reads no content. Only an Admin bound in an organization with a role that carries it may open shells there, as any member.

## 4. Secret visibility

`docs/roles.md` says "No role can read secret values - this is intentional... their values only ever reach agents". The shell breaks that by design. The honest framing: no **API route** returns a value, but a Contributor who can answer prompts can already ask the agent to print one (the scrubber hides only what the agent's output carries). The shell makes reading deliberate and direct, for the people who hold the new permission.

Changes:

1. `docs/roles.md`: the paragraph becomes "No API route returns a secret value. Values reach the project's agents, and the session shell (IMM-3396): `SessionShell: Open`, a Shell User's and so a Project Manager's and every role above one, starts a shell whose environment holds every project secret. Grant Shell User only to people trusted with the project's secrets and its Kubernetes and egress access." Plus a `## Shell User (project scope)` section with `- SessionShell: Open`, the Project Manager line "Everything a Contributor, a Secrets Manager and a Shell User have", the graph, and `Open` added to the verbs paragraph.
2. `roles/roles.go`: the role, the inheritance, `{Name: "SessionShell", Verbs: {"Open"}}` in `Resources()`. `TestRolesMatchDocs` then passes with both edited together. Its verb-exception table gains `"SessionShell": "Open"`.
3. New tests: only Shell User and its inheritors hold it; no token role does; the custom token allow-lists refuse it; the Admin's global set lacks it.
4. ADR 0002 (row "Secrets in the role graph", section 4), the project Secrets tab text, and any UI copy that says values are never shown: a sentence pointing at the shell.

**No acknowledgement (owner decision, 2026-12-15).** Opening a shell shows no warning or confirmation: the shell having the agent's credentials is the point of the feature. Opens and closes are audited (section 5).

## 5. Audit

`project_audit_events`, kind `session_shell`, readable by members with `Projects: Read` like the other kinds:

- `open`: actor, session, pod name, client (phone or desktop from the user agent).
- `close`: duration, bytes in, bytes out, reconnects, and the reason: `client`, `idle`, `max_age`, `revoked`, `session_deleted`, `displaced`, `pod_failed` or `api_restart`.

Reattaches are counted on the close, not audited one by one.

**Keystrokes: recommend no.** People paste secrets and passwords into shells, so a recording is a new store of exactly what Huddle keeps out of its database, needing its own retention and access rules, and a script file defeats it anyway. Kubernetes actions are in the cluster audit under the shell pod's name.

## 6. UI

- **Button:** a terminal glyph in `SessionBarActions` beside Stream and Files (IMM-3358), labelled Shell above phone width. It shows only where `projectAccess(me)` reports `SessionShell: Open` for the project and the caller may write to the session. It also needs `GET /api/v1/me` to report `session_shell_enabled: true` (IMM-3489: the server has `sessionShell.enabled`); where it is off or absent the button is hidden, a `tab=shell` URL falls back to the stream, and a client whose first socket closes without opening probes the route once and, on a 404, ends closed with "Shells are not enabled on this server" instead of reconnecting.
- **Panel:** `tab=shell` in the URL (`selectedTab` gains `shell`), drawn full height in Home's main pane with no breadcrumb, heading or intro (the Home no-chrome rule). The terminal fills it and a one-line status shows starting, connected, reconnecting or closed with the reason.
- **First open:** connects at once (no acknowledgement). Leaving the tab keeps the socket for the TTL; Close shell deletes the pod.
- **Phone key bar** above the soft keyboard: Esc, Ctrl (sticky, one key), Tab, the four arrows, `|`, `~` and `/`. The terminal is sized to `visualViewport`, so the keyboard does not cover the prompt.
- **xterm.js 6.0.0:** `@xterm/addon-webgl` (DOM fallback on context loss), `addon-fit` with a `ResizeObserver`, `addon-unicode11`, `addon-web-links` (links open in a new tab) and `addon-clipboard` for OSC 52 copy. Copy and paste go through Ctrl-Shift-C and V, plus a long-press menu on phones. Lazy-loaded, about 122 KiB gzip, on the shell tab only. No CSP change: the WebGL renderer runs under the app's policy.

## 7. Plan

| # | issue | size | files |
|---|---|---|---|
| 1 | Role: `SessionShell: Open`, Shell User, Project Manager inherits it; docs and tests (section 4) | 2 | `roles/roles.go`, `roles/roles_test.go`, `docs/roles.md`, `docs/organizations.md`, `server/tokens*.go` allow-list tests, ADR 0002 |
| 2 | `cmd/huddle-shell` PTY server, its image and init-container copy | 3 | `cmd/huddle-shell/`, `Dockerfile.shell`, CI build steps |
| 3 | Shell env from the planner (`shell` kind, the excluded names) | 2 | `server/harnessplan*.go`, `server/sessionrun.go`, tests |
| 4 | Shell pod manager: build, place, adopt, reap, caps; the driver's pod and NetworkPolicy builders | 5 | `harness/runtime/kube/shell.go`, `files/volumepods` (shared pieces), tests |
| 5 | Admission, NetworkPolicy shape, apiserver CNP selector, quota, flag and chart guard | 3 | `charts/huddle-platform/templates/agents-policy.yaml`, `agents-apiserver-cnp.yaml`, `agents-namespace.yaml`, `charts/huddle/`, `deploy_session_shell_test.go` |
| 6 | WebSocket route: auth, origin, re-check, relay, backpressure, limits, audit | 5 | `server/sessionshell.go`, `cmd/huddle-go/routes.go`, `server/sessionsalias.go`, `docs/sessions.md` |
| 8 | UI: button, `tab=shell`, panel, terminal, reconnect, flow control | 5 | `ui/src/lib/components/sessions/SessionBarActions.svelte`, `ui/src/lib/sessions.ts`, `ui/src/routes/+page.svelte`, `ui/src/lib/components/SessionShell.svelte` |
| 9 | UI: phone key bar, `visualViewport`, copy and paste | 3 | `SessionShell.svelte`, `ShellKeyBar.svelte` |
| 10 | Ingress and nginx WebSocket config; enable in dev, then prod | 2 | `deploy/ui-nginx.conf`, `charts/huddle/templates/ingress*.yaml`, `values-*.yaml` |
| 11 | Remove `/lab/terminals`, `ghostty-web`, `@wterm/*` and the lab CSP | 2 | `ui/src/routes/lab/terminals/`, `ui/src/lib/lab/`, `ui/package.json`, `deploy/ui-lab-headers.conf`, `deploy/ui-nginx.conf`, `ui_csp_test.go`, `docs/design/web-terminals.md` |

Order: 1 and 2 first, then 3 to 7, then 8 to 10, and 11 last.

## 8. Open questions

1. **May a Project Manager delegate Shell User?** Decided (owner, 2026-12-15): **anyone holding `SessionShell: Open` may grant Shell User** in that project (a `CanGrant` rule on the shell permission, so a Project Manager can, and so can a delegated Shell User).
2. **"Project owners":** Decided: **Project Manager and above.**
3. ~~The acknowledgement~~ Decided: none (owner, 2026-12-15).
4. **Shell of a stopped session:** Decided: **allowed**, never starting the agent.
5. **Kill the shell when the agent starts on another node?** Decided: **yes, with a reason**, as for brokers.
6. **Limits:** Decided: 4 live shells, 2 per user, 10 minutes idle, 8 hours at most.
7. **Subscription credential:** **recommend never mounted**, even for the subscription's owner.
