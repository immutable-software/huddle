# Splitting the product from its homelab install (IMM-3731, epic IMM-3730)

Status: design, 2026-12-31. Nothing is built or moved. Owner review before any
child below starts. The private repo `immutable-software/huddle-install` does not
exist yet (the GitHub App cannot create repositories: 403), so step 0 of the
cutover is the owner's.

## 1. Problem and goal

`immutable-software/huddle` holds both Huddle the product and how the owner runs
it at home. Tuning the cluster (node classes, agent memory, replicas, CI requests)
is a product change, and product tests pin the owner's settings ("prod agents
quota is 29 pods", "shells on in prod"). IMM-3728 and PRs #515, #555 and #558 were
cluster capacity fixes that had to go through product review and product CI.

Goal:

1. The product repo ships charts with neutral, documented defaults, no environment
   files, and tests that check chart behaviour for given values (fixtures).
2. `huddle-install` (private) holds every install-specific value, the sealed
   secrets, the prod version pins and the manual prod promotion pipeline.
3. The homelab Argo Applications read `huddle-install`. CI stays in the product
   repo.

Not in scope: changing the charts' behaviour, the registry, or Argo's projects.

Sources read: `docs/deploy-config.md`, `docs/install.md`, `.woodpecker.yml`,
`charts/*/values*.yaml`, `deploy/{dev,prod}/`, the env-reading Go tests,
`scripts/bump-prod-pins.sh`, `scripts/ci-kind-install.sh`. **Not read:** the
homelab deploy guide (`andrewmyhre/homelab` `docs/agents/deploying-project-apps.md`)
returned 404 to an unauthenticated fetch, and this session's GitHub token could not
read it either. The homelab Applications' current YAML was not read. Where this
design depends on them it says "to confirm". Per the org rules, the new repo
follows the deploy-guide rules: no namespaces, roles or ArgoCD Applications created
by the repo, new environments and agent access requested through
`k8s-apps/projects/values.yaml` in homelab.

## 2. What moves

### 2.1 Files that leave `immutable-software/huddle`

| from | to `huddle-install` |
|---|---|
| `charts/huddle/values-dev.yaml` | `dev/huddle.yaml` (merged, see 2.3) |
| `charts/huddle/values-prod.yaml` | `prod/huddle/values.yaml`, nested under `huddle:` |
| `charts/huddle-platform/values-dev.yaml` | `dev/huddle-platform.yaml` |
| `charts/huddle-platform/values-prod.yaml` | `prod/huddle-platform/values.yaml`, nested under `huddle-platform:` |
| `deploy/dev/*-sealed.yaml` (6 files: `credentials-key`, `dev-services`, `files-token-agents`, `files-token-api`, `google-oauth`, `ses-invitations`) | `dev/secrets/` |
| `deploy/prod/*-sealed.yaml` (6 files, `prod-services` instead of `dev-services`) | `prod/secrets/` |
| `deploy/dev/README.md`, `deploy/prod/README.md` | folded into the install repo README |
| the `deploy` branch (`deploy/argocd/prod/{huddle,huddle-platform}`) | `prod/huddle/`, `prod/huddle-platform/` on `main`, tracked through the `prod` branch |
| `bump-prod-pins` and `wait-prod-sync` steps in `.woodpecker.yml`, `scripts/bump-prod-pins.sh`, `scripts/wait-argocd-sync.sh` | `huddle-install` pipeline and `scripts/` |
| the Woodpecker secrets `huddle_go_pins_app_{client_id,installation_id,key}` and `argocd_prod_sync_token` | the same names on the `huddle-install` Woodpecker repo (manual event only) |

Stays in the product repo: `deploy/*.Dockerfile`, `deploy/test-services/`,
`deploy/grafana/`, both `values.yaml`, the chart templates, `publish-charts`,
`scripts/publish-charts.sh`, `scripts/ci-kind-install.sh` (rewired, 3.4).

### 2.2 Values that leave

From `charts/huddle/values-dev.yaml` and `values-prod.yaml`:

| key | dev | prod | new home |
|---|---|---|---|
| `host` | `huddle-dev.immutablesoftware.dev` | `huddle.immutablesoftware.dev` | install |
| `agentsNamespace` | `huddle-go-agents` | `huddle-go-prod-agents` | install |
| `environment` | `dev` | `prod` | install |
| `api.replicas` | 2 | 2 | install (chart default stays 1) |
| `api.agentMemoryRequest` | `5Gi` | `5Gi` | install |
| `api.agentPreferredNodes` | `... NotIn laptop,workstation` | same | install |
| `api.agentRequiredNodes` | `... NotIn laptop` | same | install |
| `api.sessionIdleRelease` | `30m` | `30m` | none: equals the chart default, delete |
| `api.logLevel` | `debug` | `info` | install |
| `egressProxy.enabled` / `.logLevel` | on / debug | (default) / info | install |
| `secrets.services.name` | `dev-services` | `prod-services` | install |
| `filesBroker.perVolumePods`, `.maxVolumePods` | (off) | on, 4 | install |
| `sessionShell.enabled`, `.maxShells` | on, 4 | on, 4 | install (chart defaults decided in 3.1) |

From `charts/huddle-platform/values-dev.yaml` and `values-prod.yaml`: `registry`,
`hostIP`, `providerIP`, `nodeCIDRs`, `appNamespace`, `agentsNamespace`,
`policyPrefix`, `filesGuardName`, `providerEndpointLabel`, `agentsObservers`
(prod: the Huddle project's ServiceAccount, IMM-3141), `lanServices` (prod:
samba on 445), `filesBroker`, `sessionShell`.

Also moving, because they live outside the files (to confirm against the homelab
Applications): the Applications' `helm.valuesObject` real values: `registry`,
`hostIP`, `providerIP`, `nodeCIDRs`, `adminSub`, `attachmentOrigins` for both
charts and both environments. The repo is private, so they can sit next to the
other values; the homelab Applications then carry no values at all (3.2).

### 2.3 One merged file per environment

Today an environment's effective values are three layers: the chart's
`values.yaml`, the env file in the chart, and the Application's `valuesObject`.
`huddle-install` collapses the last two into one file per chart and environment.
The first migration check (cutover step 1) proves the merge: `helm template` of the
currently deployed chart version with the new file must equal what Argo renders
today (`argocd app manifests`), byte for byte.

## 3. Design

### 3.1 Product repo after the split

- `values.yaml` of both charts stay the single source of defaults, documented in
  `docs/install.md` (`install_docs_test.go` already fails on an undocumented key).
- No `values-dev.yaml` or `values-prod.yaml`. `docs/install.md` line 464 already
  says they are "not needed for an install".
- Defaults that were only ever set by the env files become neutral: `host` empty
  and required (the chart already fails naming an empty `host`, `registry`,
  `hostIP`, `providerIP`, `adminSub`), node affinity empty, `environment` empty,
  `agentMemoryRequest` at the chart's own default. `sessionShell` and
  `filesBroker.perVolumePods` stay off by default; the owner turns them on in
  `huddle-install`. (If the owner wants shells on for every install, that is a
  product decision, made separately.)
- The documentation-range addresses (`192.168.77.x`) disappear with the files,
  so `scrub_test.go` keeps its job with fewer exemptions.

### 3.2 `huddle-install` layout

```
README.md  AGENTS.md  llms.txt
.woodpecker/            promote.yml (manual), check.yml (push)
scripts/                check.sh  bump-pins.sh  wait-argocd-sync.sh  render-live-diff.sh
dev/
  huddle.yaml           values for the huddle chart
  huddle-platform.yaml  values for the huddle-platform chart
  secrets/              6 sealed secrets
prod/
  huddle/               Chart.yaml (one dependency at an EXACT version), values.yaml (nested)
  huddle-platform/      the same
  secrets/              6 sealed secrets
```

The prod wrapper charts keep today's shape on purpose: one OCI dependency from
`oci://registry.registry.svc.cluster.local:5000/charts`, built by Argo with
`helm dependency build --plain-http`, values nested under the chart name. That
keeps the property in `docs/deploy-config.md`: write access to the install repo
changes versions and values, never an Application, project, destination or kind.

### 3.3 How the Argo Applications point at it

The four Applications stay in the homelab repo (deploy-guide rule). Each changes
only its source. All need a read-only repository credential for the private repo
in Argo (a deploy key or the App; **to confirm** how homelab manages repo creds).

| Application | source today (to confirm) | source after |
|---|---|---|
| `huddle-dev` | OCI chart `huddle` `0.*` + `valuesObject` | multi-source: OCI chart `huddle` `0.*`, plus `huddle-install` `main` as `ref: values`, `valueFiles: [$values/dev/huddle.yaml]`; no `valuesObject` |
| `huddle-platform-dev` | OCI chart `huddle-platform`, manual sync | the same shape with `$values/dev/huddle-platform.yaml`; still no automated sync |
| `huddle-prod` | product repo `deploy` branch, `deploy/argocd/prod/huddle` | `huddle-install`, branch `prod`, path `prod/huddle` |
| `huddle-platform-prod` | product repo `deploy` branch, `deploy/argocd/prod/huddle-platform` | `huddle-install`, branch `prod`, path `prod/huddle-platform` |

Multi-source Helm from an OCI registry with a git `ref` source is supported by
Argo CD but is **unverified on the cluster's v3.5.6 with an HTTP-only OCI
registry**; cutover step 2 proves it on dev first. Fallback if it fails: the dev
wrapper-chart shape the prod apps use, with a floating dependency version
(`0.*`) in `dev/huddle/Chart.yaml`. Dev then still auto-syncs, because Argo
re-resolves the range on each refresh.

Sealed secrets: today they are "in neither chart" and "stay until homelab owns
them" (`deploy/prod/README.md`). **To confirm** who applies them now. Recommended:
two small Applications in homelab, `huddle-secrets-dev` and `huddle-secrets-prod`,
path `dev/secrets` and `prod/secrets`, no prune. If they are applied by hand, the
files simply move and nothing else changes.

### 3.4 Prod pins and the manual prod pipeline

Argo's prod tracks the **`prod` branch**, not `main`. `main` is where people
propose changes to prod values (PR); a value change reaches prod only when the
promote pipeline runs, so a person pressing the button remains the gate for values
as well as versions (today the gate covers versions only, because values rode in
with the same commit).

Pipeline `promote` (Woodpecker on `huddle-install`, event `manual`, branch `main`
only, never `push` or `pull_request`; a push to any branch runs only `check`):

1. `bump-pins`: resolves the newest published `huddle` and `huddle-platform` in
   the pinned `major.minor` series, or exact `PIN_HUDDLE_VERSION` /
   `PIN_PLATFORM_VERSION`. It checks both exist in the registry and that their
   `huddle-go/commit` annotations name the same product commit (as today). New: it
   reads the Checks API for that commit on `immutable-software/huddle` and refuses
   unless `main` was green (read-only App token on the product repo). It writes
   the new `Chart.yaml` versions and commits to `main` as the bot.
2. `promote-branch`: fast-forwards `prod` to that commit (`git push origin
   HEAD:prod`, never forced).
3. `wait-prod-sync` (ported unchanged): asks Argo to refresh and sync
   `huddle-platform-prod` then `huddle-prod` to that exact commit and waits for
   Synced, Healthy, operation finished. Same account `woodpecker-prod-sync`, same
   RBAC (get and sync on the two apps).

Changes from today: the App token needs *Contents: write* on `huddle-install` and
read on `huddle`; the pin commit goes to `main` of a **private, single-purpose
repo**, so `main`'s ruleset needs a bypass for this one App (the product repo's
"no bypass for the App" rule existed because `main` there deploys code). Pins now
live on `main`, so `git log` of `huddle-install` is the full prod history.
`argocd_prod_sync_token` still must exist as a secret (`disabled` skips the wait).

### 3.5 Dev keeps auto-syncing

`huddle-dev` keeps `automated` sync and `huddle` `0.*`. A merge to product `main`
publishes a chart and dev follows, as now. A merge to `huddle-install` `main`
changes `dev/*.yaml` and dev follows that too. `huddle-platform-dev` stays manual.
No new trigger is needed: Argo polls both sources.

Risk this adds: a values merge in `huddle-install` reaches dev with no product CI.
`check` (3.6) is the guard, and branch protection on `main` requires it.

### 3.6 Tests: from env-pinning to fixtures

Today these read the env files:

| test file | what it does with env files |
|---|---|
| `chart_huddle_test.go` (`appEnvs`, `appTemplate`, lint, adopted names, external alternatives) | renders with `values-{dev,prod}.yaml` and names `huddle-go-dev`/`huddle-go-prod` |
| `chart_egressproxy_test.go`, `chart_render_test.go` | loop over `appEnvs`, `chartSelect(env, ...)` |
| `deploy_agents_cel_test.go` (`TestAgentsQuotaFitsTheDriver`, `quotaPodMemoryRequest = "5Gi"`) | pins the quota to the owner's memory request |
| `deploy_volume_broker_test.go` | renders with env files; a prod check requires `perVolumePods` true, `maxVolumePods` 4, `api.replicas` 2, equal across charts |
| `deploy_session_shell_test.go` | renders with `values-dev.yaml` |
| `pipeline_pins_test.go` | pins `bump-prod-pins.sh` output against `values-prod.yaml` |
| `scrub_test.go` | lists `charts/huddle/values-dev.yaml` as a scanned file |
| `server/projectegress_cidr_test.go` | comment only |
| `scripts/ci-kind-install.sh`, `.github/workflows/pr.yml` `chart-install` | install with `values-dev.yaml` |

Rework:

- **Fixtures** under `charts/huddle/testdata/` and `charts/huddle-platform/testdata/`:
  `values-minimal.yaml` (only the required keys, documentation-range addresses,
  neutral names) and `values-full.yaml` (replicas 2, egress proxy, per-volume broker,
  session shell, observers, lan services, node affinity, a non-default memory
  request). `appEnvs` becomes `appFixtures` with `{name, namespace, agents}` taken
  from the fixture, not from the owner's cluster. The adopted-name pins (claim
  `postgres-data`, `huddle-files-root`, postgres selector) stay: they are chart
  behaviour any upgrader depends on; only the namespaces change.
- **Quota and memory**: `TestAgentsQuotaFitsTheDriver` derives the expected
  numbers from the fixture's `api.agentMemoryRequest` and the driver constants
  instead of the literal `5Gi`. If the platform chart hard-codes the 20-pod quota
  rather than computing it, the test pins the formula against the fixture (to
  confirm in the quota child; if not computed, a platform value is added so an
  install can size it).
- **Owner policy checks leave the product**: "prod shells on", "prod replicas 2",
  "both prod charts agree on the filesBroker flag and cap" become
  `huddle-install/scripts/check.sh`: it renders each chart at its pinned version
  with the install's values and asserts those invariants. They stay tests, owned
  by the repo that holds the settings.
- **Pins**: `pipeline_pins_test.go` and its fixtures move with `bump-pins.sh`.
- **`chart-install`** (kind): installs both charts with `values-minimal.yaml`
  fixtures plus the existing `--set` overrides.
- `scrub_test.go`: drop the env file from its list; its LAN-address rule stays and
  gets simpler.
- Install-time guard in `check.sh`: `render-live-diff.sh` renders the new chart
  version with the install values and diffs against the live Application's manifests,
  failing on an unexpected change. This protects dev against a neutral-default
  change slipping in at the next publish.

### 3.7 CI resource requests and node assumptions

`.woodpecker.yml` has 28 `backend_options` blocks with requests tuned to the
`mistake-not-ci` node (IMM-3728). Woodpecker substitutes only string env vars, not
structured resources, so a value from `huddle-install` cannot be injected without a
Woodpecker config extension. Decision: do not build one now. Collect the requests
into a few named YAML anchors at the top of `.woodpecker.yml` (small, medium,
large), documented as the defaults for a modest cluster; retuning is then a
one-block edit that still goes through the product repo but is no longer 28 edits
and carries no test. Revisit a config extension only if retuning recurs (owner
call). No node class names appear in `.woodpecker.yml`; if one is found while
doing this, it becomes an anchor too.

## 4. Cutover order (no sync gap)

Every step leaves dev and prod syncing from a source that exists and renders
identically. The product repo's env files are removed last.

0. **Owner**: create private `immutable-software/huddle-install`, install the
   `huddle-immutablesoftware-dev` App on it, enable it in Woodpecker, add the
   repository credential in Argo (read-only), add the Woodpecker secrets (manual
   event only), grant the sync account.
1. **Populate** `huddle-install` with merged values (2.3) and the sealed secrets,
   plus `prod/` wrappers at the currently pinned versions. No Application points
   there yet. `render-live-diff.sh` must show an empty diff for all four apps. The
   old sources still drive everything.
2. **Dev first.** Homelab PR repoints `huddle-platform-dev`, then `huddle-dev` to
   the install repo (3.3). Argo shows no diff on the first refresh; if it shows
   one, revert (rollback R1). Run dev for a publish cycle (a product merge).
3. **Prod.** Create branch `prod` at the commit from step 1. Homelab PR repoints
   `huddle-platform-prod`, then `huddle-prod`. The wrapper pins equal the current
   `deploy` pins and values are the merged ones, so the first sync is a no-op. The
   `deploy` branch is left untouched.
4. **Pipeline.** Run `promote` with the pins unchanged (a no-op commit that
   proves the token, the registry reads, the Argo wait). Then retire the old one:
   one product PR removes `bump-prod-pins`, `wait-prod-sync`, the two scripts and
   `pipeline_pins_test.go`. Until it merges, only one pipeline may be run: the
   old one would push to `deploy`, which prod no longer reads, and succeed
   silently. Remove the old Woodpecker secrets after.
5. **Product cleanup.** One or two product PRs: fixture tests (3.6), neutral
   defaults, delete the env files, rewire `ci-kind-install.sh`, rewrite
   `docs/install.md`, `docs/deploy-config.md`, chart README, `llms.txt`. The next
   `huddle` publish then has neutral defaults; dev follows it with the install
   values, and `check` guards the diff. Prod is on an old pin until promoted.
6. **Retire.** After one successful prod promotion on the new chart: delete the
   `deploy` branch, and `deploy/dev` and `deploy/prod` from the product repo (the
   sealed files are in `huddle-install`, and their history stays in git).

Why this order: the install repo is complete and proven before anything reads it;
the product repo stops carrying values only after nothing reads them; dev proves
the multi-source mechanism before prod.

Sealed secrets in the product repo's history remain readable ciphertext. They are
sealed to the cluster controller key, so they were safe to publish. No rotation is
needed because of the split. The owner may rotate for their own reasons.

## 5. Rollback

| at | rollback |
|---|---|
| after step 2 (dev) | homelab PR reverting the two sources; the old values files still exist until step 5 |
| after step 3 (prod) | revert the two prod Applications to the `deploy` branch source, still intact until step 6; the chart version pinned is unchanged so nothing re-rolls |
| a bad promotion | run `promote` with `PIN_HUDDLE_VERSION` and `PIN_PLATFORM_VERSION` set to the previous exact versions (as today). Migrations are forward-only: an older api against a newer schema is a risk the rollback does not remove (`docs/deploy-config.md`). For a bad values change: revert on `main`, promote |
| after step 5 | revert the product PR; neutral defaults only matter for installs that omit values, and the install values are complete either way |
| `huddle-install` unavailable | Argo keeps the last synced state, nothing is pruned. Prod can be moved by pointing the Application at a mirror or the old `deploy` branch (kept until step 6) |

## 6. Open questions for the owner

1. Should shells and the per-volume broker be on by default in the charts, or stay
   off with the install turning them on (recommended: off)?
2. Who applies the sealed secrets today, and do you want the two `huddle-secrets-*`
   Applications (3.3)?
3. Pin commits to `main` with an App bypass (3.4, recommended), or pins on `prod`
   only with the values on `main` (cleaner history split, harder to read)?
4. The CI resource tiers (3.7): anchors now, config extension never unless it recurs?
5. Homelab details not readable here: the Applications' YAML, how repo credentials
   are managed, the deploy guide's current rules.

## 7. Build children

Estimates are Fibonacci points; each child is sized for Haiku or Sonnet. "Needs
owner" means it waits on step 0. All children set the Huddle project, team IMM.

| # | child | est | depends on |
|---|---|---|---|
| 1 | Scaffold `huddle-install`: layout, README, AGENTS.md, llms.txt, merged dev and prod values, prod wrappers at current pins, `render-live-diff.sh` | 3 | owner step 0 |
| 2 | `huddle-install` `check` pipeline and `scripts/check.sh` with the moved policy checks (shells, replicas, broker flags, quota fit) | 3 | 1 |
| 3 | `promote` pipeline: port `bump-prod-pins.sh` to `bump-pins.sh`, add the product green-main check and `prod` fast-forward, port `wait-argocd-sync.sh`, with script tests | 3 | 1 |
| 4 | Homelab PRs: repo credential, dev apps to multi-source, prod apps to `prod` branch, optional secrets Applications (separate PRs per cutover step) | 2 | 1, 3 |
| 5 | Fixtures: add `testdata/values-{minimal,full}.yaml` for both charts and convert `chart_huddle_test.go`, `chart_egressproxy_test.go`, `chart_render_test.go` off the env files | 3 | none |
| 6 | Convert `deploy_agents_cel_test.go` (quota derived from the fixture) and decide whether the platform chart needs a quota value | 3 | 5 |
| 7 | Convert `deploy_volume_broker_test.go` and `deploy_session_shell_test.go`; move owner-policy assertions to child 2's script | 3 | 5, 2 |
| 8 | Rewire `scripts/ci-kind-install.sh`, `pr.yml` `chart-install` and `scrub_test.go` to fixtures | 2 | 5 |
| 9 | Neutral chart defaults, delete the four env files, rewrite `docs/install.md`, `docs/deploy-config.md`, chart README, `llms.txt` | 3 | 4 (dev and prod cut over), 5-8 |
| 10 | Retire the old prod path: remove `bump-prod-pins`, `wait-prod-sync`, the two scripts, `pipeline_pins_test.go`; delete `deploy` branch and Woodpecker secrets | 2 | 3, 4 |
| 11 | Remove `deploy/dev` and `deploy/prod` (sealed files, `deploy_sealed_test.go`) after they are in `huddle-install` | 2 | 1, 9 |
| 12 | CI resource tiers: YAML anchors in `.woodpecker.yml`, documented | 2 | none |

Order: 5, 12 anytime; 1, 2, 3, 4 (owner step 0 first); 6, 7, 8; 9; 10, 11. Total 31
points. Children 5, 6, 7, 8 and 12 are product-only and can start before the repo
exists, but must not merge ahead of child 9's dependency: the env files stay until
the Applications stop reading them.
