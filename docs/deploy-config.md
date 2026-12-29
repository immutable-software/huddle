# Deploy-time configuration (IMM-2829)

This repository names no real registry, node address, admin account or
project namespace.

**Dev deploys through ArgoCD (IMM-3126).** Woodpecker publishes both Helm charts
on every push to `main` (see "Chart publishing" below). The homelab repo's Argo
Applications install them: `huddle-dev` follows `huddle` `0.*` with auto-sync,
`huddle-platform-dev` follows `huddle-platform` and is synced by hand. The
environment's real addresses are not in this repository: they are the Application's
`helm.valuesObject`, layered over the documentation-range values in
`charts/<chart>/values-dev.yaml` and `values-prod.yaml`. `docs/install.md` lists
which values an installer must set. There is no `deploy-dev` step.

**Prod deploys through ArgoCD too** (IMM-3138: its version pins are in this repository, moved by a manual pipeline; see "Deploying prod"). There is no kubectl deploy path left:
no `deploy-dev` or `deploy-prod` step, no `scripts/render-deploy.sh`, no
deployer ServiceAccount or token, and no `huddle-go-image-digests` record. The
tests read what `helm template` renders from the charts (`chart_render_test.go`).

## Deploying prod (IMM-3138)

Prod is moved by a manual Woodpecker pipeline in this repository, not by a
homelab pull request. The prod version pins live here, on the `deploy` branch;
the Argo CD Applications stay in the homelab repo, so write access to this repo
can never widen what the restricted `huddle` and `huddle-platform` projects
allow (destinations, cluster scope, kinds).

**How it fits together**

- The homelab Applications `huddle-prod` and `huddle-platform-prod` take their
  source from this repo's `deploy` branch, paths `deploy/argocd/prod/huddle` and
  `deploy/argocd/prod/huddle-platform`. Each path is a wrapper chart (`Chart.yaml`
  plus `values-prod.yaml`) with one dependency: the published chart at one EXACT
  version from `oci://registry.registry.svc.cluster.local:5000/charts`. The
  dependency version is the prod pin. Argo CD v3.5.6 builds it with
  `helm dependency build --plain-http` because the registry's repository Secret
  sets `insecureOCIForceHttp`.
- `values-prod.yaml` in the pin path is `charts/<chart>/values-prod.yaml` of the
  commit that was deployed, nested under the chart name (a wrapper passes
  values to its dependency only under that key). The real addresses stay in the
  Applications' `helm.valuesObject` in the homelab repo, nested the same way.
- `huddle-platform-prod` and `huddle-prod` both auto-sync. The api refuses to
  serve until the platform ConfigMap reports a version at or above
  `platform.minVersion` and retries for about a minute, so the rollout converges
  whichever Application syncs first.
- Per-volume files broker pods are on in prod (IMM-3387): `filesBroker.perVolumePods:
  true` and `maxVolumePods: 4` in both prod values files (equal), with
  `api.replicas` 2 (owner decision after the dev soak, IMM-3470). Because both Applications auto-sync from `deploy`, the
  platform chart's `volume-broker-pods` admission policy and quota arrive with
  the API's `HUDDLE_FILES_VOLUME_POD_IMAGE`; the API retries until the platform
  version is new enough, and a pod start before the policy exists is refused
  (502) and works on the next browse. Dev leaves the flag off. After the
  deploy: open a longhorn volume in the Files tab, see a `fvol-*` broker pod
  start in `huddle-go-prod-agents`, and see it reaped after 5 minutes idle.
  Details and rollback: `docs/files-broker.md`, "Per-volume broker pods".
- `deploy` holds only those pin paths. A push to it triggers no pipeline: the
  workflow admits `push` on `main` and `manual` on `main` only.

**To deploy prod**

1. Merge to `main` and wait for the push pipeline to finish: its `publish-charts`
   step publishes the pair and records the commit in each packaged chart as the
   annotation `huddle-go/commit`.
2. In Woodpecker, open the repository, choose *Run pipeline*, branch `main`, and
   run it. Only the `bump-prod-pins` step runs. A person pressing that button is
   the prod gate.
3. The step resolves the newest published `huddle` and `huddle-platform`
   versions in this commit's `major.minor` series and requires their
   `huddle-go/commit` to equal the commit the pipeline runs on. It checks they
   exist in the registry, writes the pins and pushes one commit to `deploy`. If a
   version is missing or came from another commit it stops with a message and
   pushes nothing. If prod is already pinned to those versions it pushes nothing.
4. The `wait-prod-sync` step (IMM-3380) runs after `bump-prod-pins`, manual on
   `main` only. If step 3 pushed a commit, it asks Argo CD to refresh and sync
   `huddle-platform-prod`, then `huddle-prod`, to that exact `deploy` commit, and
   waits until each is Synced at that revision and Healthy with its operation
   finished (`scripts/wait-argocd-sync.sh`, 15 minutes per Application). On a
   sync error, a Degraded app or the timeout it fails and prints Argo's message
   and the unhealthy resources.
5. **A green manual pipeline now means prod has rolled**: both Applications are
   Synced at the pinned commit and Healthy. Before, it only meant the pins were
   pushed and Argo CD would pick them up on its next poll. Still check the site
   and the API afterwards.

`wait-prod-sync` skips with one line and exits 0 while the secret
`argocd_prod_sync_token` is unset, and when step 3 pushed nothing (it reads the
pushed sha from `.deploy-revision` in the workspace, which `bump-prod-pins`
writes only after a push). It never fails a deploy before the owner has set it
up. It calls the Argo CD REST API with curl and jq: `GET
/api/v1/applications/{name}?refresh=normal`, `POST
/api/v1/applications/{name}/sync` with the revision, and `GET
/api/v1/applications/{name}`, reading `status.sync.status`, `status.sync.revision`,
`status.health.status` and `status.operationState.phase`. The token is sent in a
curl config on stdin and is never printed. `ARGOCD_SERVER` is a plain
environment value in `.woodpecker.yml`, default
`http://argocd-server.argocd.svc.cluster.local` (the in-cluster Service; the
name is the Argo CD default and is **to confirm** against the homelab repo).

**Argo CD setup for `wait-prod-sync` (the repository owner, homelab repo)**

1. A local account with an API key and no login. In `argocd-cm`:

   ```yaml
   data:
     accounts.woodpecker-prod-sync: apiKey
   ```

2. RBAC that allows only `get` and `sync` on the two Applications. In
   `argocd-rbac-cm`, `policy.csv` (the Argo CD project is `huddle`; use the
   project names the Applications really have):

   ```csv
   p, woodpecker-prod-sync, applications, get, huddle-platform/huddle-platform-prod, allow
   p, woodpecker-prod-sync, applications, sync, huddle-platform/huddle-platform-prod, allow
   p, woodpecker-prod-sync, applications, get, huddle/huddle-prod, allow
   p, woodpecker-prod-sync, applications, sync, huddle/huddle-prod, allow
   ```

   Each line names `<Argo project>/<Application>`: `huddle-platform-prod` is in the
   `huddle-platform` project and `huddle-prod` in `huddle` (confirmed by the owner on
   2026-12-15). Check with `kubectl get application -n argocd <name> -o jsonpath='{.spec.project}'`.

   The account has no other rights (`policy.default` should stay empty or
   `role:readonly` at most, which grants no sync). Refresh uses `get`.
3. Generate the token: `argocd account generate-token --account
   woodpecker-prod-sync` (add `--expires-in` to rotate it).
4. In Woodpecker, add the repository secret `argocd_prod_sync_token` with that
   token, restricted to the `manual` event only, like `huddle_go_pins_app_*`.
   **The secret must exist:** Woodpecker refuses to compile a pipeline that
   names a missing secret, so without it the manual pipeline errors before any
   step runs (`secret "argocd_prod_sync_token" not found`, pipeline 372 on
   2026-12-15). To deploy without the Argo wait, set its value to `disabled`:
   the step then skips with one line.
5. Network: the step pod must reach `argocd-server` in the `argocd` namespace on
   port 80 (or 443 if you point `ARGOCD_SERVER` at https). If the cluster uses
   NetworkPolicies, allow egress from the Woodpecker step pods' namespace to
   `argocd-server`, and ingress to it from there. With the server running
   `--insecure` plain HTTP on 80 works; otherwise change `ARGOCD_SERVER`.

**Rollback**: run the manual pipeline with the variables `PIN_HUDDLE_VERSION` and
`PIN_PLATFORM_VERSION` set to previous exact versions (name both; each must
exist in the registry; ranges are refused). Migrations are
forward-only, so an older api against a newer schema is a risk a rollback does
not remove. The script's `values-prod.yaml` is still the one from the commit the
pipeline runs on, so for a rollback run it on the `main` commit of that version
(or edit `deploy` by hand in an emergency).

**One-time setup (the repository owner)**

1. Create the `deploy` branch with the pin paths: it must exist before the
   homelab Applications are changed. It is created from the output of
   `scripts/bump-prod-pins.sh` at the versions prod runs (it holds nothing else).
2. Use a GitHub App installed on the repository's owner with *Contents: read
   and write* on this repository (the project's App works; a dedicated App with
   only that permission, installed on this repository alone, is narrower).
   The step asks GitHub for a token limited to this one repository and to
   contents write, whatever else the App may do, and the token expires within
   an hour. A write deploy key is not used: an organization on GitHub's free
   plan cannot enable deploy keys.
3. In Woodpecker, add three repo secrets, event `manual` only (never `push` or
   `pull_request`): `huddle_go_pins_app_client_id` (the App's client ID),
   `huddle_go_pins_app_installation_id` (its installation ID on the owner) and
   `huddle_go_pins_app_key` (the App's private key, the whole PEM).
4. Optional: protect `deploy` against force pushes and deletion. Do not require
   pull requests on it: the pipeline pushes directly.

The token can push to any branch of this repository, including `main` if
`main` is not protected by a branch ruleset. Keep main's protection on, with
no bypass for the App; the step itself only ever pushes `HEAD:deploy`.

## Deploy-time values

Chart values replace the old `HUDDLE_*` variables: the registry, host, node
CIDRs, provider address, admin subject and attachment origins are the
Application's `helm.valuesObject` (`docs/install.md` lists them). The catalog
image list is `catalogImages` and the harness CLI image is `harnessCli.image` in
`charts/huddle/values.yaml`; `publish-charts` bakes in their digests.

The private provider allowlist is no longer a deploy-time value (IMM-3318): the
networks a provider's base URL may point into are an install-admin setting
(Settings, Providers, "Private provider networks"). `HUDDLE_PROVIDER_PRIVATE_CIDRS`
and `HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS` are deprecated but the chart still renders
them for this release: each seeds a never-set list once at startup, is logged as
deprecated, and is ignored afterwards. They will be removed from the chart in
IMM-3319 (P3) after this has been deployed. With
`egressProxy.enabled` the chart also gives the API `HUDDLE_EGRESS_PROXY_URL` and
`HUDDLE_EGRESS_PROXY_KEY` (the `secrets.egressProxy` Secret), and every provider
request the API makes goes through the proxy (`docs/egress-proxy.md`).

## Woodpecker repo secrets

Create each with the events in the last column, never `pull_request` (a fork's pull
request must not see them; `TestNoWoodpeckerPullRequestTrigger` pins that no
step runs on a PR).

| secret | variable | read by | events |
|---|---|---|---|
| `huddle_go_registry` | `REGISTRY` (`HUDDLE_REGISTRY`) | `build-api`, `build-ui`, `build-harness-claude`, `build-harness-cli`, `build-files`, `publish-charts` | push |
| `huddle_go_pins_app_client_id` | `PINS_APP_CLIENT_ID` | `bump-prod-pins` | manual |
| `huddle_go_pins_app_installation_id` | `PINS_APP_INSTALLATION_ID` | `bump-prod-pins` | manual |
| `huddle_go_pins_app_key` | `PINS_APP_KEY` | `bump-prod-pins` | manual |

Every other secret the old deploy steps read is read by no step now and can be
deleted in Woodpecker: `huddle_go_host_ip`, `huddle_go_node_cidrs`,
`huddle_go_provider_ip`, `huddle_go_admin_sub`, `huddle_go_attachment_origins`,
the dev and prod deployer and files-deployer tokens, and `huddle_go_deploy_key`
(the write deploy key `bump-prod-pins` used before the App token). Without the registry
secret a build step stops with `REGISTRY is empty or the placeholder unset`.

## Session and project volume storage class (IMM-3134)

Two settings choose the class of the volumes that hold session data. **From IMM-3151 they are seed only:** the first start copies them into the Volumes integration's `builtin` settings (Settings, Integrations, Volumes), which then win; edit them there, no deploy needed. A change applies to claims made after it.

- Project sessions claim: `api.volumes.sessionsStorageClass` (env `HUDDLE_VOLUMES_SESSIONS_STORAGE_CLASS`), default `longhorn`. Its access mode is `api.volumes.sessionsAccessMode` (env `HUDDLE_VOLUMES_SESSIONS_ACCESS_MODE`), default `ReadWriteMany` (Longhorn serves it through a share-manager pod over NFS, as it does the Claude auth volume), so a project's driver, coder and reviewer sessions can run on different nodes. `ReadWriteOnce` is allowed but attaches the volume to one node at a time.
- Session repository workspace (`session-<uuid>-repos`): `api.volumes.repoWorkspaceClass` and `repoWorkspaceSize` (env `HUDDLE_REPO_WORKSPACE_CLASS`, `HUDDLE_REPO_WORKSPACE_SIZE`), defaults `longhorn` and `10Gi`. The GitHub integration's global config values `repo_workspace_class` and `repo_workspace_size` win when set.
- Extra project volumes (`project-<uuid>-vol-<name>`): the classes a project may pick are the cluster's StorageClasses that the platform admits (`admittedStorageClasses`) and the global Volumes `classes` lists. `HUDDLE_VOLUMES_EXTRA_STORAGE_CLASSES` is retired and ignored with a startup warning.

Agent pod labels (IMM-3203): every agent pod carries `huddle-go/type=agent` and, when the chart value `environment` is set (env `HUDDLE_RUNTIME_KUBERNETES_ENV`), `huddle-go/env=<environment>`, so `kubectl get pods -A -l huddle-go/type=agent,huddle-go/env=prod` finds an install's agents across namespaces. `charts/huddle/values-dev.yaml` and `values-prod.yaml` set `dev` and `prod` (the prod wrapper chart on the `deploy` branch is generated from the latter at the next release); unset leaves `huddle-go/env` off. It must be a valid label value (63 characters or fewer, alphanumerics, `-`, `_`, `.`); the API refuses to start otherwise. Only pods carry the labels, not the claims. A claude-login pod (a subscription sign-in, not an agent) carries `huddle-go/type=login` instead, plus `huddle-go/env`; its Secret and NetworkPolicy carry no `huddle-go/type`, so `-l huddle-go/type=agent` never matches a sign-in.

Agent placement and memory (IMM-3205): agents grow to several GB, so on a mixed cluster they should sit on the large nodes. `api.agentPreferredNodes` (env `HUDDLE_RUNTIME_KUBERNETES_PREFERRED_NODES`) is a list of `key Operator v1,v2` terms separated by `;`, each a PREFERRED node affinity term of weight 100 on every agent and login pod (never required: with the large nodes down, agents still schedule on the rest). Dev and prod set `node.immutablesoftware.dev/class NotIn laptop`. IMM-3621: preferred was not enough (harnesses still landed on 12 GiB laptops and were evicted under node memory pressure), so `api.agentRequiredNodes` (env `HUDDLE_RUNTIME_KUBERNETES_REQUIRED_NODES`) adds the same terms as a REQUIRED affinity, and the request moved from 3Gi to 5Gi, near real use. The agents quota is 20 x 5Gi + 64Mi (102464Mi); a 60 GiB node holds about 10 harness requests at 5Gi (allocatable is a little under that). Deploy the platform chart (admission) before the api. `api.agentMemoryRequest` (env `HUDDLE_RUNTIME_KUBERNETES_MEMORY_REQUEST`) sets the memory request of every agent container (dev and prod: `5Gi` since IMM-3621, limit unchanged at `2Gi` driver default or the image's own) and is a floor under a per-image request (the image's `memory_request` resource override, IMM-2619): an image asking for less gets the floor, one asking for more keeps it, and the request never exceeds the limit. The login pod takes the affinity but keeps the driver's 512Mi request. Both are checked at API startup. A per-image override stored as data (for example a prod image with `memory_request` 1Gi) is therefore lifted to the floor without editing it.

Class notes: `fast` is node-local (local-path) and pins every pod that mounts the volume to one node. `nfs` is a network class with reclaim policy Retain. `longhorn` is a network class with reclaim policy Delete, not node-pinned (RWX through its share-manager); it must exist in the cluster (it is also the class the agents admission policy allows). Existing volumes keep their class and access mode (both are immutable on a claim); only new claims (new projects, new sessions) get the new default. The admission policies do not constrain the class or access mode of a sessions claim, so no platform chart change is needed for `ReadWriteMany` on `longhorn`.

### Replacing existing node-pinned claims

A project that was created before this change still has a `project-<uuid>-sessions` claim (and its sessions a `session-<uuid>-repos` claim) on the node-local class, so every session of it stays pinned to one node. Dev and prod data are disposable, so the claims are replaced, not migrated. With an admin kubeconfig:

```sh
KUBECONFIG=~/admin.conf scripts/owner/replace-node-pinned-sessions-claims.sh huddle-go-prod-agents
```

The script lists the `project-*-sessions` and `session-*-repos` claims whose StorageClass uses the `rancher.io/local-path` provisioner (read from the StorageClass, no name is hardcoded), skips any claim a pod mounts, shows the rest and asks before deleting. `-y` skips the question; with no terminal and no `-y` it prints the rerun command and exits nonzero. It touches no other claim. The next launch of each project or session recreates the claim on the configured class.

A session whose claim is replaced loses its SDK transcript (the conversation messages in the database are kept) and resumes fresh. Stop running sessions first: a mounted claim is skipped, and the script can be run again.

## Harness CLI image (IMM-3086)

`build-harness-cli` (after `build-harness-claude`, main push only) builds
`deploy/harness-cli.Dockerfile` and pushes `huddle-go-harness-cli:<commit>` to the
same registry, with no new secret. Its digest goes to `.harness-cli-image-digest`;
`publish-charts` bakes `huddle-go-harness-cli@sha256:...` into the chart's
`harnessCli.image.digest` default, which sets
`HUDDLE_RUNTIME_KUBERNETES_HARNESS_CLI_IMAGE`. The server does not read the setting yet (IMM-3087). See `docs/design/harness-cli.md`.

## Platform objects

The objects an admin used to apply by hand are the `huddle-platform` chart,
synced from Argo (`huddle-platform-dev`, `huddle-platform-prod`).

The catalog images' `build.sh` and `buildkitd.toml` live in huddle-containers
(IMM-3091).

## API settings left at their default

Not every setting is a placeholder: a setting the manifests do not set takes its default from `settings/settings.go`, and `settings/settings_test.go` counts the keys. These are worth knowing when tuning an install:

| variable | default | meaning |
|---|---|---|
| `HUDDLE_SESSION_IDLE_RELEASE` | `30m` (chart `api.sessionIdleRelease`) | how long a session may sit idle before its harness pod is released (IMM-3641, `docs/sessions.md`): it ends `idle` with `end_reason` `idle_release` and the next message starts a fresh pod; never while a turn, a held prompt, a sub-agent or a shell is live; a Go duration, `0` disables. |
| `HUDDLE_SESSION_TRANSCRIPT_RETENTION` | `168h` (chart `api.sessionTranscriptRetention`) | how long a session may go unwritten before its Claude transcript file is removed from the project's sessions volume (IMM-3675, `docs/sessions.md`): the next launch in the project removes it, a resumed session keeps its stored events but starts a new agent memory; a Go duration, `0` keeps idle transcripts. A deleted session's transcript is removed regardless. |
| `HUDDLE_SESSIONS_CHILD_RETENTION` | `1h` | how long an ended (stopped or failed) sub-agent session is kept before the child sweep deletes it with its messages and events (IMM-3115, `docs/sessions.md`); a Go duration, `0` keeps them for good, negative is refused at start. Top-level sessions are never deleted by it. |
| `HUDDLE_NOTIFICATIONS_CLOSED_RETENTION` | `720h` (30 days) | how long after a notification is dismissed or resolved it is deleted by the hourly retention sweep (IMM-3440, `docs/design/notifications.md` section 5); a Go duration, `0` switches this rule off. |
| `HUDDLE_NOTIFICATIONS_READ_RETENTION` | `2160h` (90 days) | how long after an unresolved notification is read it is deleted (IMM-3440); a Go duration, `0` switches this rule off. |
| `HUDDLE_NOTIFICATIONS_CREATED_RETENTION` | `4320h` (180 days) | how long after it was created a notification is deleted whatever its state (IMM-3440); a Go duration, `0` switches this rule off. |
| `HUDDLE_NOTIFICATIONS_ROW_CAP` | `200` | most notifications one person keeps; over it the read ones go first, oldest first (IMM-3440); `0` keeps any number. |

## Chart publishing (IMM-3121)

Every push to `main` publishes both Helm charts, `huddle-platform` and `huddle`,
to the in-cluster OCI registry at `oci://registry.registry.svc.cluster.local:5000/charts`
(plain HTTP). The `publish-charts` Woodpecker step runs `scripts/publish-charts.sh`.

- **Versions** are `<major>.<minor>.<pipeline number>`, with major and minor read
  from each chart's own `Chart.yaml`. The pipeline number only grows, so the version
  needs no stored state, and a `platform.minVersion` comparison keeps working.
- **Digests are defaults.** The script writes each image digest the same pipeline
  built (api, ui, both harness images, the files broker, and the catalog images
  resolved from the registry's `:main` tags) into the packaged copy of
  `charts/huddle/values.yaml`. Installing a published `huddle` version with no
  overrides runs exactly the images built with it. The checkout is never edited, and
  the step fails if a digest is not `sha256:` plus 64 hex or any `set-by-pipeline`
  placeholder is left.
- **Published versions are immutable.** A re-run that finds its version already
  in the registry leaves it alone.
- **Dev follows it.** `huddle-dev` tracks `huddle` `0.*` with auto-sync, so a
  merge to `main` reaches dev when the pipeline publishes. `huddle-platform-dev`
  is synced by a human.
- **Prod never publishes.** Prod moves by the manual `bump-prod-pins` pipeline,
  which changes the pinned chart versions on the `deploy` branch (see "Deploying
  prod"). Each packaged chart carries the annotation `huddle-go/commit`, the
  commit it was built from, which that step checks.
- **List what is published:** `curl http://registry.registry.svc.cluster.local:5000/v2/charts/huddle/tags/list`
  (and `.../charts/huddle-platform/tags/list`) from inside the cluster.

The `chart-install` job in `.github/workflows/pr.yml` (`scripts/ci-kind-install.sh`)
installs both charts into an empty kind cluster with test values.

## A push to main cancels the running main pipeline

The Woodpecker repository setting *Cancel previous pipelines* (`cancel_previous_pipeline_events`) lists `push` and `pull_request` (2026-12-16, owner's decision, reverting the 2026-12-14 setting of `pull_request` only). A push to `main` cancels the main pipeline still running for the commit before it, so only the newest commit's pipeline finishes. Trade-off: merges in quick succession cancel every pipeline but the last before it reaches `publish-charts` (as pipelines 334 to 336 did), so nothing is published until the merges pause long enough for one pipeline to finish. The setting lives in Woodpecker, not in this repository: read or change it in the repository settings, or with `GET`/`PATCH /api/repos/<id>`.

## Session repository workspaces (IMM-3136)

A session's repository workspace (`/repos`, the claim `session-<uuid>-repos`, `10Gi` by default) counts against the `harness` ResourceQuota (`requests.storage`) of the agents namespace. It used to live until the session row was deleted, so stopped, failed and abandoned sessions filled the quota and new sessions launched without `/repos`. A sweep now releases workspaces nothing uses:

| variable | default | meaning |
|---|---|---|
| `HUDDLE_SESSIONS_REPOS_RETENTION` | `24h` | how long a session may go unused (its `updated_at`) before the sweep, every 5 minutes, deletes its workspace claim; a Go duration, `0` turns the sweep off (claims then live until the session is deleted), negative is refused at start |

- A stopped or failed session's workspace goes after 10 minutes, not the retention: it ended for good. Idle, interrupted, queued, running and waiting sessions are held to the retention alone.
- A claim is never deleted while a pod in the agents namespace mounts it, while the session has a run or a live harness, while a resume is starting, or once it is terminating.
- The session row stays. It is marked released (`session_repos_released`), the session view says so, and a resume makes a new claim and clones afresh. **Work in the workspace that was not pushed is lost**: lower the retention only with that in mind, and tell people to push.
- When the quota is already full at launch, the session stores a `repo_workspace_quota` notice naming the quota (`harness`, `requests.storage`) and the retention, and the launch goes ahead without `/repos`.

## Not covered

`settings.DefaultKubeImageRepo` is now `registry.example.com:30500/...`, a
neutral default; the manifests always set `HUDDLE_RUNTIME_KUBERNETES_IMAGE_REPO`.
`.copier-answers.yml` holds a neutral registry: nothing reads it at build or
deploy time (only `copier update`, which `scripts/copier-update.sh` runs with
`deploy/dev` and `deploy/prod` excluded).
